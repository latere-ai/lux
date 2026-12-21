// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"context"
	"encoding/json/v2"
	"maps"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"latere.ai/x/pkg/metrics"

	"latere.ai/x/lux/gateway"
	"latere.ai/x/lux/internal/store"
	v1 "latere.ai/x/lux/manifest/v1"
)

// outcome is one step of a health sequence: a probe answering with a
// status, or a passive observation.
type outcome struct {
	status  int  // the upstream's answer to a probe; 0 is a refused connection
	passive bool // fed through Observe instead of a probe
	failed  bool // the passive outcome
	want    v1.HealthState
}

// TestHealthTransitions: every transition in the state diagram fires at
// its threshold, in probe mode from probes and in passive mode from
// outcomes, a 4xx is a success while a 5xx is a failure, since moves on
// every change and lastProbeAt on every probe.
func TestHealthTransitions(t *testing.T) {
	probeSeq := []outcome{
		{status: 200, want: v1.HealthHealthy},
		{status: 503, want: v1.HealthDegraded},
		{status: 500, want: v1.HealthDegraded},
		{status: 0, want: v1.HealthUnreachable},
		{status: 502, want: v1.HealthUnreachable},
		{status: 404, want: v1.HealthHealthy},
		{status: 429, want: v1.HealthHealthy},
		{status: 500, want: v1.HealthDegraded},
		{status: 200, want: v1.HealthHealthy},
	}
	passiveSeq := []outcome{
		{passive: true, failed: true, want: v1.HealthDegraded},
		{passive: true, failed: true, want: v1.HealthDegraded},
		{passive: true, failed: true, want: v1.HealthUnreachable},
		{passive: true, failed: true, want: v1.HealthUnreachable},
		{passive: true, failed: false, want: v1.HealthHealthy},
		{passive: true, failed: true, want: v1.HealthDegraded},
		{passive: true, failed: false, want: v1.HealthHealthy},
	}
	for name, tc := range map[string]struct {
		mode v1.HealthMode
		seq  []outcome
	}{"probe": {v1.HealthProbe, probeSeq}, "passive": {v1.HealthPassive, passiveSeq}} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			up := &stub{pages: map[string]string{"": openaiList("gpt-5")}}
			live := serveStub(t, up)
			p := h.provider(t, "openai", v1.DialectOpenAI, live, func(p *v1.Provider) { p.Spec.Health.Mode = tc.mode })
			h.declare(t, "gpt-5", "openai", "gpt-5")
			job := h.health("a")
			job.acquire(t.Context())
			job.Tick(t.Context())
			if tc.mode == v1.HealthPassive {
				if got := h.get(t, p.Status.ID).Status.Health; got != nil {
					t.Fatalf("a passive Provider was probed: %+v", got)
				}
			}
			// The first tick already probed a probe-mode Provider once.
			var lastSince time.Time
			prev := v1.HealthUnknown
			if got := h.get(t, p.Status.ID).Status.Health; got != nil {
				prev, lastSince = got.State, got.Since
			}
			for i, step := range tc.seq {
				h.advance(time.Second)
				if step.passive {
					job.Observe(p.Status.ID, step.failed)
					job.publishMoved(t.Context())
				} else {
					if step.status == 0 {
						p.Spec.BaseURL = "http://127.0.0.1:1"
					} else {
						p.Spec.BaseURL = live
						up.set(step.status, `{"error":"x"}`)
					}
					if _, err := h.st.Objects().Put(t.Context(), p, p.Status.Version); err != nil {
						t.Fatal(err)
					}
					p = h.get(t, p.Status.ID)
					job.Tick(t.Context())
				}
				got := h.get(t, p.Status.ID).Status.Health
				if got == nil || got.State != step.want {
					t.Fatalf("step %d: state = %+v, want %s", i, got, step.want)
				}
				if step.want != prev && !got.Since.Equal(h.clock()) {
					t.Fatalf("step %d: since = %s, want the clock on a change", i, got.Since)
				}
				if step.want == prev && !got.Since.Equal(lastSince) {
					t.Fatalf("step %d: since moved without a change", i)
				}
				if !step.passive && !got.LastProbeAt.Equal(h.clock()) {
					t.Fatalf("step %d: lastProbeAt = %s", i, got.LastProbeAt)
				}
				if job.View(p.Status.ID) != step.want {
					t.Fatalf("step %d: the holder's view = %s", i, job.View(p.Status.ID))
				}
				m := h.models(t, "")["gpt-5"]
				if avail := *m.Status.Available; avail != (step.want != v1.HealthUnreachable) || m.Status.Targets[0].Health != step.want {
					t.Fatalf("step %d: Model status = %+v", i, m.Status)
				}
				lastSince, prev = got.Since, step.want
			}
			if strings.Contains(h.logged(), canary) {
				t.Fatal("the log carries the credential")
			}
		})
	}
}

// TestProbeReportsARefusedCredential: a 401 on the probe leaves the state
// Healthy and writes credential refused: 401 to lastError; the next 200
// clears it.
func TestProbeReportsARefusedCredential(t *testing.T) {
	h := newHarness(t)
	up := &stub{status: http.StatusUnauthorized, body: `{"error":{"message":"bad key"}}`}
	p := h.provider(t, "openai", v1.DialectOpenAI, serveStub(t, up), nil)
	job := h.health("a")
	job.acquire(t.Context())
	job.Tick(t.Context())
	got := h.get(t, p.Status.ID).Status.Health
	if got == nil || got.State != v1.HealthHealthy || got.LastError != "credential refused: 401" {
		t.Fatalf("health = %+v", got)
	}
	up.set(http.StatusForbidden, "")
	job.Tick(t.Context())
	if got := h.get(t, p.Status.ID).Status.Health; got.LastError != "credential refused: 403" || got.State != v1.HealthHealthy {
		t.Fatalf("health = %+v", got)
	}
	up.setPages(map[string]string{"": openaiList("gpt-5")})
	job.Tick(t.Context())
	if got := h.get(t, p.Status.ID).Status.Health; got.LastError != "" || got.State != v1.HealthHealthy {
		t.Fatalf("health = %+v", got)
	}
	req := up.all()[0]
	if req.URL.Path != "/models" || req.Header.Get("Authorization") != "Bearer "+canary {
		t.Fatalf("probe = %s %v", req.URL, req.Header)
	}
	up.set(http.StatusBadGateway, strings.Repeat("x", 4000))
	job.Tick(t.Context())
	if got := h.get(t, p.Status.ID).Status.Health; got.State != v1.HealthDegraded || !strings.Contains(got.LastError, "upstream status 502") || len(got.LastError) > 1200 {
		t.Fatalf("health = %+v", got)
	}
}

// TestLocalHealthOnlyDowngrades: a replica that does not hold the lease
// downgrades its own view below the published state on its failures,
// never raises it above, and publishes nothing.
func TestLocalHealthOnlyDowngrades(t *testing.T) {
	h := newHarness(t)
	up := &stub{pages: map[string]string{"": openaiList("gpt-5")}}
	p := h.provider(t, "openai", v1.DialectOpenAI, serveStub(t, up), nil)
	holder, other := h.health("holder"), h.health("other")
	holder.acquire(t.Context())
	other.acquire(t.Context())
	holder.Tick(t.Context())
	other.Tick(t.Context())
	if !holder.Held() || other.Held() {
		t.Fatal("the lease is not with one replica")
	}
	if other.View(p.Status.ID) != v1.HealthHealthy {
		t.Fatalf("the other replica's view = %s, want the published Healthy", other.View(p.Status.ID))
	}
	other.Observe(p.Status.ID, true)
	if other.View(p.Status.ID) != v1.HealthDegraded || h.get(t, p.Status.ID).Status.Health.State != v1.HealthHealthy {
		t.Fatalf("view = %s, published = %s", other.View(p.Status.ID), h.get(t, p.Status.ID).Status.Health.State)
	}
	other.Observe(p.Status.ID, true)
	other.Observe(p.Status.ID, true)
	if other.View(p.Status.ID) != v1.HealthUnreachable {
		t.Fatalf("view after three failures = %s", other.View(p.Status.ID))
	}
	if n := len(h.events(t, eventProviderUnreachable)); n != 0 {
		t.Fatalf("a non-holder raised %d events", n)
	}
	// The published state falls to Unreachable; the other replica's
	// successes do not raise its view above it.
	up.set(http.StatusInternalServerError, "")
	for range 3 {
		holder.Tick(t.Context())
	}
	other.Tick(t.Context())
	other.Observe(p.Status.ID, false)
	if other.View(p.Status.ID) != v1.HealthUnreachable || other.local[p.Status.ID].state != v1.HealthHealthy {
		t.Fatalf("view = %s with a Healthy local view over a published Unreachable", other.View(p.Status.ID))
	}
	if other.View("prv_unknown") != v1.HealthUnknown {
		t.Fatal("an unknown Provider has a view")
	}
	// Observe on the holder for a Provider it has not read, or with mode
	// none, moves the local view alone.
	quiet := h.provider(t, "quiet", v1.DialectOpenAI, "http://127.0.0.1:1", func(p *v1.Provider) { p.Spec.Health.Mode = v1.HealthNone })
	holder.Observe("prv_new", true)
	holder.Tick(t.Context())
	holder.Observe(quiet.Status.ID, true)
	if got := h.get(t, quiet.Status.ID).Status.Health; got != nil {
		t.Fatalf("a none-mode Provider was published: %+v", got)
	}
	if holder.View(quiet.Status.ID) != v1.HealthDegraded {
		t.Fatal("the holder's own view of a none-mode Provider did not move")
	}
}

// TestUnreachableComesBack: three failed requests take a Provider out of a
// replica's selection only until something says it answers again: the
// holder's next good probe, or the next heartbeat of a tunneled Provider.
// A Provider with neither is left to its circuit, which admits the attempt
// that can succeed.
func TestUnreachableComesBack(t *testing.T) {
	for name, tc := range map[string]struct {
		mode   v1.HealthMode
		tunnel bool
		leaves bool // out of selection until the next tick
	}{
		"probe":            {v1.HealthProbe, false, true},
		"passive":          {v1.HealthPassive, false, false},
		"none":             {v1.HealthNone, false, false},
		"probe, tunneled":  {v1.HealthProbe, true, true},
		"passive tunneled": {v1.HealthPassive, true, true},
		"none, tunneled":   {v1.HealthNone, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			ctx := t.Context()
			url := serveStub(t, &stub{pages: map[string]string{"": openaiList("gpt-5")}})
			p := h.provider(t, "openai", v1.DialectOpenAI, url, func(p *v1.Provider) {
				p.Spec.Health.Mode = tc.mode
				if tc.tunnel {
					p.Spec.Tunnel, p.Spec.BaseURL, p.Spec.Credential = true, "", nil
				}
			})
			m := h.declare(t, "gpt-5", "openai", "gpt-5")
			row := store.Tunnel{ProviderID: p.Status.ID, Session: "tun_1", Subject: subject}
			if tc.tunnel {
				if err := h.st.Tunnels().Register(ctx, row, time.Minute); err != nil {
					t.Fatal(err)
				}
			}
			job := func(holder string) *Health {
				return NewHealth(HealthOptions{Store: h.st, Clients: tunnelClients{url: url, inner: h.clients}, Credentials: h.creds, Interval: time.Hour, TunnelTTL: time.Minute, Holder: holder, Logger: h.logger, Now: h.clock})
			}
			holder, other := job("holder"), job("other")
			holder.acquire(ctx)
			other.acquire(ctx)
			tick := func() {
				h.advance(time.Second)
				if tc.tunnel {
					if _, err := h.st.Tunnels().Heartbeat(ctx, p.Status.ID, row.Session, time.Minute); err != nil {
						t.Fatal(err)
					}
				}
				holder.Tick(ctx)
				other.Tick(ctx)
			}
			tick()
			for who, replica := range map[string]*Health{"the holder": holder, "the other replica": other} {
				router := gateway.NewTargetRouter(gateway.RouterOptions{Catalog: &Catalog{Objects: h.st.Objects()}, Health: replica.View, Now: h.clock})
				selected := func() bool {
					t.Helper()
					targets, err := router.Targets(ctx, m)
					if err != nil {
						t.Fatal(err)
					}
					return len(targets) == 1
				}
				if !selected() {
					t.Fatalf("%s starts with no target", who)
				}
				h.advance(time.Second)
				for range 3 {
					replica.Observe(p.Status.ID, true)
				}
				if replica.View(p.Status.ID) != v1.HealthUnreachable {
					t.Fatalf("%s after three failures: %s", who, replica.View(p.Status.ID))
				}
				if selected() == tc.leaves {
					t.Fatalf("%s after three failures: selected = %v", who, tc.leaves)
				}
				// The holder reads a session's heartbeat back a tick after
				// it wrote it.
				tick()
				tick()
				if !selected() {
					t.Fatalf("%s has no target although the Provider answers", who)
				}
				replica.Observe(p.Status.ID, false)
				replica.publishMoved(ctx)
				if replica.View(p.Status.ID) != v1.HealthHealthy {
					t.Fatalf("%s after a success: %s", who, replica.View(p.Status.ID))
				}
			}
		})
	}
}

// TestUnreachableLeavesSelection is the status half of the row: an
// Unreachable Provider's targets make a single-target Model unavailable
// and a two-target Model available through the other, Degraded and
// Unknown take nothing out, and health.mode none is Unknown forever.
func TestUnreachableLeavesSelection(t *testing.T) {
	h := newHarness(t)
	up := &stub{pages: map[string]string{"": openaiList("gpt-5")}}
	live := serveStub(t, up)
	down := h.provider(t, "down", v1.DialectOpenAI, "http://127.0.0.1:1", nil)
	shaky := h.provider(t, "shaky", v1.DialectOpenAI, live, nil)
	quiet := h.provider(t, "quiet", v1.DialectOpenAI, live, func(p *v1.Provider) { p.Spec.Health.Mode = v1.HealthNone })
	h.declare(t, "only-down", "down", "gpt-5")
	both := h.declare(t, "both", "down", "gpt-5")
	w := 100
	both.Spec.Targets = append(both.Spec.Targets, v1.Target{Provider: shaky.Status.ID, Model: "gpt-5", Weight: &w})
	if _, err := h.st.Objects().Put(t.Context(), both, both.Status.Version); err != nil {
		t.Fatal(err)
	}
	h.declare(t, "quiet-only", "quiet", "gpt-5")
	job := h.health("a")
	job.acquire(t.Context())
	for range 3 {
		job.Tick(t.Context())
	}
	if h.get(t, down.Status.ID).Status.Health.State != v1.HealthUnreachable {
		t.Fatalf("down = %+v", h.get(t, down.Status.ID).Status.Health)
	}
	ms := h.models(t, "")
	if *ms["only-down"].Status.Available || ms["only-down"].Status.Targets[0].Health != v1.HealthUnreachable {
		t.Fatalf("only-down = %+v", ms["only-down"].Status)
	}
	if !*ms["both"].Status.Available || ms["both"].Status.Targets[1].Health != v1.HealthHealthy || ms["both"].Status.Targets[1].Provider != shaky.Status.ID {
		t.Fatalf("both = %+v", ms["both"].Status)
	}
	if !*ms["quiet-only"].Status.Available || ms["quiet-only"].Status.Targets[0].Health != v1.HealthUnknown {
		t.Fatalf("quiet-only = %+v", ms["quiet-only"].Status)
	}
	if got := h.get(t, quiet.Status.ID).Status.Health; got != nil {
		t.Fatalf("a none-mode Provider was probed: %+v", got)
	}
	up.set(http.StatusInternalServerError, "")
	job.Tick(t.Context())
	if h.get(t, shaky.Status.ID).Status.Health.State != v1.HealthDegraded || !*h.models(t, "")["both"].Status.Available {
		t.Fatal("Degraded took a target out")
	}
	// The unreachable event names how many targets left selection, and
	// the recovery names how long it lasted.
	events := h.events(t, eventProviderUnreachable)
	if len(events) != 1 {
		t.Fatalf("%d provider.unreachable events, want 1", len(events))
	}
	var rec eventRecord
	if err := json.Unmarshal(events[0].Payload, &rec); err != nil {
		t.Fatal(err)
	}
	data, _ := rec.Data.(map[string]any)
	if rec.Reason != reasonProbe || rec.Object.ID != down.Status.ID || rec.Object.Name != "down" || data["targets"] != float64(2) || !strings.Contains(data["lastError"].(string), "connection refused") {
		t.Fatalf("event = %+v", rec)
	}
	h.advance(time.Minute)
	down.Spec.BaseURL = live
	up.setPages(map[string]string{"": openaiList("gpt-5")})
	if _, err := h.st.Objects().Put(t.Context(), down, down.Status.Version); err != nil {
		t.Fatal(err)
	}
	job.Tick(t.Context())
	var recovered *eventRecord
	for _, e := range h.events(t, eventProviderHealthy) {
		var rec eventRecord
		if err := json.Unmarshal(e.Payload, &rec); err != nil {
			t.Fatal(err)
		}
		if rec.Object.ID == down.Status.ID && rec.Data.(map[string]any)["wasUnreachableFor"] != nil {
			recovered = &rec
		}
	}
	if recovered == nil || recovered.Data.(map[string]any)["wasUnreachableFor"] != "1m0s" {
		t.Fatalf("no provider.healthy for the recovery in %d events", len(h.events(t, eventProviderHealthy)))
	}
	if !*h.models(t, "")["only-down"].Status.Available {
		t.Fatal("the recovered Provider's Model is still unavailable")
	}
	// A Provider turned to mode none is reset to Unknown once.
	down.Spec.Health.Mode = v1.HealthNone
	down = h.get(t, down.Status.ID)
	down.Spec.Health.Mode = v1.HealthNone
	if _, err := h.st.Objects().Put(t.Context(), down, down.Status.Version); err != nil {
		t.Fatal(err)
	}
	job.Tick(t.Context())
	if got := h.get(t, down.Status.ID).Status.Health; got.State != v1.HealthUnknown || got.LastProbeAt.IsZero() {
		t.Fatalf("after mode none = %+v", got)
	}
	job.Tick(t.Context())
	if got := h.get(t, down.Status.ID).Status.Health; !got.Since.Equal(h.clock()) {
		t.Fatalf("Unknown was written twice: %+v", got)
	}
}

// TestHealthRunLoop: Run takes the lease, probes at start, fills the
// status of a Model declared later on its tick, and releases the lease
// on stop.
func TestHealthRunLoop(t *testing.T) {
	h := newHarness(t)
	up := &stub{pages: map[string]string{"": openaiList("gpt-5")}}
	p := h.provider(t, "openai", v1.DialectOpenAI, serveStub(t, up), nil)
	job := NewHealth(HealthOptions{Store: h.st, Clients: h.clients, Credentials: h.creds, Interval: 20 * time.Millisecond, Holder: "a", Logger: h.logger, Now: h.clock})
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		job.Run(ctx)
	}()
	waitUntil(t, "the first probe", func() bool { return up.count() >= 1 })
	m := h.declare(t, "gpt-5", "openai", "gpt-5")
	waitUntil(t, "the Model's status", func() bool {
		got := h.models(t, "")["gpt-5"]
		return got != nil && got.Status.Available != nil
	})
	if got := h.models(t, "")["gpt-5"]; !*got.Status.Available || got.Status.Targets[0].Health != v1.HealthHealthy || got.Status.ID != m.Status.ID {
		t.Fatalf("Model status = %+v", got.Status)
	}
	if !job.Held() {
		t.Fatal("Run did not take the lease")
	}
	cancel()
	<-done
	if held, err := h.st.Leases().Acquire(t.Context(), store.LeaseHealth, "b", store.LeaseTTL); err != nil || !held {
		t.Fatalf("the lease was not released: %v, %v", held, err)
	}
	_ = p
	if strings.Contains(h.logged(), canary) {
		t.Fatal("the log carries the credential")
	}
}

// TestHealthStoreFailures: an ended context is logged at every read and
// write and changes nothing.
func TestHealthStoreFailures(t *testing.T) {
	h := newHarness(t)
	p := h.provider(t, "openai", v1.DialectOpenAI, "http://127.0.0.1:1", nil)
	job := h.health("a")
	job.acquire(t.Context())
	job.Tick(t.Context())
	ended, cancel := context.WithCancel(t.Context())
	cancel()
	job.acquire(ended)
	if job.Held() {
		t.Fatal("a failed acquire kept the lease")
	}
	job.acquire(t.Context())
	job.Tick(ended)
	job.work.Lock()
	job.record(ended, p, true, "x", true)
	job.resetToUnknown(ended, h.provider(t, "quiet", v1.DialectOpenAI, "http://127.0.0.1:1", func(p *v1.Provider) {
		p.Spec.Health.Mode = v1.HealthNone
		p.Status.Health = &v1.HealthStatus{State: v1.HealthHealthy}
	}))
	job.work.Unlock()
	for _, want := range []string{"health: acquiring the lease", "health: reading the Providers", "health: writing status.health"} {
		if !strings.Contains(h.logged(), want) {
			t.Errorf("log lacks %q:\n%s", want, h.logged())
		}
	}
	// A Provider whose baseURL cannot be a client is a failed probe.
	bad := h.provider(t, "bad", v1.DialectOpenAI, "://nope", nil)
	failed, lastError := job.Probe(t.Context(), bad)
	if !failed || lastError == "" {
		t.Fatalf("probe of a bad baseURL = %v, %q", failed, lastError)
	}
	job.release(t.Context())
	job.release(t.Context())
	if held, err := h.st.Leases().Acquire(t.Context(), store.LeaseHealth, "b", store.LeaseTTL); err != nil || !held {
		t.Fatalf("the lease was not released: %v, %v", held, err)
	}
}

// stuckStore counts the status writes and, once stuck, holds each until
// release is closed, which is a database that does not answer.
type stuckStore struct {
	store.Store
	writes  atomic.Int64
	stuck   atomic.Bool
	release chan struct{}
}

type stuckObjects struct {
	store.Objects
	s *stuckStore
}

func (s *stuckStore) Objects() store.Objects { return stuckObjects{s.Store.Objects(), s} }

func (o stuckObjects) PutStatus(ctx context.Context, kind, id string, observed any) error {
	o.s.writes.Add(1)
	if o.s.stuck.Load() {
		<-o.s.release
	}
	return o.Objects.PutStatus(ctx, kind, id, observed)
}

// TestRequestsDoNotWaitForTheHealthStatus: the outcomes of requests on the
// lease holder write nothing while the state stands, and neither they nor
// the router's read of the view wait for a status write that hangs. A state
// they move is published, with its event, by the job.
func TestRequestsDoNotWaitForTheHealthStatus(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	p := h.provider(t, "openai", v1.DialectOpenAI, serveStub(t, &stub{pages: map[string]string{"": openaiList("gpt-5")}}), nil)
	st := &stuckStore{Store: h.st, release: make(chan struct{})}
	job := NewHealth(HealthOptions{Store: st, Clients: h.clients, Credentials: h.creds, Interval: time.Hour, Holder: "a", Logger: h.logger, Now: h.clock})
	job.acquire(ctx)
	job.Tick(ctx)
	written := st.writes.Load()
	for range 100 {
		job.Observe(p.Status.ID, false)
	}
	if n := st.writes.Load() - written; n != 0 {
		t.Errorf("100 successful requests wrote the status %d times", n)
	}

	written = st.writes.Load()
	st.stuck.Store(true)
	ticked := make(chan struct{})
	go func() {
		defer close(ticked)
		job.Tick(ctx)
	}()
	waitUntil(t, "the probe's write", func() bool { return st.writes.Load() > written })
	viewed := make(chan v1.HealthState, 1)
	go func() {
		for range 3 {
			job.Observe(p.Status.ID, true)
		}
		viewed <- job.View(p.Status.ID)
	}()
	select {
	case state := <-viewed:
		if state != v1.HealthUnreachable {
			t.Errorf("the view after three failures = %s", state)
		}
	case <-time.After(2 * time.Second):
		t.Error("three requests and the view waited for the store")
	}
	st.stuck.Store(false)
	close(st.release)
	<-ticked
	job.publishMoved(ctx)
	if got := h.get(t, p.Status.ID).Status.Health; got.State != v1.HealthUnreachable || got.LastProbeAt.IsZero() {
		t.Fatalf("published = %+v", got)
	}
	job.publishMoved(ctx)
	if n := len(h.events(t, eventProviderUnreachable)); n != 1 {
		t.Fatalf("%d provider.unreachable events, want 1", n)
	}

	// Run publishes what requests move between two ticks.
	go job.Run(ctx)
	state := func() v1.HealthState { return h.get(t, p.Status.ID).Status.Health.State }
	waitUntil(t, "the first tick's probe", func() bool { return state() == v1.HealthHealthy })
	for range 3 {
		job.Observe(p.Status.ID, true)
	}
	waitUntil(t, "the state the requests moved", func() bool { return state() == v1.HealthUnreachable })
}

// TestModelStatusFollowsItsTargets: a Model whose targets are edited gets
// the availability of the Provider it names now at the next tick, with no
// change of any Provider's state, and a Model that did not move is not
// written again.
func TestModelStatusFollowsItsTargets(t *testing.T) {
	h := newHarness(t)
	ctx := t.Context()
	up, down := &stub{}, &stub{}
	up.set(http.StatusOK, openaiList("m"))
	down.set(http.StatusInternalServerError, "no")
	h.provider(t, "dead", v1.DialectOpenAI, serveStub(t, down), nil)
	h.provider(t, "alive", v1.DialectOpenAI, serveStub(t, up), nil)
	id := h.declare(t, "gpt", "dead", "m").Status.ID
	job := h.health("a")
	job.acquire(ctx)
	for range 4 {
		job.Tick(ctx)
	}
	read := func() (*v1.Model, int64) {
		obj, version, err := h.st.Objects().Get(ctx, v1.KindModel, id)
		if err != nil {
			t.Fatal(err)
		}
		return obj.(*v1.Model), version
	}
	m, version := read()
	if *m.Status.Available || m.Status.Targets[0].Health != v1.HealthUnreachable {
		t.Fatalf("before the edit: %+v", m.Status)
	}
	m.Spec.Targets[0].Provider = "alive"
	if _, err := h.st.Objects().Put(ctx, m, version); err != nil {
		t.Fatal(err)
	}
	job.Tick(ctx)
	if m, _ = read(); !*m.Status.Available || m.Status.Targets[0] != (v1.TargetStatus{Provider: "alive", Model: "m", Health: v1.HealthHealthy}) {
		t.Fatalf("after the edit: available %v, targets %+v", *m.Status.Available, m.Status.Targets)
	}
	st := &stuckStore{Store: h.st}
	job.o.Store = st
	job.Tick(ctx)
	if n := st.writes.Load(); n != 2 {
		t.Errorf("a tick that moved nothing wrote %d statuses, want the two probes'", n)
	}
}

// TestMachineAndWorse hold the state machine and the order to the
// diagram directly.
func TestMachineAndWorse(t *testing.T) {
	var m machine
	steps := []struct {
		failed  bool
		want    v1.HealthState
		changed bool
	}{
		{true, v1.HealthDegraded, true}, {true, v1.HealthDegraded, false}, {true, v1.HealthUnreachable, true},
		{true, v1.HealthUnreachable, false}, {false, v1.HealthHealthy, true}, {false, v1.HealthHealthy, false},
		{true, v1.HealthDegraded, true}, {false, v1.HealthHealthy, true},
	}
	for i, s := range steps {
		changed, err := m.step(s.failed)
		if err != nil {
			t.Fatalf("step %d: %v", i, err)
		}
		if m.state != s.want || changed != s.changed {
			t.Fatalf("step %d: %s, %v; want %s, %v", i, m.state, changed, s.want, s.changed)
		}
	}
	for _, tc := range []struct{ a, b, want v1.HealthState }{
		{v1.HealthUnknown, v1.HealthUnknown, v1.HealthUnknown},
		{"", "", v1.HealthUnknown},
		{v1.HealthHealthy, v1.HealthUnknown, v1.HealthHealthy},
		{v1.HealthUnknown, v1.HealthDegraded, v1.HealthDegraded},
		{v1.HealthHealthy, v1.HealthDegraded, v1.HealthDegraded},
		{v1.HealthUnreachable, v1.HealthHealthy, v1.HealthUnreachable},
		{v1.HealthDegraded, v1.HealthUnreachable, v1.HealthUnreachable},
	} {
		if got := worse(tc.a, tc.b); got != tc.want {
			t.Errorf("worse(%s, %s) = %s, want %s", tc.a, tc.b, got, tc.want)
		}
	}
	empty := observedModel(&v1.Model{}, func(string) v1.HealthState { return "" })
	if *empty.Available || len(empty.Targets) != 0 {
		t.Fatalf("a Model with no targets = %+v", empty)
	}
	if defaultHolder() == "" {
		t.Fatal("no default holder")
	}
}

// gaugeSeries is lux_provider_health as the served /metrics renders it,
// by the series' labels, so a test reads the exposition an operator
// scrapes and not the collector alone.
func gaugeSeries(t *testing.T, reg *metrics.Registry) map[string]string {
	t.Helper()
	rec := httptest.NewRecorder()
	Metrics(reg).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("/metrics answered %d", rec.Code)
	}
	body := rec.Body.String()
	out := map[string]string{}
	for line := range strings.SplitSeq(body, "\n") {
		rest, ok := strings.CutPrefix(line, MetricProviderHealth+"{")
		if !ok {
			continue
		}
		labels, value, _ := strings.Cut(rest, "} ")
		out[labels] = value
	}
	if len(out) > 0 && !strings.Contains(body, "# TYPE "+MetricProviderHealth+" gauge") {
		t.Fatalf("the exposition carries no gauge type line:\n%s", body)
	}
	return out
}

// wantGauge asserts the whole family: four series per Provider named, 1
// on its state and 0 on the other three, and no other series.
func wantGauge(t *testing.T, reg *metrics.Registry, states map[string]v1.HealthState) {
	t.Helper()
	want := map[string]string{}
	for name, state := range states {
		for _, s := range healthStates {
			value := "0"
			if s == state {
				value = "1"
			}
			want[`provider="`+name+`",state="`+string(s)+`"`] = value
		}
	}
	if got := gaugeSeries(t, reg); !maps.Equal(got, want) {
		t.Errorf("the gauge carries %v, want %v", got, want)
	}
}

// TestProviderHealthGauge is spec 019's lux_provider_health at the
// writer this spec owns: the job registers one series per Provider and
// state, 1 on the state this replica acts on and 0 on the other three,
// the series follow every transition of the state machine, a none-mode
// Provider reads Unknown, and a replica's own downgrade moves its
// series below the published state, because the gauge reads View.
func TestProviderHealthGauge(t *testing.T) {
	h := newHarness(t)
	reg := metrics.NewRegistry()
	up := &stub{pages: map[string]string{"": openaiList("gpt-5")}}
	live := serveStub(t, up)
	p := h.provider(t, "openai", v1.DialectOpenAI, live, nil)
	quiet := h.provider(t, "quiet", v1.DialectOpenAI, live, func(p *v1.Provider) { p.Spec.Health.Mode = v1.HealthNone })
	job := h.healthMetered("a", reg)
	if got := gaugeSeries(t, reg); len(got) != 0 {
		t.Fatalf("a job that has not ticked carries %v", got)
	}
	job.acquire(t.Context())
	for _, step := range []struct {
		status int
		want   v1.HealthState
	}{
		{http.StatusOK, v1.HealthHealthy},
		{http.StatusInternalServerError, v1.HealthDegraded},
		{http.StatusInternalServerError, v1.HealthDegraded},
		{http.StatusInternalServerError, v1.HealthUnreachable},
		{http.StatusOK, v1.HealthHealthy},
	} {
		if step.status == http.StatusOK {
			up.setPages(map[string]string{"": openaiList("gpt-5")})
		} else {
			up.set(step.status, "")
		}
		job.Tick(t.Context())
		if got := job.View(p.Status.ID); got != step.want {
			t.Fatalf("the view after %d = %s, want %s", step.status, got, step.want)
		}
		wantGauge(t, reg, map[string]v1.HealthState{"openai": step.want, "quiet": v1.HealthUnknown})
	}
	// A replica that does not hold the lease reads its own view, which
	// its own failures take below the published Healthy.
	standbyReg := metrics.NewRegistry()
	standby := h.healthMetered("b", standbyReg)
	standby.Tick(t.Context())
	wantGauge(t, standbyReg, map[string]v1.HealthState{"openai": v1.HealthHealthy, "quiet": v1.HealthUnknown})
	standby.Observe(p.Status.ID, true)
	wantGauge(t, standbyReg, map[string]v1.HealthState{"openai": v1.HealthDegraded, "quiet": v1.HealthUnknown})
	if h.get(t, p.Status.ID).Status.Health.State != v1.HealthHealthy {
		t.Fatal("a standby replica published its own view")
	}
	if h.get(t, quiet.Status.ID).Status.Health != nil {
		t.Fatal("a none-mode Provider was published")
	}
}

// TestProviderHealthGaugeForgetsADeletedProvider: the series of a
// Provider an operator deleted leave the family on the job's next tick,
// and the family itself is gone when the last Provider is.
func TestProviderHealthGaugeForgetsADeletedProvider(t *testing.T) {
	h := newHarness(t)
	reg := metrics.NewRegistry()
	up := &stub{pages: map[string]string{"": openaiList("gpt-5")}}
	live := serveStub(t, up)
	kept := h.provider(t, "kept", v1.DialectOpenAI, live, nil)
	gone := h.provider(t, "gone", v1.DialectOpenAI, live, nil)
	job := h.healthMetered("a", reg)
	job.acquire(t.Context())
	job.Tick(t.Context())
	wantGauge(t, reg, map[string]v1.HealthState{"kept": v1.HealthHealthy, "gone": v1.HealthHealthy})
	if err := h.st.Objects().Delete(t.Context(), v1.KindProvider, gone.Status.ID); err != nil {
		t.Fatal(err)
	}
	job.Tick(t.Context())
	wantGauge(t, reg, map[string]v1.HealthState{"kept": v1.HealthHealthy})
	if err := h.st.Objects().Delete(t.Context(), v1.KindProvider, kept.Status.ID); err != nil {
		t.Fatal(err)
	}
	job.Tick(t.Context())
	if got := gaugeSeries(t, reg); len(got) != 0 {
		t.Fatalf("the family outlived the last Provider: %v", got)
	}
}

// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"context"
	"fmt"
	"net/http"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"latere.ai/x/lux/internal/store"
	"latere.ai/x/lux/internal/store/memory"
	v1 "latere.ai/x/lux/manifest/v1"
)

// hangingClients is a client source whose upstreams accept every request
// and answer none, and counts the requests that wait.
type hangingClients struct{ waiting atomic.Int64 }

func (c *hangingClients) Client(context.Context, *v1.Provider) (*http.Client, error) {
	return &http.Client{Transport: c}, nil
}

func (c *hangingClients) RoundTrip(r *http.Request) (*http.Response, error) {
	c.waiting.Add(1)
	defer c.waiting.Add(-1)
	<-r.Context().Done()
	return nil, r.Context().Err()
}

// lapsing is a store whose leases another replica takes once lost is set.
type lapsing struct {
	store.Store
	lost atomic.Bool
}

func (l *lapsing) Leases() store.Leases { return lapsingLeases{Leases: l.Store.Leases(), of: l} }

type lapsingLeases struct {
	store.Leases
	of *lapsing
}

func (l lapsingLeases) Acquire(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	if l.of.lost.Load() {
		return false, nil
	}
	return l.Leases.Acquire(ctx, name, holder, ttl)
}

// jobs are the two leased jobs of a replica over upstreams that hang.
func jobs(h *harness, st store.Store, clients clientSource) map[string]func(context.Context) {
	health := NewHealth(HealthOptions{Store: st, Clients: clients, Credentials: h.creds, Interval: time.Hour, Holder: "a", Logger: h.logger})
	discovery := NewDiscovery(DiscoveryOptions{Store: st, Clients: clients, Credentials: h.creds, Interval: time.Hour, Holder: "a", Logger: h.logger})
	return map[string]func(context.Context){store.LeaseHealth: health.Run, store.LeaseDiscovery: discovery.Run}
}

// hanging registers n Providers in a store on the bubble's clock.
func hanging(t *testing.T, n int) (*harness, []*v1.Provider) {
	h := newHarness(t)
	h.st = memory.New(memory.WithClock(time.Now))
	list := make([]*v1.Provider, n)
	for i := range list {
		list[i] = h.provider(t, fmt.Sprintf("slow-%d", i), v1.DialectOpenAI, "http://slow.example", func(p *v1.Provider) {
			p.Spec.Health.Mode, p.Spec.Discovery.Mode = v1.HealthProbe, v1.DiscoveryAuto
		})
	}
	return h, list
}

// TestLeaseIsKeptWhileUpstreamsHang: a tick that waits for Providers that
// do not answer keeps its lease, so no second replica does the same work
// beside it.
func TestLeaseIsKeptWhileUpstreamsHang(t *testing.T) {
	for _, name := range []string{store.LeaseHealth, store.LeaseDiscovery} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, _ := hanging(t, 40)
				clients := &hangingClients{}
				ctx, stop := context.WithCancel(t.Context())
				var running sync.WaitGroup
				running.Go(func() { jobs(h, h.st, clients)[name](ctx) })
				// 40 probes, 8 at a time, take 25 seconds; one list takes
				// the Provider's timeout of 10 minutes.
				for range 24 {
					time.Sleep(time.Second)
					synctest.Wait()
					if clients.waiting.Load() == 0 {
						t.Fatal("the job waits for no upstream")
					}
					if held, err := h.st.Leases().Acquire(ctx, name, "b", store.LeaseTTL); err != nil || held {
						t.Fatalf("a second replica took the lease: %v, %v", held, err)
					}
				}
				stop()
				running.Wait()
			})
		})
	}
}

// TestLostLeaseEndsTheTick: a job whose lease another replica took stops
// waiting for its upstreams and writes nothing about them.
func TestLostLeaseEndsTheTick(t *testing.T) {
	for _, name := range []string{store.LeaseHealth, store.LeaseDiscovery} {
		t.Run(name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				h, providers := hanging(t, 40)
				st := &lapsing{Store: h.st}
				clients := &hangingClients{}
				ctx, stop := context.WithCancel(t.Context())
				var running sync.WaitGroup
				running.Go(func() { jobs(h, st, clients)[name](ctx) })
				time.Sleep(time.Second)
				st.lost.Store(true)
				time.Sleep(store.LeaseRenew)
				synctest.Wait()
				if n := clients.waiting.Load(); n != 0 {
					t.Errorf("%d requests still wait after the lease went", n)
				}
				for _, p := range providers {
					if got := h.get(t, p.Status.ID).Status.Health; got != nil {
						t.Errorf("%s: health %+v from a tick that lost its lease", p.Metadata.Name, got)
						break
					}
				}
				stop()
				running.Wait()
			})
		})
	}
}

// TestProbesRunSideBySide: a Provider that hangs costs a tick one probe
// budget, however many hang with it.
func TestProbesRunSideBySide(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		h, providers := hanging(t, probesAtOnce)
		job := NewHealth(HealthOptions{Store: h.st, Clients: &hangingClients{}, Credentials: h.creds, Interval: time.Hour, Holder: "a", Logger: h.logger})
		job.acquire(t.Context())
		start := time.Now()
		job.Tick(t.Context())
		if took := time.Since(start); took != probeBudget {
			t.Errorf("a tick over %d Providers that hang took %s, want %s", len(providers), took, probeBudget)
		}
		for _, p := range providers {
			if got := h.get(t, p.Status.ID).Status.Health; got == nil || got.LastError == "" {
				t.Errorf("%s: health %+v, want the failure", p.Metadata.Name, got)
			}
		}
	})
}

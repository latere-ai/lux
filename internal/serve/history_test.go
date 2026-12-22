// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"latere.ai/x/pkg/metrics"

	"latere.ai/x/lux/internal/store"
	"latere.ai/x/lux/internal/store/memory"
	v1 "latere.ai/x/lux/manifest/v1"
	"latere.ai/x/lux/metering"
)

// The clock of the deletion's tests: the end of a month that is longer than
// the one thirteen months before it, so the last day to keep is clamped.
var (
	historyNow = time.Date(2027, 3, 31, 12, 0, 0, 0, time.UTC)
	historyDue = time.Date(2026, 2, 28, 12, 0, 0, 0, time.UTC)
)

// TestHistory holds the deletion of old rows to its rules on the memory
// store; TestPostgresHistory runs the same cases on Postgres.
func TestHistory(t *testing.T) {
	historyCases(t, func(_ *testing.T, now func() time.Time) store.Store { return memory.New(memory.WithClock(now)) })
}

// historyCases runs every case on an empty store of its own, whose clock is
// the harness's.
func historyCases(t *testing.T, open func(t *testing.T, now func() time.Time) store.Store) {
	for _, c := range []struct {
		name string
		run  func(t *testing.T, r *historyRig)
	}{
		{"only what is due goes", historyDeletesWhatIsDue},
		{"an open window stays", historyKeepsAnOpenWindow},
		{"batches", historyDeletesInBatches},
		{"another replica holds the lease", historyNeedsTheLease},
		{"the tails go on", historyLeavesTheTails},
		{"a failure", historyFails},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			c.run(t, &historyRig{harness: h, st: open(t, h.clock)})
		})
	}
}

// historyRig is a harness over the store under test.
type historyRig struct {
	*harness
	st store.Store
}

// at sets the clock.
func (r *historyRig) at(now time.Time) { r.advance(now.Sub(r.clock())) }

// job is the deletion on a replica named holder.
func (r *historyRig) job(holder string, batch int) *History {
	return NewHistory(HistoryOptions{Store: r.st, Batch: batch, Holder: holder, Logger: r.logger, Now: r.clock})
}

func (r *historyRig) pass(t *testing.T, h *History) {
	t.Helper()
	if err := h.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// deleted stores a Key and deletes it at the instant at, never when zero.
func (r *historyRig) deleted(t *testing.T, name string, at time.Time) *v1.Key {
	t.Helper()
	k := &v1.Key{Metadata: v1.ObjectMeta{Name: name}, Status: v1.KeyStatus{ID: v1.NewID(v1.PrefixKey, r.clock(), nil), Owner: subject, Warnings: []string{}}}
	if _, err := r.st.Objects().Put(t.Context(), k, 0); err != nil {
		t.Fatal(err)
	}
	if !at.IsZero() {
		back := r.clock()
		r.at(at)
		defer r.at(back)
		if err := r.st.Objects().Delete(t.Context(), v1.KindKey, k.Status.ID); err != nil {
			t.Fatal(err)
		}
	}
	return k
}

// holds reports whether the store still has a row under the id, live or
// deleted: a create over it is a conflict, and one over a free id is rolled
// back.
func (r *historyRig) holds(t *testing.T, k *v1.Key) bool {
	t.Helper()
	probe := &v1.Key{Metadata: v1.ObjectMeta{Name: "probe"}, Status: v1.KeyStatus{ID: k.Status.ID, Owner: subject, Warnings: []string{}}}
	var put error
	err := r.st.Transact(t.Context(), func(tx store.Store) error {
		_, put = tx.Objects().Put(t.Context(), probe, 0)
		return errOutage
	})
	if put == nil {
		return false
	}
	if !strings.Contains(put.Error(), "already used") {
		t.Fatalf("probe %s: %v, %v", k.Metadata.Name, put, err)
	}
	return true
}

// event journals one event of the object at the instant at, acknowledged or
// still waiting.
func (r *historyRig) event(t *testing.T, id, object string, at time.Time, acknowledged bool) {
	t.Helper()
	if _, err := r.st.Journal().Append(t.Context(), store.Event{ID: id, ObjectID: object, Type: "key.updated", At: at}); err != nil {
		t.Fatal(err)
	}
	if acknowledged {
		if err := r.st.Journal().Acknowledge(t.Context(), id); err != nil {
			t.Fatal(err)
		}
	}
}

// events are the ids of the journal's rows in global order.
func (r *historyRig) events(t *testing.T) []string {
	t.Helper()
	rows, err := r.st.Journal().Since(t.Context(), 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	ids := []string{}
	for _, e := range rows {
		ids = append(ids, e.ID)
	}
	return ids
}

func (r *historyRig) window(t *testing.T, key string, ends time.Time) {
	t.Helper()
	if _, err := r.st.Counters().Add(t.Context(), key, 7, ends); err != nil {
		t.Fatal(err)
	}
}

// windows are those of keys that have a row.
func (r *historyRig) windows(t *testing.T, keys ...string) []string {
	t.Helper()
	have, err := r.st.Counters().Read(t.Context(), keys)
	if err != nil {
		t.Fatal(err)
	}
	return slices.DeleteFunc(slices.Clone(keys), func(k string) bool { _, ok := have[k]; return !ok })
}

func wantIDs(t *testing.T, what string, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("%s = %v, want %v", what, got, want)
	}
}

// historyDeletesWhatIsDue: a row goes at thirteen calendar months and not a
// second before, a live object and an object an undelivered event names
// stay, so do that event and the newest acknowledged one whatever their
// age, a name taken again is untouched, and a second pass finds nothing.
func historyDeletesWhatIsDue(t *testing.T, r *historyRig) {
	old := historyDue.AddDate(-2, 0, 0)
	r.at(old)
	due := r.deleted(t, "due", historyDue)
	later := r.deleted(t, "later", historyDue.Add(time.Second))
	waiting := r.deleted(t, "waiting", old.Add(time.Hour))
	live := r.deleted(t, "live", time.Time{})
	r.at(historyDue.Add(time.Minute))
	again := r.deleted(t, "due", time.Time{})

	r.event(t, "evt_old", due.Status.ID, old, true)
	r.event(t, "evt_waiting", waiting.Status.ID, old, false)
	r.event(t, "evt_live", live.Status.ID, old, true)
	r.event(t, "evt_due", due.Status.ID, historyDue, true)
	r.event(t, "evt_later", later.Status.ID, historyDue.Add(time.Second), true)
	r.event(t, "evt_newest", live.Status.ID, old, true)

	keys := []string{"key:a:spend:1", "key:a:spend:2", "key:a:spend:none", "budget:b:spend:none@1", "events:sink:since"}
	r.window(t, keys[0], historyDue)
	r.window(t, keys[1], historyDue.Add(time.Second))
	for _, k := range keys[2:] {
		r.window(t, k, time.Time{})
	}

	r.at(historyNow)
	h := r.job("a", 0)
	r.pass(t, h)
	check := func() {
		t.Helper()
		for _, c := range []struct {
			k    *v1.Key
			want bool
		}{{due, false}, {later, true}, {waiting, true}, {live, true}, {again, true}} {
			if got := r.holds(t, c.k); got != c.want {
				t.Errorf("the row of %s %s is there: %v, want %v", c.k.Metadata.Name, c.k.Status.ID, got, c.want)
			}
		}
		if got, _, err := r.st.Objects().ByName(t.Context(), v1.KindKey, "due"); err != nil || got.ID() != again.Status.ID {
			t.Errorf("the name taken again leads to %v, %v", got, err)
		}
		wantIDs(t, "the journal", r.events(t), []string{"evt_waiting", "evt_later", "evt_newest"})
		wantIDs(t, "the counters", r.windows(t, keys...), keys[1:])
	}
	check()
	line := r.logged()
	for _, want := range []string{"level=INFO", "history: deleted old rows", "deleted_objects=1", "events=3", "spend_windows=1", "months=13", "before=2026-02-28T12:00:00.000Z"} {
		if !strings.Contains(line, want) {
			t.Errorf("the log lacks %q:\n%s", want, line)
		}
	}

	r.pass(t, h)
	check()
	if got := r.logged(); got != line {
		t.Errorf("a pass that deleted nothing logged:\n%s", strings.TrimPrefix(got, line))
	}

	// The event is delivered: it goes with the next pass, its object with it.
	if err := r.st.Journal().Acknowledge(t.Context(), "evt_waiting"); err != nil {
		t.Fatal(err)
	}
	r.pass(t, h)
	if r.holds(t, waiting) {
		t.Error("an object whose events are all delivered stayed")
	}
	wantIDs(t, "the journal after the delivery", r.events(t), []string{"evt_later", "evt_newest"})
}

// historyKeepsAnOpenWindow: a counter carries the end of the window that
// created it, and its key names the window's start alone. A spend limit
// moved from a minute to the longest window at that start goes on in the
// same row, which stays until the long window is over.
func historyKeepsAnOpenWindow(t *testing.T, r *historyRig) {
	longest := v1.Window(v1.DurationOf(v1.WindowMax))
	start, ends := metering.Window(longest, historyNow, time.Time{})
	minute := metering.CounterKey(metering.ScopeKeySpend, "key_1", "1m", start, time.Time{})
	open := metering.CounterKey(metering.ScopeKeySpend, "key_1", longest, ends.Add(-time.Second), time.Time{})
	if minute != open {
		t.Fatalf("the two windows are not one row: %s and %s", minute, open)
	}
	r.window(t, open, start.Add(time.Minute))
	r.at(ends.Add(-time.Second))
	r.pass(t, r.job("a", 0))
	wantIDs(t, "the counters in the last second of the window", r.windows(t, open), []string{open})
	r.at(start.Add(time.Minute).AddDate(0, HistoryMonths, 0))
	r.pass(t, r.job("a", 0))
	wantIDs(t, "the counters after the window", r.windows(t, open), []string{})
}

// historyDeletesInBatches: one pass deletes every due row, in statements of
// at most Batch rows, and ends at the first that is not full.
func historyDeletesInBatches(t *testing.T, r *historyRig) {
	old := historyDue.AddDate(-1, 0, 0)
	r.at(old)
	var keys []string
	for i := range 5 {
		if i < 3 {
			r.deleted(t, "gone-"+strconv.Itoa(i), old.Add(time.Duration(i)*time.Second))
		}
		if i < 4 {
			r.event(t, "evt_"+strconv.Itoa(i), "key_a", old, true)
		}
		keys = append(keys, "key:a:spend:"+strconv.Itoa(i))
		r.window(t, keys[i], old)
	}
	r.event(t, "evt_newest", "key_a", historyNow, true)
	r.at(historyNow)
	reg := metrics.NewRegistry()
	r.pass(t, NewHistory(HistoryOptions{Store: store.Instrument(r.st, reg), Batch: 2, Holder: "a", Logger: r.logger, Now: r.clock}))
	wantIDs(t, "the journal", r.events(t), []string{"evt_newest"})
	wantIDs(t, "the counters", r.windows(t, keys...), []string{})
	for op, want := range map[string]uint64{"Objects.Prune": 2, "Journal.Prune": 3, "Counters.Prune": 3, "Leases.Acquire": 8} {
		if got := ops(reg, op); got != want {
			t.Errorf("%s ran %d times, want %d", op, got, want)
		}
	}
	if got := r.logged(); !strings.Contains(got, "deleted_objects=3 events=4 spend_windows=5") {
		t.Errorf("the log does not carry the sums of the batches:\n%s", got)
	}
}

// historyNeedsTheLease: a replica deletes nothing while another holds the
// lease, stops at the batch in which it loses it, and deletes once the
// lease has lapsed.
func historyNeedsTheLease(t *testing.T, r *historyRig) {
	old := historyDue.AddDate(-1, 0, 0)
	for i := range 6 {
		r.event(t, "evt_"+strconv.Itoa(i), "key_a", old, true)
	}
	all := r.events(t)
	r.at(historyNow)
	if held, err := r.st.Leases().Acquire(t.Context(), store.LeaseUsage, "b", store.LeaseTTL); err != nil || !held {
		t.Fatalf("Acquire = %v, %v", held, err)
	}
	r.pass(t, r.job("a", 2))
	wantIDs(t, "the journal while another holds the lease", r.events(t), all)
	if got := r.logged(); got != "" {
		t.Errorf("a replica without the lease logged:\n%s", got)
	}
	r.advance(store.LeaseTTL)
	// The lease lapses under a after its first batch of events, and b takes it.
	taken := &takenLease{Store: r.st, after: 2, take: func() {
		r.advance(store.LeaseTTL)
		if held, err := r.st.Leases().Acquire(t.Context(), store.LeaseUsage, "b", store.LeaseTTL); err != nil || !held {
			t.Errorf("Acquire by b = %v, %v", held, err)
		}
	}}
	r.pass(t, NewHistory(HistoryOptions{Store: taken, Batch: 2, Holder: "a", Logger: r.logger, Now: r.clock}))
	wantIDs(t, "the journal after losing the lease", r.events(t), all[2:])
	r.advance(store.LeaseTTL)
	r.pass(t, r.job("a", 2))
	wantIDs(t, "the journal after the lease lapsed", r.events(t), all[5:])
}

// takenLease runs take before the Acquire that follows the first after ones.
type takenLease struct {
	store.Store
	after int
	take  func()
}

func (l *takenLease) Leases() store.Leases { return takenLeases{l.Store.Leases(), l} }

type takenLeases struct {
	store.Leases
	of *takenLease
}

func (l takenLeases) Acquire(ctx context.Context, name, holder string, ttl time.Duration) (bool, error) {
	if l.of.after == 0 {
		l.of.take()
	}
	l.of.after--
	return l.Leases.Acquire(ctx, name, holder, ttl)
}

// followed is the Key cache's follower: the ids of the rows its tail read.
type followed []string

func (f *followed) Follow(_ context.Context, events []store.Event) {
	for _, e := range events {
		*f = append(*f, e.ID)
	}
}

// historyLeavesTheTails: the Key cache's tail and discovery's, one that has
// read nothing and one that stopped at a row that is gone, go on at the
// oldest row left, and both read the row journalled after the deletion.
func historyLeavesTheTails(t *testing.T, r *historyRig) {
	ctx := t.Context()
	old := historyDue.AddDate(-1, 0, 0)
	for i := range 5 {
		r.event(t, "evt_"+strconv.Itoa(i), "key_a", old, true)
	}
	r.event(t, "evt_kept", "key_a", historyNow, true)
	r.at(historyNow)
	var fresh, behind followed
	cache := func(f *followed, after int64) *KeyCache {
		c := NewKeyCache(KeyCacheOptions{Store: r.st, Follower: f, Logger: r.logger, Now: r.clock})
		c.after = after
		return c
	}
	discovery := func(holder string, after int64) *Discovery {
		d := NewDiscovery(DiscoveryOptions{Store: r.st, Clients: r.clients, Credentials: r.creds, Holder: holder, Logger: r.logger, Now: r.clock})
		d.after = after
		return d
	}
	atEnd := cache(&followed{}, 0)
	atEnd.Tail(ctx)

	r.pass(t, r.job("a", 2))
	wantIDs(t, "the journal", r.events(t), []string{"evt_kept"})
	c1, c2 := cache(&fresh, 0), cache(&behind, 2)
	c1.Tail(ctx)
	c2.Tail(ctx)
	d1 := discovery("a", 0)
	d1.acquire(ctx)
	d2 := discovery("a", 2)
	d2.held = true
	d2.Tail(ctx)
	rows, err := r.st.Journal().Since(ctx, 0, 0)
	if err != nil {
		t.Fatal(err)
	}
	for name, after := range map[string]int64{"a new Key cache": c1.after, "a Key cache behind": c2.after, "a new discovery holder": d1.after, "a discovery holder behind": d2.after} {
		if after != rows[0].GSeq {
			t.Errorf("%s stands at %d, want %d", name, after, rows[0].GSeq)
		}
	}

	// All of them, and one that had read the whole journal before the
	// deletion, read what comes after it.
	r.event(t, "evt_next", "key_a", historyNow, false)
	var next followed
	atEnd.o.Follower = &next
	for _, c := range []*KeyCache{atEnd, c1, c2} {
		c.Tail(ctx)
	}
	d1.Tail(ctx)
	d2.Tail(ctx)
	wantIDs(t, "the tail that was at the end", next, []string{"evt_next"})
	wantIDs(t, "the new tail", fresh, []string{"evt_kept", "evt_next"})
	wantIDs(t, "the tail behind", behind, []string{"evt_kept", "evt_next"})
	if d1.after != rows[0].GSeq+1 || d2.after != rows[0].GSeq+1 {
		t.Errorf("discovery stands at %d and %d, want %d", d1.after, d2.after, rows[0].GSeq+1)
	}
}

// historyFails: a pass the store fails part of the way answers the failure
// and still logs what it deleted, and the next pass deletes the rest.
func historyFails(t *testing.T, r *historyRig) {
	old := historyDue.AddDate(-1, 0, 0)
	r.at(old)
	r.deleted(t, "gone", old)
	r.window(t, "key:a:spend:1", old)
	r.at(historyNow)
	down := &atomic.Bool{}
	down.Store(true)
	h := NewHistory(HistoryOptions{Store: &pruneOutage{r.st, down}, Holder: "a", Logger: r.logger, Now: r.clock})
	if err := h.Pass(t.Context()); err == nil || !strings.Contains(err.Error(), "deleting the acknowledged events") {
		t.Fatalf("Pass = %v", err)
	}
	if got := r.logged(); !strings.Contains(got, "deleted_objects=1 events=0 spend_windows=0") {
		t.Errorf("the log of a pass that failed:\n%s", got)
	}
	down.Store(false)
	r.pass(t, h)
	wantIDs(t, "the counters after the next pass", r.windows(t, "key:a:spend:1"), []string{})
}

// pruneOutage is a store whose journal answers no Prune while down.
type pruneOutage struct {
	store.Store
	down *atomic.Bool
}

func (o *pruneOutage) Journal() store.Journal { return pruneOutageJournal{o.Store.Journal(), o.down} }

type pruneOutageJournal struct {
	store.Journal
	down *atomic.Bool
}

func (j pruneOutageJournal) Prune(ctx context.Context, before time.Time, limit int) (int, error) {
	if j.down.Load() {
		return 0, errOutage
	}
	return j.Journal.Prune(ctx, before, limit)
}

// TestHistoryRun: Run passes at start and on every interval, a pass that
// fails is logged and the next one runs, and Run ends with its context.
func TestHistoryRun(t *testing.T) {
	h := newHarness(t)
	r := &historyRig{harness: h, st: h.st}
	r.at(historyNow)
	r.window(t, "key:a:spend:1", historyDue)
	down := &atomic.Bool{}
	down.Store(true)
	job := NewHistory(HistoryOptions{Store: &pruneOutage{h.st, down}, Interval: 10 * time.Millisecond, Holder: "a", Logger: h.logger, Now: h.clock})
	ctx, stop := context.WithCancel(t.Context())
	stopped := make(chan struct{})
	go func() { defer close(stopped); job.Run(ctx) }()
	waitFor(t, func() bool { return strings.Contains(h.logged(), "history: a deletion pass failed") })
	down.Store(false)
	waitFor(t, func() bool { return len(r.windows(t, "key:a:spend:1")) == 0 })
	r.window(t, "key:a:spend:2", historyDue)
	waitFor(t, func() bool { return len(r.windows(t, "key:a:spend:2")) == 0 })
	stop()
	<-stopped
}

// TestHistoryCutoff: the cutoff is the same day and time thirteen months
// before, or that month's last day when it is shorter, in UTC, and is never
// closer than the longest spend window.
func TestHistoryCutoff(t *testing.T) {
	for now, want := range map[string]string{
		"2026-12-22T14:30:00Z":      "2025-11-22T14:30:00Z",
		"2027-03-31T12:00:00Z":      "2026-02-28T12:00:00Z",
		"2029-03-31T12:00:00Z":      "2028-02-29T12:00:00Z",
		"2027-01-31T00:00:00Z":      "2025-12-31T00:00:00Z",
		"2027-07-31T23:59:59Z":      "2026-06-30T23:59:59Z",
		"2027-04-01T01:00:00+02:00": "2026-02-28T23:00:00Z",
	} {
		at, err := time.Parse(time.RFC3339, now)
		if err != nil {
			t.Fatal(err)
		}
		if got := historyCutoff(at).Format(time.RFC3339); got != want {
			t.Errorf("the cutoff at %s = %s, want %s", now, got, want)
		}
	}
	for d := range 8 * 366 {
		now := historyNow.AddDate(0, 0, d)
		if kept := now.Sub(historyCutoff(now)); kept <= v1.WindowMax {
			t.Fatalf("at %s a row is kept for %s, and a window runs up to %s", now, kept, v1.WindowMax)
		}
	}
}

// TestHistoryPeriodIsDocumented: the pages that tell an operator and a
// builder how long old rows stay name HistoryMonths.
func TestHistoryPeriodIsDocumented(t *testing.T) {
	for path, sentence := range map[string]string{
		"../../docs/security.md":                    "The %d months of deleted objects, events, and spend counters are calendar months",
		"../../specs/010-state.md":                  "Each is kept %d calendar months",
		"../../specs/012-request-log-and-events.md": "an acknowledged row stays %d calendar months",
	} {
		data, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			t.Fatal(err)
		}
		if want := fmt.Sprintf(sentence, HistoryMonths); !strings.Contains(strings.Join(strings.Fields(string(data)), " "), want) {
			t.Errorf("%s does not say %q", path, want)
		}
	}
}

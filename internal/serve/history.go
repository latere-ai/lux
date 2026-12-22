// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"latere.ai/x/lux/internal/store"
)

// The deletion of history: on the replica holding the usage lease, every
// day, the rows that only tell what was are deleted once they are
// HistoryMonths old. They are the objects deleted that long ago, the events
// the sink acknowledged, and the spend windows that ended.
const (
	// HistoryMonths is how many calendar months such a row is kept, the one
	// period for all three. It is longer than v1.WindowMax, the longest a
	// spend window runs, so a row whose window is still open is never due,
	// even one a shorter window of the same start created.
	HistoryMonths = 13
	// DefaultHistoryInterval is how often a pass runs.
	DefaultHistoryInterval = 24 * time.Hour
	// historyBatch is the rows one statement deletes, few enough that a
	// first pass over years of rows holds a connection and its row locks
	// for a fraction of a second at a time.
	historyBatch = 1000
)

// HistoryOptions is what the deletion runs under.
type HistoryOptions struct {
	Store store.Store
	// Interval is how often a pass runs; zero is DefaultHistoryInterval.
	Interval time.Duration
	// Batch is the rows of one statement; zero is a thousand.
	Batch int
	// Holder names this replica in the lease row; empty is the host and
	// the process id.
	Holder string
	// Logger receives the developer's lines; nil is slog.Default.
	Logger *slog.Logger
	// Now is the clock; nil is time.Now.
	Now func() time.Time
}

// History is the deletion job on one replica.
type History struct{ o HistoryOptions }

// NewHistory constructs the job; Run starts it.
func NewHistory(o HistoryOptions) *History {
	if o.Interval <= 0 {
		o.Interval = DefaultHistoryInterval
	}
	if o.Batch <= 0 {
		o.Batch = historyBatch
	}
	if o.Holder == "" {
		o.Holder = store.DefaultHolder()
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	return &History{o: o}
}

// Run passes at once and then every Interval until ctx ends, on the replica
// that holds the usage lease.
func (h *History) Run(ctx context.Context) {
	t := time.NewTicker(h.o.Interval)
	defer t.Stop()
	for {
		if err := h.Pass(ctx); err != nil && ctx.Err() == nil {
			h.o.Logger.ErrorContext(ctx, "history: a deletion pass failed; what is left waits for the next pass", "err", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
	}
}

// Pass deletes every row that is due, when this replica holds the usage
// lease, and logs one line with the counts when any went, also for a pass
// that failed part of the way.
func (h *History) Pass(ctx context.Context) (err error) {
	started := h.o.Now()
	before := historyCutoff(started)
	var objects, events, windows int
	defer func() {
		if objects+events+windows > 0 {
			h.o.Logger.InfoContext(ctx, "history: deleted old rows", "deleted_objects", objects, "events", events, "spend_windows", windows,
				"months", HistoryMonths, "before", before, "duration_ms", h.o.Now().Sub(started).Milliseconds())
		}
	}()
	if objects, err = h.batches(ctx, before, h.o.Store.Objects().Prune); err != nil {
		return fmt.Errorf("deleting the deleted objects: %w", err)
	}
	if events, err = h.batches(ctx, before, h.o.Store.Journal().Prune); err != nil {
		return fmt.Errorf("deleting the acknowledged events: %w", err)
	}
	if windows, err = h.batches(ctx, before, h.o.Store.Counters().Prune); err != nil {
		return fmt.Errorf("deleting the ended spend windows: %w", err)
	}
	return nil
}

// batches runs one collection's Prune a batch at a time while this replica
// holds the lease, until a batch is not full, and answers the rows deleted.
// The lease is renewed before every batch.
func (h *History) batches(ctx context.Context, before time.Time, prune func(context.Context, time.Time, int) (int, error)) (int, error) {
	total := 0
	for {
		held, err := h.o.Store.Leases().Acquire(ctx, store.LeaseUsage, h.o.Holder, store.LeaseTTL)
		if err != nil {
			return total, fmt.Errorf("acquiring the usage lease: %w", err)
		}
		if !held {
			return total, nil
		}
		n, err := prune(ctx, before, h.o.Batch)
		if err != nil {
			return total, err
		}
		total += n
		if n < h.o.Batch {
			return total, nil
		}
	}
}

// historyCutoff is the instant HistoryMonths calendar months before now in
// UTC: the same day and time of that month, or the month's last day when it
// is shorter, since time.AddDate would run into the month after and make a
// row due before its months are over.
func historyCutoff(now time.Time) time.Time {
	now = now.UTC()
	first := time.Date(now.Year(), now.Month()-HistoryMonths, 1, now.Hour(), now.Minute(), now.Second(), now.Nanosecond(), time.UTC)
	last := first.AddDate(0, 1, -1).Day()
	return first.AddDate(0, 0, min(now.Day(), last)-1)
}

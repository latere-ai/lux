// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package memory

import (
	"context"
	"errors"
	"maps"
	"slices"
	"time"

	"latere.ai/x/lux/internal/store"
)

type counterRow struct {
	value     int64
	expiresAt time.Time
}

type counters struct{ s *Store }

// Add implements store.Counters. The write lock is what makes it atomic:
// a thousand callers add a thousand deltas and each reads a total no
// other caller is half-way through changing.
func (c counters) Add(ctx context.Context, key string, delta int64, expiresAt time.Time) (int64, error) {
	if key == "" {
		return 0, errors.New("memory: Counters.Add with no key")
	}
	var total int64
	err := c.s.write(ctx, func(st *state) error {
		row, ok := st.counters[key]
		if !ok {
			row.expiresAt = expiresAt
		}
		row.value += delta
		st.counters[key] = row
		total = row.value
		return nil
	})
	return total, err
}

// Read implements store.Counters.
func (c counters) Read(ctx context.Context, keys []string) (map[string]int64, error) {
	out := make(map[string]int64, len(keys))
	err := c.s.read(ctx, func(st *state) error {
		for _, k := range keys {
			if row, ok := st.counters[k]; ok {
				out[k] = row.value
			}
		}
		return nil
	})
	return out, err
}

// Prune implements store.Counters.
func (c counters) Prune(ctx context.Context, before time.Time, limit int) (int, error) {
	n := 0
	err := c.s.write(ctx, func(st *state) error {
		expired := map[string]time.Time{}
		for k, row := range st.counters {
			if !row.expiresAt.IsZero() && !row.expiresAt.After(before) {
				expired[k] = row.expiresAt
			}
		}
		for _, k := range oldest(expired, limit) {
			delete(st.counters, k)
			n++
		}
		return nil
	})
	return n, err
}

// oldest is the keys of at in the order of their times, at most limit of them;
// a limit of 0 or less is every key.
func oldest(at map[string]time.Time, limit int) []string {
	keys := slices.SortedFunc(maps.Keys(at), func(a, b string) int { return at[a].Compare(at[b]) })
	if limit > 0 && len(keys) > limit {
		keys = keys[:limit]
	}
	return keys
}

var _ store.Counters = counters{}

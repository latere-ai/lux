// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

//go:build postgres

package serve

import (
	"testing"
	"time"

	"latere.ai/x/lux/internal/store"
	"latere.ai/x/lux/internal/store/postgres"
	"latere.ai/x/lux/internal/store/postgres/pgtest"
)

// TestPostgresHistory runs the cases of TestHistory on Postgres, each on a
// database of its own through a pool of two connections.
func TestPostgresHistory(t *testing.T) {
	historyCases(t, func(t *testing.T, now func() time.Time) store.Store {
		t.Helper()
		s, _, err := postgres.Connect(t.Context(), postgres.Options{URL: pgtest.URL(t), MaxConns: 2, Now: now})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		return s
	})
}

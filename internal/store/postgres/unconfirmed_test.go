// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package postgres

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// unsent is an error from before a statement reached the server.
type unsent struct{ error }

func (unsent) SafeToRetry() bool { return true }

// TestUnconfirmedWritesAreNamed: an error that leaves open whether the
// server applied the write says so around its cause, and one that settles
// it is left as it is.
func TestUnconfirmedWritesAreNamed(t *testing.T) {
	_, refused := pgconn.Connect(t.Context(), "postgres://127.0.0.1:1/lux")
	if refused == nil {
		t.Fatal("something serves Postgres at port 1")
	}
	for _, tc := range []struct {
		name string
		err  error
		open bool
	}{
		{"the connection broke", io.ErrUnexpectedEOF, true},
		{"the context ended", context.DeadlineExceeded, true},
		{"the server refused it", &pgconn.PgError{Code: "40P01"}, false},
		{"the server rolled back", pgx.ErrTxCommitRollback, false},
		{"nothing was sent", unsent{errors.New("conn closed")}, false},
		{"no connection", refused, false},
	} {
		got := unconfirmed(tc.err)
		if !tc.open {
			if got.Error() != tc.err.Error() {
				t.Errorf("%s: an error that settles the write was changed: %v", tc.name, got)
			}
			continue
		}
		if !errors.Is(got, tc.err) || !strings.Contains(got.Error(), "the write may stand") {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}

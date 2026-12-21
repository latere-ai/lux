// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"

	"latere.ai/x/lux/internal/serve"
	"latere.ai/x/lux/internal/store"
	v1 "latere.ai/x/lux/manifest/v1"
)

// The events an apply, a rotate, and a delete raise, spec 012's rows for
// the API: <kind>.created, .updated, .deleted, and key.rotated, with
// the data of each row, journalled inside the transaction that writes
// the object so the row commits with it. The Key cache of spec 007
// evicts on key.updated, key.rotated, key.deleted, budget.updated, and
// budget.deleted, so those are raised exactly when the object changed.

// eventPrefix is the type's first half per kind.
func eventPrefix(kind string) string {
	switch kind {
	case v1.KindProvider:
		return "provider"
	case v1.KindModel:
		return "model"
	case v1.KindKey:
		return "key"
	default:
		return "budget"
	}
}

// journal writes one event of the request into tx.
func (c *call) journal(ctx context.Context, tx store.Store, typ string, obj v1.Object, data any) error {
	return serve.AppendEvent(ctx, tx.Journal(), serve.Event{
		ID: c.h.o.NewID(v1.PrefixEvent), Type: typ, At: c.start, Subject: c.caller.Subject,
		Reason: serve.ReasonRequest, RequestID: c.id, Object: obj, Data: data,
	})
}

// committed tells this replica's caches that a mutation committed.
func (c *call) committed(ctx context.Context) {
	if c.h.o.Committed != nil {
		c.h.o.Committed(ctx)
	}
}

// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"context"
	"time"

	"latere.ai/x/lux/internal/events"
	"latere.ai/x/lux/internal/store"
	v1 "latere.ai/x/lux/manifest/v1"
)

// appendEvent journals one server-raised event about obj with data.
func appendEvent(ctx context.Context, j store.Journal, typ, reason string, obj v1.Object, data any, now time.Time, newID func() string) error {
	return events.Append(ctx, j, events.Event{ID: newID(), Type: typ, At: now, Reason: reason, Object: obj, Data: data})
}

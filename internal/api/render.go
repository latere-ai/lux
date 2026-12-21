// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"

	"latere.ai/x/lux/internal/serve"
	v1 "latere.ai/x/lux/manifest/v1"
)

// render fills the read-time status of a Key or a Budget from the
// counters, spec 007's RenderKey and RenderBudget, and leaves the other
// kinds as the store returned them. No object carries a value: a Key's
// status.value is the create and rotate responses' alone and is set
// after this, and a Provider's credential value has no encoding.
func (c *call) render(ctx context.Context, obj v1.Object) *Error {
	var err error
	switch x := obj.(type) {
	case *v1.Key:
		x.Status.Value = ""
		err = serve.RenderKey(ctx, c.h.o.Store, x, c.h.o.Now())
	case *v1.Budget:
		err = serve.RenderBudget(ctx, c.h.o.Store, x, c.h.o.Now())
	}
	if err != nil {
		return mapError(err)
	}
	return nil
}

// renderWritten is render after a commit. The write stands whatever the
// read of its counters does, and a Key's value is in this answer alone, so
// a failure is logged and the object is answered without the members that
// were not read.
func (c *call) renderWritten(ctx context.Context, obj v1.Object) {
	if err := c.render(ctx, obj); err != nil {
		c.h.logger.ErrorContext(ctx, "api: reading the counters of an object that was written; the answer leaves them out", "request_id", c.id, "kind", obj.Kind(), "id", obj.ID(), "err", err.Detail)
	}
}

// versionOf is the status.version the store wrote back, 0 for a value
// that is none of the four kinds.
func versionOf(obj v1.Object) int64 {
	switch x := obj.(type) {
	case *v1.Provider:
		return x.Status.Version
	case *v1.Model:
		return x.Status.Version
	case *v1.Key:
		return x.Status.Version
	case *v1.Budget:
		return x.Status.Version
	}
	return 0
}

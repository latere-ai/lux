// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package bootstrap

import (
	"latere.ai/x/lux/internal/events"
	v1 "latere.ai/x/lux/manifest/v1"
)

// The events a bootstrap write raises are spec 012's rows for an apply,
// <kind>.created and <kind>.updated, with the data /v1 writes for them,
// so a sink and the Key cache read a bootstrapped object's change as
// they read any other; the reason is events.ReasonBootstrap, and the
// subject and request id are empty, because no caller made the change.

// eventType is the type of the row for a created or an updated object.
func eventType(kind string, created bool) string {
	switch {
	case kind == v1.KindProvider && created:
		return events.ProviderCreated
	case kind == v1.KindProvider:
		return events.ProviderUpdated
	case kind == v1.KindModel && created:
		return events.ModelCreated
	case kind == v1.KindModel:
		return events.ModelUpdated
	case kind == v1.KindKey:
		// A Key is created or left alone, never updated here.
		return events.KeyCreated
	case created:
		return events.BudgetCreated
	default:
		return events.BudgetUpdated
	}
}

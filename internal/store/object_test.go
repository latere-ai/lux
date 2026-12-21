// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package store_test

import (
	"strings"
	"testing"
	"time"

	"latere.ai/x/lux/internal/store"
	v1 "latere.ai/x/lux/manifest/v1"
)

// other is an object of none of the four kinds.
type other struct{ v1.Object }

// TestObjectHelpersCoverEveryKind: the identity a writer sets is the one
// each kind reads back, with the labels and the id prefix of the kind.
func TestObjectHelpersCoverEveryKind(t *testing.T) {
	at := time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)
	meta := v1.ObjectMeta{Labels: map[string]string{"a": "b"}}
	for prefix, obj := range map[string]v1.Object{
		v1.PrefixProvider: &v1.Provider{Metadata: meta},
		v1.PrefixModel:    &v1.Model{Metadata: meta},
		v1.PrefixKey:      &v1.Key{Metadata: meta},
		v1.PrefixBudget:   &v1.Budget{Metadata: meta},
	} {
		if got := store.PrefixOf(obj.Kind()); got != prefix {
			t.Errorf("PrefixOf(%s) = %q, want %q", obj.Kind(), got, prefix)
		}
		store.SetIdentity(obj, prefix+"1", "alice", at)
		if obj.ID() != prefix+"1" || obj.Owner() != "alice" || !store.CreatedAtOf(obj).Equal(at) {
			t.Errorf("%s: id %q, owner %q, created at %s", obj.Kind(), obj.ID(), obj.Owner(), store.CreatedAtOf(obj))
		}
		if store.LabelsOf(obj)["a"] != "b" {
			t.Errorf("LabelsOf a %s = %v", obj.Kind(), store.LabelsOf(obj))
		}
	}
	store.SetIdentity(other{}, "x", "y", at)
	if store.LabelsOf(other{}) != nil || !store.CreatedAtOf(other{}).IsZero() {
		t.Error("an object of no known kind has labels or a creation time")
	}
}

// TestCheckHash: 64 lower-case hex characters and nothing else.
func TestCheckHash(t *testing.T) {
	good := strings.Repeat("0f", 32)
	if err := store.CheckHash(good); err != nil {
		t.Errorf("a hash: %v", err)
	}
	for _, bad := range []string{"", good[1:], good + "0", strings.ToUpper(good), "g" + good[1:]} {
		if store.CheckHash(bad) == nil {
			t.Errorf("%q passed for a hash", bad)
		}
	}
}

// TestDefaultHolder names the host and the process.
func TestDefaultHolder(t *testing.T) {
	if host, pid, ok := strings.Cut(store.DefaultHolder(), ":"); !ok || host == "" || pid == "" {
		t.Errorf("DefaultHolder() = %q", store.DefaultHolder())
	}
}

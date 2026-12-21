// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"net/http"
	"reflect"
	"testing"

	"latere.ai/x/lux/internal/store"
	v1 "latere.ai/x/lux/manifest/v1"
)

// interleaved runs before once, between a request's reads and its
// transaction, which is where another replica's write lands.
type interleaved struct {
	store.Store
	before func()
}

func (s *interleaved) Transact(ctx context.Context, fn func(store.Store) error) error {
	if f := s.before; f != nil {
		s.before = nil
		f()
	}
	return s.Store.Transact(ctx, fn)
}

// TestReferencesHoldAtTheWrite: a Key is not written on a Budget, nor a
// Model on a Provider, that was deleted after the request resolved it, and
// neither is deleted once a Key or a Model written after the first check
// names it. Each is the refusal the check gives without the interleaving.
func TestReferencesHoldAtTheWrite(t *testing.T) {
	st := &interleaved{}
	h := newHarness(t, func(o *Options) { st.Store = o.Store; o.Store = st })
	h.seed()
	const second = `{"spec": {"amount": "1", "currency": "USD", "window": "month"}}`
	const several = `{"spec": {"models": ["gpt-5"], "budgets": ["team", "extra"]}}`
	const spare = `{"spec": {"dialect": "openai", "baseURL": "https://spare.example.com/v1", "discovery": {"mode": "none"}, "health": {"mode": "none"}}}`
	const fallback = `{"spec": {"targets": [{"provider": "openai", "model": "gpt-5"}, {"provider": "spare", "model": "gpt-5"}]}}`
	do := func(want int, method, path, body string) {
		t.Helper()
		if rec := h.request(method, path, body); rec.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, rec.Code, rec.Body.String())
		}
	}
	gone := func(kind, name string) {
		t.Helper()
		if _, _, err := h.st.Objects().ByName(bg(), kind, name); err == nil {
			t.Errorf("%s %q was written", kind, name)
		}
	}

	do(http.StatusCreated, http.MethodPut, "/v1/budgets/extra", second)
	st.before = func() { do(http.StatusNoContent, http.MethodDelete, "/v1/budgets/team", "") }
	rec := h.request(http.MethodPut, "/v1/keys/run-1", keyJSON)
	if d := wantCode(t, rec, CodeNotFound); !reflect.DeepEqual(paths(d), []string{"spec.budget"}) {
		t.Errorf("a Key on a deleted Budget: %v", d)
	}
	gone(v1.KindKey, "run-1")

	do(http.StatusCreated, http.MethodPut, "/v1/budgets/team", budgetJSON)
	st.before = func() { do(http.StatusNoContent, http.MethodDelete, "/v1/budgets/extra", "") }
	rec = h.request(http.MethodPut, "/v1/keys/run-1", several)
	if d := wantCode(t, rec, CodeNotFound); !reflect.DeepEqual(paths(d), []string{"spec.budgets[1]"}) {
		t.Errorf("a Key on a deleted second Budget: %v", d)
	}
	gone(v1.KindKey, "run-1")

	st.before = func() { do(http.StatusCreated, http.MethodPut, "/v1/keys/run-1", keyJSON) }
	wantCode(t, h.request(http.MethodDelete, "/v1/budgets/team", ""), CodeBudgetInUse)
	h.objectOf(v1.KindBudget, "team")

	do(http.StatusCreated, http.MethodPut, "/v1/providers/spare", spare)
	st.before = func() { do(http.StatusNoContent, http.MethodDelete, "/v1/providers/spare", "") }
	rec = h.request(http.MethodPut, "/v1/models/both", fallback)
	if d := wantCode(t, rec, CodeNotFound); !reflect.DeepEqual(paths(d), []string{"spec.targets[1].provider"}) {
		t.Errorf("a Model on a deleted Provider: %v", d)
	}
	gone(v1.KindModel, "both")

	do(http.StatusCreated, http.MethodPut, "/v1/providers/spare", spare)
	st.before = func() { do(http.StatusCreated, http.MethodPut, "/v1/models/both", fallback) }
	wantCode(t, h.request(http.MethodDelete, "/v1/providers/spare", ""), CodeProviderInUse)
	h.objectOf(v1.KindProvider, "spare")
}

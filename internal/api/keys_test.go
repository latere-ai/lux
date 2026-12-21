// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package api

import (
	"context"
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"latere.ai/x/pkg/authz/stub"

	"latere.ai/x/lux/authorizer"
	"latere.ai/x/lux/internal/serve"
	"latere.ai/x/lux/internal/store"
	v1 "latere.ai/x/lux/manifest/v1"
)

var mintedShape = regexp.MustCompile(`^lux_[A-Za-z0-9_-]{40}$`)

// keyValue reads status.value off a create or rotate response.
func keyValue(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	v, _ := status(t, rec)["value"].(string)
	if !mintedShape.MatchString(v) {
		t.Fatalf("status.value %q is not a minted value", v)
	}
	return v
}

// TestRotate: the rotate answers a new status.value, keeps the id, the
// name, the spec, the owner, and status.usage, rewrites the prefix,
// replaces the hash so the old value opens nothing and the new one the
// Key, advances the version, and journals key.rotated with both
// prefixes.
func TestRotate(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	created := h.request(http.MethodPut, "/v1/keys/run-42", keyJSON)
	if created.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", created.Code, created.Body.String())
	}
	before := body(t, created)
	old := keyValue(t, created)
	id := before["status"].(map[string]any)["id"].(string)
	rotated := h.request(http.MethodPost, "/v1/keys/"+id+"/rotate", "")
	if rotated.Code != http.StatusOK || rotated.Header().Get("ETag") != `"2"` {
		t.Fatalf("rotate: %d %s", rotated.Code, rotated.Body.String())
	}
	after := body(t, rotated)
	fresh := keyValue(t, rotated)
	if fresh == old {
		t.Error("the value did not change")
	}
	sa, sb := before["status"].(map[string]any), after["status"].(map[string]any)
	if sb["id"] != id || sb["owner"] != sa["owner"] || !reflect.DeepEqual(after["spec"], before["spec"]) || after["metadata"].(map[string]any)["name"] != "run-42" {
		t.Errorf("rotate changed the id, owner, spec, or name:\n%v\n%v", before, after)
	}
	if sb["prefix"] == sa["prefix"] || sb["prefix"] != fresh[:12] || sb["usage"] == nil || sb["state"] != "Active" {
		t.Errorf("status after rotate %v", sb)
	}
	if _, err := h.st.Keys().ByHash(bg(), serve.HashKeyValue(old)); err == nil {
		t.Error("the old hash still opens the Key")
	}
	if got, err := h.st.Keys().ByHash(bg(), serve.HashKeyValue(fresh)); err != nil || got != id {
		t.Errorf("the new hash: %q, %v", got, err)
	}
	rows, _ := h.st.Journal().Since(bg(), 0, 100)
	var found map[string]any
	for _, r := range rows {
		if r.Type == "key.rotated" {
			_ = json.Unmarshal(r.Payload, &found)
		}
	}
	if found == nil {
		t.Fatal("no key.rotated row")
	}
	data := found["data"].(map[string]any)
	if data["prefix"] != sb["prefix"] || data["previousPrefix"] != sa["prefix"] || found["reason"] != "request" || found["subject"] != h.subject() || found["request_id"] != rotated.Header().Get("Lux-Request-Id") {
		t.Errorf("key.rotated %v", found)
	}
	// A read after the rotate carries no value; a rotate by name works
	// too and a stale If-Match is conflict.
	if read := h.request(http.MethodGet, "/v1/keys/run-42", ""); strings.Contains(read.Body.String(), fresh) || status(t, read)["value"] != nil {
		t.Error("a read carries the value")
	}
	wantCode(t, h.request(http.MethodPost, "/v1/keys/run-42/rotate", "", "If-Match", `"1"`), CodeConflict)
	wantCode(t, h.request(http.MethodPost, "/v1/keys/run-42/rotate", "", "If-None-Match", "*"), CodeInvalidField)
	if rec := h.request(http.MethodPost, "/v1/keys/run-42/rotate", "", "If-Match", `"2"`); rec.Code != http.StatusOK {
		t.Errorf("rotate at the version: %d", rec.Code)
	}
	h.stub.Deny(stub.Rule{Action: "key.update", Subject: h.subject()}, "not_owner")
	h.advance(time.Minute * 11) // past the shared client's cached allow
	wantCode(t, h.request(http.MethodPost, "/v1/keys/run-42/rotate", ""), CodeForbidden)
}

// TestBudgetInUse: deleting a Budget a Key names is budget_in_use, 409;
// after the Key is deleted the Budget deletes; the Key's hash goes with
// it, and key.deleted carries the prefix.
func TestBudgetInUse(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	created := h.request(http.MethodPut, "/v1/keys/run-42", keyJSON)
	value := keyValue(t, created)
	if b := status(t, created)["budget"].(map[string]any); b["name"] != "team" || !strings.HasPrefix(b["id"].(string), "bud_") {
		t.Errorf("status.budget %v", b)
	}
	rec := h.request(http.MethodDelete, "/v1/budgets/team", "")
	if d := wantCode(t, rec, CodeBudgetInUse); !strings.Contains(d["detail"].(string), "1 live Key") {
		t.Errorf("detail %v", d["detail"])
	}
	if read := h.request(http.MethodGet, "/v1/budgets/team", ""); status(t, read)["keys"] != float64(1) {
		t.Errorf("status.keys %v", status(t, read)["keys"])
	}
	if rec := h.request(http.MethodDelete, "/v1/keys/run-42", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the Key: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := h.st.Keys().ByHash(bg(), serve.HashKeyValue(value)); err == nil {
		t.Error("the hash outlived the Key")
	}
	if rec := h.request(http.MethodDelete, "/v1/budgets/team", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the Budget: %d %s", rec.Code, rec.Body.String())
	}
	rows, _ := h.st.Journal().Since(bg(), 0, 100)
	types := map[string]map[string]any{}
	for _, r := range rows {
		var rec map[string]any
		_ = json.Unmarshal(r.Payload, &rec)
		types[r.Type] = rec
	}
	if d := types["key.deleted"]["data"].(map[string]any); d["prefix"] != value[:12] {
		t.Errorf("key.deleted %v", types["key.deleted"])
	}
	if _, ok := types["budget.deleted"]; !ok {
		t.Error("no budget.deleted row")
	}
}

// TestProviderInUse: deleting a Provider a declared Model targets is
// provider_in_use; once the Model is gone the delete takes the
// Provider's discovered Models and its credential row with it and tells
// the client source.
func TestProviderInUse(t *testing.T) {
	var revoked []string
	h := newHarness(t, func(o *Options) { o.Clients = revoker{&revoked} })
	h.seed()
	rec := h.request(http.MethodDelete, "/v1/providers/openai", "")
	if d := wantCode(t, rec, CodeProviderInUse); !strings.Contains(d["detail"].(string), "1 declared Model") {
		t.Errorf("detail %v", d["detail"])
	}
	pid := h.objectOf(v1.KindProvider, "openai").ID()
	discovered := &v1.Model{Metadata: v1.ObjectMeta{Name: "openai/o5"}, Spec: v1.ModelSpec{Targets: []v1.Target{{Provider: pid, Model: "o5"}}},
		Status: v1.ModelStatus{ID: h.newID(v1.PrefixModel), Owner: h.subject(), Source: v1.SourceDiscovered, Warnings: []string{}}}
	if _, err := h.st.Objects().Put(bg(), discovered, 0); err != nil {
		t.Fatal(err)
	}
	if rec := h.request(http.MethodDelete, "/v1/models/gpt-5", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the Model: %d", rec.Code)
	}
	if rec := h.request(http.MethodDelete, "/v1/providers/openai", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete the Provider: %d %s", rec.Code, rec.Body.String())
	}
	if _, _, err := h.st.Objects().Get(bg(), v1.KindModel, discovered.Status.ID); err == nil {
		t.Error("the discovered Model survived its Provider")
	}
	if _, err := h.st.Credentials().Get(bg(), pid); err == nil {
		t.Error("the credential row survived its Provider")
	}
	if !reflect.DeepEqual(revoked, []string{pid}) {
		t.Errorf("revoked %v", revoked)
	}
}

type revoker struct{ ids *[]string }

func (r revoker) Revoke(id string) { *r.ids = append(*r.ids, id) }

// TestSecretsNeverInResponses: a Key's value appears in the create and
// rotate responses and in no read, list, event, or the OpenAPI
// document; a Provider's credential appears in no response, event, or
// row of the journal.
func TestSecretsNeverInResponses(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	created := h.request(http.MethodPut, "/v1/keys/run-42", keyJSON)
	value := keyValue(t, created)
	rotated := h.request(http.MethodPost, "/v1/keys/run-42/rotate", "")
	fresh := keyValue(t, rotated)
	for _, path := range []string{"/v1/keys/run-42", "/v1/keys", "/v1/openapi.json", "/v1/providers/openai", "/v1/providers", "/v1/self", "/.well-known/lux"} {
		rec := h.request(http.MethodGet, path, "")
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s: %d", path, rec.Code)
		}
		for _, secret := range []string{value, fresh, canary} {
			if strings.Contains(rec.Body.String(), secret) {
				t.Errorf("GET %s carries a secret", path)
			}
		}
	}
	rows, _ := h.st.Journal().Since(bg(), 0, 100)
	for _, r := range rows {
		for _, secret := range []string{value, fresh, canary} {
			if strings.Contains(string(r.Payload), secret) {
				t.Errorf("event %s carries a secret", r.Type)
			}
		}
	}
	if strings.Contains(h.log.String(), value) || strings.Contains(h.log.String(), fresh) || strings.Contains(h.log.String(), canary) {
		t.Error("a log line carries a secret")
	}
	// The update response after a create carries no value either.
	updated := h.request(http.MethodPut, "/v1/keys/run-42", keyJSON)
	if updated.Code != http.StatusOK || status(t, updated)["value"] != nil {
		t.Errorf("update: %d value %v", updated.Code, status(t, updated)["value"])
	}
}

// TestSuppliedValueIsNotEchoed: a create with spec.value answers without
// spec.value and without status.value, with a sup_ prefix of the hash;
// the value opens the Key by its hash; a second create with the same
// value is invalid_field at spec.value naming no Key; an update carrying
// spec.value is immutable_field; a rotate mints a lux_ value and the
// supplied one stops working.
func TestSuppliedValueIsNotEchoed(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	supplied := "platform-token-" + canary
	bodyJSON := `{"spec": {"models": ["gpt-5"], "value": "` + supplied + `"}}`
	rec := h.request(http.MethodPut, "/v1/keys/run-42", bodyJSON)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	s := status(t, rec)
	want := "sup_" + serve.HashKeyValue(supplied)[:8]
	if s["prefix"] != want || s["value"] != nil || strings.Contains(rec.Body.String(), supplied) {
		t.Errorf("status %v, body %s", s, rec.Body.String())
	}
	id := s["id"].(string)
	if got, err := h.st.Keys().ByHash(bg(), serve.HashKeyValue(supplied)); err != nil || got != id {
		t.Errorf("the supplied value opens %q, %v", got, err)
	}
	rec = h.request(http.MethodPut, "/v1/keys/run-43", bodyJSON)
	d := wantCode(t, rec, CodeInvalidField)
	if !reflect.DeepEqual(paths(d), []string{"spec.value"}) || d["detail"] != "a Key with this value already exists" || strings.Contains(rec.Body.String(), id) {
		t.Errorf("a taken value: %v", d)
	}
	if _, _, err := h.st.Objects().ByName(bg(), v1.KindKey, "run-43"); err == nil {
		t.Error("the refused Key was stored")
	}
	rec = h.request(http.MethodPut, "/v1/keys/run-42", bodyJSON)
	if d := wantCode(t, rec, CodeImmutableField); !reflect.DeepEqual(paths(d), []string{"spec.value"}) {
		t.Errorf("an update with the value: %v", d)
	}
	rotated := h.request(http.MethodPost, "/v1/keys/run-42/rotate", "")
	fresh := keyValue(t, rotated)
	if _, err := h.st.Keys().ByHash(bg(), serve.HashKeyValue(supplied)); err == nil {
		t.Error("the supplied value still opens the Key after a rotate")
	}
	if got, _ := h.st.Keys().ByHash(bg(), serve.HashKeyValue(fresh)); got != id {
		t.Error("the minted value does not open the Key")
	}
}

// TestHashSuppliedValueIsNotEchoed: a create with spec.valueSHA256
// writes the row a door's lookup of the string behind the hash reads,
// so that string opens the Key; status.prefix is sup_ and the hash's
// first eight characters; the answer, the journal, and the log carry
// neither the hash nor a value; a second create with the same hash and
// one with spec.value of that string are each invalid_field naming no
// Key; an update carrying the hash is immutable_field; and a rotate
// mints a lux_ value after which the string opens nothing.
func TestHashSuppliedValueIsNotEchoed(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	// The value the importer's source never kept, and the hash it did.
	value := "imported-credential-" + canary
	hash := serve.HashKeyValue(value)
	bodyJSON := `{"spec": {"models": ["gpt-5"], "valueSHA256": "` + hash + `"}}`
	rec := h.request(http.MethodPut, "/v1/keys/run-42", bodyJSON)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	s := status(t, rec)
	if s["prefix"] != serve.SuppliedPrefix+hash[:8] || s["value"] != nil || strings.Contains(rec.Body.String(), hash) || strings.Contains(rec.Body.String(), value) {
		t.Errorf("status %v, body %s", s, rec.Body.String())
	}
	id := s["id"].(string)
	// A door hashes the credential it was handed and reads that row, so
	// the row the hash wrote is the row the string opens.
	if got, err := h.st.Keys().ByHash(bg(), serve.HashKeyValue(value)); err != nil || got != id {
		t.Errorf("the value behind the hash opens %q, %v", got, err)
	}
	rec = h.request(http.MethodPut, "/v1/keys/run-43", bodyJSON)
	d := wantCode(t, rec, CodeInvalidField)
	if !reflect.DeepEqual(paths(d), []string{"spec.valueSHA256"}) || d["detail"] != store.HashTakenDetail || strings.Contains(rec.Body.String(), id) {
		t.Errorf("a second create with the same hash: %v", d)
	}
	rec = h.request(http.MethodPut, "/v1/keys/run-44", `{"spec": {"models": ["gpt-5"], "value": "`+value+`"}}`)
	d = wantCode(t, rec, CodeInvalidField)
	if !reflect.DeepEqual(paths(d), []string{"spec.value"}) || d["detail"] != store.HashTakenDetail || strings.Contains(rec.Body.String(), id) {
		t.Errorf("a create with the value behind the registered hash: %v", d)
	}
	for _, name := range []string{"run-43", "run-44"} {
		if _, _, err := h.st.Objects().ByName(bg(), v1.KindKey, name); err == nil {
			t.Errorf("the refused Key %s was stored", name)
		}
	}
	if d := wantCode(t, h.request(http.MethodPut, "/v1/keys/run-42", bodyJSON), CodeImmutableField); !reflect.DeepEqual(paths(d), []string{"spec.valueSHA256"}) {
		t.Errorf("an update carrying the hash: %v", d)
	}
	rows, err := h.st.Journal().Since(bg(), 0, 100)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rows {
		if strings.Contains(string(r.Payload), hash) || strings.Contains(string(r.Payload), value) {
			t.Errorf("event %s carries the hash or its value", r.Type)
		}
	}
	if strings.Contains(h.log.String(), hash) || strings.Contains(h.log.String(), value) {
		t.Error("a log line carries the hash or its value")
	}
	// A rotate mints a lux_ value and replaces the hash, so the string
	// the importer's holders present stops opening the Key.
	fresh := keyValue(t, h.request(http.MethodPost, "/v1/keys/run-42/rotate", ""))
	if !strings.HasPrefix(fresh, serve.MintedPrefix) {
		t.Errorf("the rotated value is %q", fresh)
	}
	if _, err := h.st.Keys().ByHash(bg(), hash); err == nil {
		t.Error("the string still opens the Key after a rotate")
	}
	if got, _ := h.st.Keys().ByHash(bg(), serve.HashKeyValue(fresh)); got != id {
		t.Error("the minted value does not open the Key")
	}
}

// unreadCounters is a store whose counters cannot be read while failed is
// set, which is what a read after a commit meets when the store goes away.
type unreadCounters struct {
	store.Store
	failed bool
}

type failedCounters struct{ store.Counters }

func (s *unreadCounters) Counters() store.Counters {
	if s.failed {
		return failedCounters{s.Store.Counters()}
	}
	return s.Store.Counters()
}

func (failedCounters) Read(context.Context, []string) (map[string]int64, error) {
	return nil, errDown
}

// TestKeyValueSurvivesAFailedRead: a Key's value is shown once, so a create
// or a rotate that committed answers with it even when the counters its
// status is rendered from cannot be read, and the failure is logged.
func TestKeyValueSurvivesAFailedRead(t *testing.T) {
	st := &unreadCounters{}
	h := newHarness(t, func(o *Options) { st.Store = o.Store; o.Store = st })
	h.seed()
	st.failed = true
	for _, tc := range []struct {
		method, path, body string
		want               int
	}{
		{http.MethodPut, "/v1/keys/run-1", keyJSON, http.StatusCreated},
		{http.MethodPost, "/v1/keys/run-1/rotate", "", http.StatusOK},
	} {
		rec := h.request(tc.method, tc.path, tc.body)
		if rec.Code != tc.want {
			t.Fatalf("%s %s: %d %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		value, _ := status(t, rec)["value"].(string)
		id, err := h.st.Keys().ByHash(bg(), serve.HashKeyValue(value))
		if err != nil || id != status(t, rec)["id"] {
			t.Errorf("%s %s: the value answered opens %q, %v", tc.method, tc.path, id, err)
		}
	}
	if n := strings.Count(h.log.String(), errDown.Error()); n != 2 {
		t.Errorf("%d failed reads logged, want 2:\n%s", n, h.log.String())
	}
	wantCode(t, h.request(http.MethodGet, "/v1/keys/run-1", ""), CodeStoreUnavailable)
}

// TestMaxKeysCeiling: max_keys from the authorizer caps the subject's
// live Keys at key.create, inside the transaction, and the create over
// it is ceiling_exceeded; another subject's Keys do not count; the
// authorizer's Key ceilings reach Resolve as ceiling_exceeded at the
// field.
func TestMaxKeysCeiling(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	h.stub.Allow(stub.Rule{Action: "key.create", Limits: map[string]any{"max_keys": 1, "max_key_requests_per_minute": 100}})
	if rec := h.request(http.MethodPut, "/v1/keys/run-1", keyJSON); rec.Code != http.StatusCreated {
		t.Fatalf("first: %d %s", rec.Code, rec.Body.String())
	}
	rec := h.request(http.MethodPut, "/v1/keys/run-2", keyJSON)
	if d := wantCode(t, rec, CodeCeilingExceeded); !strings.Contains(d["detail"].(string), "max_keys is 1") {
		t.Errorf("detail %v", d["detail"])
	}
	if rec := h.request(http.MethodPut, "/v1/keys/run-2", keyJSON, as(h.bob)...); rec.Code != http.StatusCreated {
		t.Errorf("another subject: %d %s", rec.Code, rec.Body.String())
	}
	if rec := h.request(http.MethodPut, "/v1/keys/run-1", keyJSON); rec.Code != http.StatusOK {
		t.Errorf("an update under the cap: %d", rec.Code)
	}
	rec = h.request(http.MethodPut, "/v1/keys/run-3", `{"spec": {"models": ["gpt-5"], "limits": {"requestsPerMinute": 500}}}`, as(h.bob)...)
	if d := wantCode(t, rec, CodeCeilingExceeded); !reflect.DeepEqual(paths(d), []string{"spec.limits.requestsPerMinute"}) {
		t.Errorf("a Key ceiling: %v", d)
	}
}

// TestDenyReasonStaysInDetail: a deny on the request's own action is
// forbidden with the authorizer's reason in details.detail and never in
// message; a deny reached through the Lookup is not_found at the field,
// its detail naming no object; an unavailable authorizer is
// authorizer_unavailable on the request and at the field.
func TestDenyReasonStaysInDetail(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	h.stub.Deny(stub.Rule{Action: "budget.create"}, "plan_exhausted: the team plan allows no budget")
	rec := h.request(http.MethodPut, "/v1/budgets/other", budgetJSON)
	d := wantCode(t, rec, CodeForbidden)
	detail, _ := d["detail"].(string)
	if !strings.Contains(detail, "plan_exhausted") || strings.Contains(body(t, rec)["error"].(map[string]any)["message"].(string), "plan") {
		t.Errorf("deny: %s", rec.Body.String())
	}
	h.stub.Deny(stub.Rule{Action: "budget.draw"}, "not_owner")
	rec = h.request(http.MethodPut, "/v1/keys/run-42", keyJSON)
	d = wantCode(t, rec, CodeNotFound)
	if !reflect.DeepEqual(paths(d), []string{"spec.budget"}) || strings.Contains(d["detail"].(string), "bud_") {
		t.Errorf("a refused reference: %v", d)
	}
	h.stub.Deny(stub.Rule{Action: "model.use"}, "not_allowed")
	rec = h.request(http.MethodPut, "/v1/keys/run-42", `{"spec": {"models": ["gpt-5"]}}`)
	if d := wantCode(t, rec, CodeNotFound); !reflect.DeepEqual(paths(d), []string{"spec.models[0]"}) {
		t.Errorf("a refused selector: %v", d)
	}
	h.stub.Fail(http.StatusInternalServerError)
	rec = h.request(http.MethodPut, "/v1/budgets/third", budgetJSON)
	wantCode(t, rec, CodeAuthorizerUnavailable)
	rec = h.request(http.MethodGet, "/v1/budgets", "")
	wantCode(t, rec, CodeAuthorizerUnavailable)
	h.stub.Resume()
	h.stub.SetRules()
	h.stub.Hang()
	h.h.o.Authorizer = nil // not reached: the hang is the client's timeout
	h.stub.Resume()
}

// TestEventsAreJournalled: an apply raises <kind>.created with the row's
// data, an update <kind>.updated with the changed paths, each with
// reason request, the subject, and the request id, in the transaction
// that wrote the object.
func TestEventsAreJournalled(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	rec := h.request(http.MethodPut, "/v1/keys/run-42", `{"metadata": {"labels": {"run": "r_42"}}, "spec": {"models": ["gpt-5"], "budget": "team", "ttl": "24h"}}`)
	if rec.Code != http.StatusCreated {
		t.Fatalf("create: %d %s", rec.Code, rec.Body.String())
	}
	h.request(http.MethodPut, "/v1/keys/run-42", `{"metadata": {"labels": {"run": "r_43"}}, "spec": {"models": ["gpt-5", "openai/*"], "budget": "team", "ttl": "24h", "disabled": true}}`)
	h.request(http.MethodPut, "/v1/models/gpt-5", strings.Replace(modelJSON, `"input": "1"`, `"input": "3"`, 1))
	rows, _ := h.st.Journal().Since(bg(), 0, 100)
	byType := map[string]map[string]any{}
	for _, r := range rows {
		var rec map[string]any
		_ = json.Unmarshal(r.Payload, &rec)
		byType[r.Type] = rec
	}
	for _, typ := range []string{"provider.created", "model.created", "budget.created", "key.created", "key.updated", "model.updated"} {
		e, ok := byType[typ]
		if !ok {
			t.Errorf("no %s row", typ)
			continue
		}
		if e["reason"] != "request" || e["subject"] != h.subject() || !strings.HasPrefix(e["request_id"].(string), "req_") || e["object"].(map[string]any)["labels"] == nil {
			t.Errorf("%s envelope %v", typ, e)
		}
	}
	created := byType["key.created"]["data"].(map[string]any)
	if created["prefix"] == nil || !reflect.DeepEqual(created["models"], []any{"gpt-5"}) || created["budget"] != "team" || created["expiresAt"] == nil {
		t.Errorf("key.created data %v", created)
	}
	if p := byType["provider.created"]["data"].(map[string]any); p["dialect"] != "openai" || p["baseURL"] != "https://api.example.com/v1" {
		t.Errorf("provider.created data %v", p)
	}
	if m := byType["model.created"]["data"].(map[string]any); m["priced"] != true || len(m["targets"].([]any)) != 1 {
		t.Errorf("model.created data %v", m)
	}
	if b := byType["budget.created"]["data"].(map[string]any); b["amount"] != "50" || b["currency"] != "USD" || b["window"] != "month" || b["hard"] != true {
		t.Errorf("budget.created data %v", b)
	}
	if p := byType["key.updated"]["data"].(map[string]any)["paths"]; !reflect.DeepEqual(p, []any{"metadata.labels.run", "spec.disabled", "spec.models[1]"}) {
		t.Errorf("key.updated paths %v", p)
	}
	// Resolve derives the two cache prices from input, so raising input
	// changes three paths.
	if p := byType["model.updated"]["data"].(map[string]any)["paths"]; !reflect.DeepEqual(p, []any{"spec.pricing.cacheWrite", "spec.pricing.cachedInput", "spec.pricing.input"}) {
		t.Errorf("model.updated paths %v", p)
	}
}

// TestKeyListsBudgets is spec 037 through the API: a Key listing two
// Budgets carries each name and id in status.budgets in order, its
// key.created row carries the list, each Budget counts it in
// status.keys, and each is budget_in_use while it lives.
func TestKeyListsBudgets(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	if rec := h.request(http.MethodPut, "/v1/budgets/week", `{"spec": {"amount": "5", "window": "168h", "anchor": "2026-09-14T00:00:00Z"}}`); rec.Code != http.StatusCreated {
		t.Fatalf("PUT week: %d %s", rec.Code, rec.Body.String())
	}
	created := h.request(http.MethodPut, "/v1/keys/member", `{"spec": {"models": ["gpt-5"], "budgets": ["team", "week"]}}`)
	if created.Code != http.StatusCreated {
		t.Fatalf("PUT member: %d %s", created.Code, created.Body.String())
	}
	list, _ := status(t, created)["budgets"].([]any)
	if len(list) != 2 {
		t.Fatalf("status.budgets %v", status(t, created)["budgets"])
	}
	for i, name := range []string{"team", "week"} {
		ref := list[i].(map[string]any)
		if ref["name"] != name || !strings.HasPrefix(ref["id"].(string), "bud_") {
			t.Errorf("status.budgets[%d] = %v", i, ref)
		}
	}
	for _, name := range []string{"team", "week"} {
		if read := h.request(http.MethodGet, "/v1/budgets/"+name, ""); status(t, read)["keys"] != float64(1) {
			t.Errorf("%s status.keys %v", name, status(t, read)["keys"])
		}
		wantCode(t, h.request(http.MethodDelete, "/v1/budgets/"+name, ""), CodeBudgetInUse)
	}
	rows, _ := h.st.Journal().Since(bg(), 0, 100)
	for _, r := range rows {
		var rec map[string]any
		if err := json.Unmarshal(r.Payload, &rec); err != nil {
			t.Fatal(err)
		}
		if rec["type"] == "key.created" {
			if got := rec["data"].(map[string]any)["budgets"]; !reflect.DeepEqual(got, []any{"team", "week"}) {
				t.Errorf("key.created budgets %v", got)
			}
		}
	}
	both := h.request(http.MethodPut, "/v1/keys/both", `{"spec": {"models": ["gpt-5"], "budget": "team", "budgets": ["week"]}}`)
	wantCode(t, both, "exclusive_fields")
	// The anchor is immutable; restartedAt is not.
	wantCode(t, h.request(http.MethodPut, "/v1/budgets/week", `{"spec": {"amount": "5", "window": "168h", "anchor": "2026-09-15T00:00:00Z"}}`), "immutable_field")
	if rec := h.request(http.MethodPut, "/v1/budgets/week", `{"spec": {"amount": "5", "window": "168h", "anchor": "2026-09-14T00:00:00Z", "restartedAt": "2026-09-14T10:00:00Z"}}`); rec.Code != http.StatusOK {
		t.Fatalf("a restart: %d %s", rec.Code, rec.Body.String())
	}
}

// TestKeyListsSixBudgets is spec 046 through the API: a Key listing six
// Budgets is created with budget.draw asked once for each, status.budgets
// carries each name and id in the order written, and each Budget counts
// the Key; a seventh is invalid_field at spec.budgets, refused before
// any Budget is asked for, and no Key is written.
func TestKeyListsSixBudgets(t *testing.T) {
	h := newHarness(t, nil)
	h.seed()
	names := []string{"team", "weekly", "monthly", "daily", "session", "own", "spare"}
	for _, name := range names[1:] {
		if rec := h.request(http.MethodPut, "/v1/budgets/"+name, budgetJSON); rec.Code != http.StatusCreated {
			t.Fatalf("PUT %s: %d %s", name, rec.Code, rec.Body.String())
		}
	}
	listing := func(names []string) string {
		list, err := json.Marshal(names)
		if err != nil {
			t.Fatal(err)
		}
		return `{"spec": {"models": ["gpt-5"], "budgets": ` + string(list) + `}}`
	}
	draws := func() (n int) {
		for _, action := range h.actionsAsked() {
			if action == authorizer.ActionBudgetDraw {
				n++
			}
		}
		return n
	}
	six := names[:6]
	h.stub.ClearRequests()
	created := h.request(http.MethodPut, "/v1/keys/agent", listing(six))
	if created.Code != http.StatusCreated {
		t.Fatalf("PUT a Key listing six Budgets: %d %s", created.Code, created.Body.String())
	}
	if n := draws(); n != 6 {
		t.Errorf("budget.draw was asked %d times for six Budgets", n)
	}
	list, _ := status(t, created)["budgets"].([]any)
	if len(list) != 6 {
		t.Fatalf("status.budgets %v", status(t, created)["budgets"])
	}
	for i, name := range six {
		ref := list[i].(map[string]any)
		if ref["name"] != name || !strings.HasPrefix(ref["id"].(string), "bud_") {
			t.Errorf("status.budgets[%d] = %v", i, ref)
		}
		if read := h.request(http.MethodGet, "/v1/budgets/"+name, ""); status(t, read)["keys"] != float64(1) {
			t.Errorf("%s status.keys %v", name, status(t, read)["keys"])
		}
	}
	h.stub.ClearRequests()
	details := wantCode(t, h.request(http.MethodPut, "/v1/keys/crowded", listing(names)), "invalid_field")
	if got := paths(details); !reflect.DeepEqual(got, []string{"spec.budgets"}) {
		t.Errorf("a seventh Budget is refused at %v", got)
	}
	if n := draws(); n != 0 {
		t.Errorf("budget.draw was asked %d times for a list past the bound", n)
	}
	wantCode(t, h.request(http.MethodGet, "/v1/keys/crowded", ""), CodeNotFound)
	// An update is held to the same bound.
	wantCode(t, h.request(http.MethodPut, "/v1/keys/agent", listing(names)), "invalid_field")
}

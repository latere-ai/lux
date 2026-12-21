// SPDX-FileCopyrightText: 2026 Latere AI
// SPDX-License-Identifier: Apache-2.0

package serve

import (
	"encoding/json/v2"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"latere.ai/x/pkg/clientip"

	"latere.ai/x/lux/gateway"
)

// TestClientAddressRule is spec 011's address rule: the peer is the
// client unless it sits in a trusted range, in which case the last
// forwarded entry outside every range is; a forwarded header from an
// untrusted peer is ignored, and so is every header when nothing is
// trusted; an entry that is not an address leaves the peer standing.
func TestClientAddressRule(t *testing.T) {
	trusted := []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8"), netip.MustParsePrefix("fd00::/8")}
	for _, tc := range []struct {
		name, peer string
		xff        []string
		trusted    []netip.Prefix
		want       string
	}{
		{"no proxy trusted", "10.1.2.3:4444", []string{"203.0.113.9"}, nil, "10.1.2.3"},
		{"an untrusted peer forwarding", "198.51.100.7:1234", []string{"203.0.113.9"}, trusted, "198.51.100.7"},
		{"a trusted peer forwarding one", "10.1.2.3:4444", []string{"203.0.113.9"}, trusted, "203.0.113.9"},
		{"a trusted peer forwarding a chain", "10.1.2.3:4444", []string{"203.0.113.9, 10.0.0.5", "10.0.0.6"}, trusted, "203.0.113.9"},
		{"the last entry outside the ranges", "10.1.2.3:4444", []string{"203.0.113.9, 198.51.100.7, 10.0.0.5"}, trusted, "198.51.100.7"},
		{"every entry inside the ranges", "10.1.2.3:4444", []string{"10.0.0.5, 10.0.0.6"}, trusted, "10.1.2.3"},
		{"no header from a trusted peer", "10.1.2.3:4444", nil, trusted, "10.1.2.3"},
		{"an entry that is not an address", "10.1.2.3:4444", []string{"203.0.113.9, unknown"}, trusted, "10.1.2.3"},
		{"an IPv6 peer in a range", "[fd00::1]:4444", []string{"[2001:db8::9]:8080"}, trusted, "2001:db8::9"},
		{"a mapped IPv4 peer", "[::ffff:10.1.2.3]:4444", []string{"203.0.113.9"}, trusted, "203.0.113.9"},
		{"a mapped IPv4 client forwarded", "10.1.2.3:4444", []string{"::ffff:203.0.113.9"}, trusted, "203.0.113.9"},
		{"a mapped IPv4 peer untrusted", "[::ffff:198.51.100.7]:1234", []string{"203.0.113.9"}, trusted, "198.51.100.7"},
		{"a peer with no port", "10.1.2.3", []string{"203.0.113.9"}, trusted, "203.0.113.9"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(http.MethodGet, "/v1/keys", nil)
			r.RemoteAddr = tc.peer
			for _, h := range tc.xff {
				r.Header.Add("X-Forwarded-For", h)
			}
			if got := clientip.Address(r, tc.trusted); got != tc.want {
				t.Fatalf("Address() = %q, want %q", got, tc.want)
			}
		})
	}
}

// TestLimitUnauthenticatedCountsRefusedCredentials: the per-address
// bucket is charged when the handler answered 401, so a caller who authenticates is never limited by it
// while a flood of bad credentials from one address is refused
// rate_limited in the plane's shape with Retry-After and the RateLimit
// headers; another address has its own bucket; a bucket of zero is no
// middleware at all.
func TestLimitUnauthenticatedCountsRefusedCredentials(t *testing.T) {
	now := time.Date(2026, 9, 14, 10, 0, 0, 0, time.UTC)
	var status int
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(status)
		_, _ = w.Write([]byte("body"))
	})
	h := LimitUnauthenticated(inner, AddressLimiterOptions{PerMinute: 3, Trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, Now: func() time.Time { return now }, NewID: func() string { return "req_test" }})
	send := func(peer, xff, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, path, nil)
		r.RemoteAddr = peer
		if xff != "" {
			r.Header.Set("X-Forwarded-For", xff)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		return rec
	}
	status = http.StatusOK
	for range 10 {
		if rec := send("203.0.113.9:1", "", "/v1/keys"); rec.Code != 200 {
			t.Fatalf("an authenticated request was refused: %d %s", rec.Code, rec.Body.String())
		}
	}
	status = http.StatusUnauthorized
	for i := range 3 {
		if rec := send("203.0.113.9:1", "", "/v1/keys"); rec.Code != 401 {
			t.Fatalf("bad credential %d: %d", i+1, rec.Code)
		}
	}
	rec := send("203.0.113.9:1", "", "/v1/keys")
	if rec.Code != 429 {
		t.Fatalf("the fourth bad credential: %d %s", rec.Code, rec.Body.String())
	}
	hdr := rec.Header()
	if hdr.Get("Retry-After") == "" || hdr.Get("RateLimit-Limit") != "3" || hdr.Get("RateLimit-Remaining") != "0" || hdr.Get("RateLimit-Reset") == "" || hdr.Get(gateway.HeaderRequestID) != "req_test" {
		t.Errorf("headers %v", hdr)
	}
	var env struct {
		Error struct {
			Code    string         `json:"code"`
			Message string         `json:"message"`
			Details map[string]any `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &env); err != nil {
		t.Fatal(err)
	}
	if env.Error.Code != "rate_limited" || env.Error.Message != gateway.CodeRateLimited.Message() || env.Error.Details["request_id"] != "req_test" || !strings.Contains(env.Error.Details["detail"].(string), "203.0.113.9") {
		t.Errorf("envelope %+v", env)
	}
	// Another address, and the same address behind a trusted proxy, are
	// other buckets; the door answers in its own shape.
	if rec := send("203.0.113.10:1", "", "/v1/keys"); rec.Code != 401 {
		t.Errorf("another address shares the bucket: %d", rec.Code)
	}
	if rec := send("10.0.0.1:1", "198.51.100.7", "/openai/v1/chat/completions"); rec.Code != 401 {
		t.Errorf("a forwarded address shares the bucket: %d", rec.Code)
	}
	for range 3 {
		send("10.0.0.1:1", "198.51.100.7", "/openai/v1/chat/completions")
	}
	if rec := send("10.0.0.1:1", "198.51.100.7", "/openai/v1/chat/completions"); rec.Code != 429 || !strings.Contains(rec.Body.String(), `"type":"rate_limited"`) {
		t.Errorf("the door's refusal: %d %s", rec.Code, rec.Body.String())
	}
	// The window refills with the clock.
	now = now.Add(time.Minute)
	if rec := send("203.0.113.9:1", "", "/v1/keys"); rec.Code != 401 {
		t.Errorf("after a minute: %d", rec.Code)
	}
	// A bucket of zero is the handler itself: every request is admitted
	// however many were refused before it.
	none := LimitUnauthenticated(inner, AddressLimiterOptions{})
	for range 5 {
		r := httptest.NewRequest(http.MethodGet, "/v1/keys", nil)
		r.RemoteAddr = "203.0.113.12:1"
		rec := httptest.NewRecorder()
		none.ServeHTTP(rec, r)
		if rec.Code != 401 {
			t.Fatalf("a bucket of zero refused: %d", rec.Code)
		}
	}
	// A handler that writes without WriteHeader commits 200, which is not
	// a refused credential.
	plain := LimitUnauthenticated(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("ok")) }), AddressLimiterOptions{PerMinute: 1})
	for range 3 {
		r := httptest.NewRequest(http.MethodGet, "/v1/self", nil)
		r.RemoteAddr = "203.0.113.11:1"
		rec := httptest.NewRecorder()
		plain.ServeHTTP(rec, r)
		if rec.Code != 200 {
			t.Fatalf("a served request was charged: %d", rec.Code)
		}
	}
}

// TestRequestsUnderWayDrawNothing: the requests of one address that are
// being served take nothing from its bucket, so more of them than the
// bucket holds run at once and a bad credential beside them is answered
// 401, not 429.
func TestRequestsUnderWayDrawNothing(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const perMinute = 3
		release := make(chan struct{})
		h := LimitUnauthenticated(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Header.Get("Authorization") == "" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			<-release
		}), AddressLimiterOptions{PerMinute: perMinute})
		send := func(credential string) int {
			r := httptest.NewRequest(http.MethodPost, "/openai/v1/chat/completions", nil)
			r.RemoteAddr = "203.0.113.7:4000"
			if credential != "" {
				r.Header.Set("Authorization", credential)
			}
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			return rec.Code
		}
		codes := make(chan int, 10*perMinute)
		for range cap(codes) {
			go func() { codes <- send("Bearer good") }()
		}
		synctest.Wait()
		for i := range perMinute {
			if code := send(""); code != http.StatusUnauthorized {
				t.Errorf("bad credential %d beside requests under way: %d", i+1, code)
			}
		}
		if code := send(""); code != http.StatusTooManyRequests {
			t.Errorf("a bad credential past the bucket: %d", code)
		}
		close(release)
		for range cap(codes) {
			if code := <-codes; code != http.StatusOK {
				t.Fatalf("a request that authenticates: %d", code)
			}
		}
	})
}

// TestCredentialsRefusedAtOnceAllCount: every credential an address had
// refused counts, those answered together past what its bucket held too,
// so the address waits until the rate has covered them all.
func TestCredentialsRefusedAtOnceAllCount(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		const perMinute = 60
		release := make(chan struct{})
		h := LimitUnauthenticated(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			<-release
			w.WriteHeader(http.StatusUnauthorized)
		}), AddressLimiterOptions{PerMinute: perMinute})
		send := func() *httptest.ResponseRecorder {
			r := httptest.NewRequest(http.MethodPost, "/openai/v1/chat/completions", nil)
			r.RemoteAddr = "203.0.113.7:4000"
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, r)
			return rec
		}
		for range 3 * perMinute {
			go send()
		}
		synctest.Wait()
		close(release)
		synctest.Wait()
		time.Sleep(2 * time.Minute)
		if rec := send(); rec.Code != http.StatusTooManyRequests || rec.Header().Get("Retry-After") != "1" {
			t.Errorf("two minutes after three minutes' worth: %d, Retry-After %q", rec.Code, rec.Header().Get("Retry-After"))
		}
		time.Sleep(time.Second)
		if rec := send(); rec.Code != http.StatusUnauthorized {
			t.Errorf("once the rate covered them: %d", rec.Code)
		}
	})
}

func TestStatusWriterUnwraps(t *testing.T) {
	rec := httptest.NewRecorder()
	w := &statusWriter{ResponseWriter: rec}
	if w.Unwrap() != rec {
		t.Fatal("Unwrap does not reach the connection")
	}
	rc := http.NewResponseController(w)
	if err := rc.Flush(); err != nil {
		t.Fatalf("Flush through the wrapper: %v", err)
	}
	if SecondsUp(0) != 1 || SecondsUp(1500*time.Millisecond) != 2 || SecondsUp(time.Minute) != 60 {
		t.Error("SecondsUp rounds wrongly")
	}
}

// TestLimitUnauthenticatedKeysOneClientOnce: a client the proxy forwards
// as an IPv4-mapped IPv6 address and the same client forwarded as
// dotted IPv4 draw from one bucket, so the second spelling cannot
// double the client's allowance.
func TestLimitUnauthenticatedKeysOneClientOnce(t *testing.T) {
	now := time.Date(2026, 9, 13, 10, 0, 0, 0, time.UTC)
	inner := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) })
	h := LimitUnauthenticated(inner, AddressLimiterOptions{PerMinute: 2, Trusted: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}, Now: func() time.Time { return now }, NewID: func() string { return "req_test" }})
	var codes []int
	for _, forwarded := range []string{"203.0.113.9", "::ffff:203.0.113.9", "203.0.113.9", "::ffff:203.0.113.9"} {
		r := httptest.NewRequest(http.MethodGet, "/v1/keys", nil)
		r.RemoteAddr = "10.1.2.3:4444"
		r.Header.Set("X-Forwarded-For", forwarded)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, r)
		codes = append(codes, rec.Code)
	}
	if want := []int{401, 401, 429, 429}; !slices.Equal(codes, want) {
		t.Fatalf("statuses = %v, want %v: the mapped spelling drew from a bucket of its own", codes, want)
	}
}

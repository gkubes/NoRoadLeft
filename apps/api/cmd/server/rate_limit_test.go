package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

func TestUserRateLimitRefillsAndExpiresIdleBuckets(t *testing.T) {
	limits := userRateLimits{buckets: make(map[userID]userRequestBucket)}
	now := time.Unix(100, 0)
	clock := func() time.Time { return now }
	for range userRequestBurst {
		if !limits.allow("user", clock) {
			t.Fatal("request rejected before the initial burst was exhausted")
		}
	}
	if limits.allow("user", clock) {
		t.Fatal("request allowed after the burst was exhausted")
	}
	refill := time.Second / userRequestsPerSecond
	now = now.Add(refill - time.Millisecond)
	if limits.allow("user", clock) {
		t.Fatal("request allowed before a token refilled")
	}
	now = now.Add(time.Millisecond)
	if !limits.allow("user", clock) || limits.allow("user", clock) {
		t.Fatal("expected exactly one request after a single token refilled")
	}
	now = now.Add(userBucketIdleTime)
	limits.allow("other", clock)
	if _, exists := limits.buckets["user"]; exists {
		t.Fatal("idle account bucket was retained")
	}
}

func TestAPIRateLimitSharesAccountAcrossRoutesAndCredentials(t *testing.T) {
	store := newUserExploration(nil)
	cookie := &http.Cookie{Name: browserSessionCookie, Value: strings.Repeat("a", 52)}
	store.sessions = testBrowserSessions{sha256.Sum256([]byte(cookie.Value)): {User: "first"}}
	server, api := newAPI(store, func(_ context.Context, token string) signedInIdentity {
		switch token {
		case "first", "refreshed":
			return signedInIdentity{User: "first"}
		case "other":
			return signedInIdentity{User: "other"}
		default:
			return signedInIdentity{}
		}
	})
	call := func(method, path, bearer string, useCookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(method, path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if useCookie {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		return res
	}
	const cities = "/api/v1/cities"
	for i := range userRequestBurst * 2 {
		res := call(http.MethodGet, cities, "first", false)
		if res.Code == http.StatusTooManyRequests {
			break
		}
		if res.Code != http.StatusOK || i == userRequestBurst*2-1 {
			t.Fatalf("unexpected burst response %d on request %d: %s", res.Code, i+1, res.Body)
		}
	}

	for _, res := range []*httptest.ResponseRecorder{
		call(http.MethodGet, cities, "", true),
		call(http.MethodPost, browserSessionPath, "refreshed", false),
	} {
		if res.Code != http.StatusTooManyRequests || res.Header().Get("Retry-After") != "1" ||
			res.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("expected rate-limit response, got %d %v: %s", res.Code, res.Header(), res.Body)
		}
	}
	if res := call(http.MethodGet, cities, "other", false); res.Code != http.StatusOK {
		t.Fatalf("another account was affected: %d %s", res.Code, res.Body)
	}
	if res := call(http.MethodGet, cities, "invalid", false); res.Code != http.StatusUnauthorized {
		t.Fatalf("invalid credentials returned %d", res.Code)
	}
	for _, op := range []*huma.Operation{
		api.OpenAPI().Paths[cities].Get,
		api.OpenAPI().Paths[browserSessionPath].Post,
	} {
		if response := op.Responses["429"]; response == nil || response.Headers["Retry-After"] == nil {
			t.Errorf("%s lacks the documented 429 response with Retry-After", op.OperationID)
		}
	}
}

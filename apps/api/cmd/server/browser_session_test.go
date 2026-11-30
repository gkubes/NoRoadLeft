package main

import (
	"context"
	"crypto/sha256"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

type testBrowserSessions map[[32]byte]signedInIdentity

func (s testBrowserSessions) create(_ context.Context, identity signedInIdentity, old, hash [32]byte, _ time.Time) error {
	delete(s, old)
	s[hash] = identity
	return nil
}

func (s testBrowserSessions) find(_ context.Context, hash [32]byte) (signedInIdentity, error) {
	return s[hash], nil
}

func (s testBrowserSessions) revoke(_ context.Context, hash [32]byte) error {
	delete(s, hash)
	return nil
}

func TestBrowserSessionAndBearerAuthentication(t *testing.T) {
	store := newUserExploration(nil)
	store.sessions = testBrowserSessions{}
	server, api := newAPI(store, func(_ context.Context, token string) signedInIdentity {
		if token == "valid" {
			return signedInIdentity{User: "user", DisplayName: "Google Name"}
		}
		return signedInIdentity{}
	})
	call := func(method, path, bearer, csrf string, cookie *http.Cookie, want int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, "https://noroadleft.com"+path, nil)
		if bearer != "" {
			req.Header.Set("Authorization", "Bearer "+bearer)
		}
		if csrf != "" {
			req.Header.Set(browserRequestHeader, csrf)
		}
		if cookie != nil {
			req.AddCookie(cookie)
		}
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		if res.Code != want {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.Code, want, res.Body)
		}
		return res
	}
	call("POST", browserSessionPath, "", "", nil, 401)
	call("POST", browserSessionPath, "invalid", "", nil, 401)
	signedIn := call("POST", browserSessionPath, "valid", "", nil, 204).Result()
	cookies := signedIn.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected one session cookie, got %v", cookies)
	}
	cookie := cookies[0]
	if cookie.Name != browserSessionCookie || cookie.Path != "/" || cookie.Domain != "" ||
		!cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode ||
		cookie.MaxAge != int(browserSessionLifetime.Seconds()) || signedIn.Header.Get("Cache-Control") != "no-store" {
		t.Fatalf("unexpected session cookie attributes: %s", cookie)
	}
	if user, _ := store.sessions.find(t.Context(), sha256.Sum256([]byte(cookie.Value))); user != (signedInIdentity{User: "user", DisplayName: "Google Name"}) {
		t.Fatal("session cookie does not identify the enrolled user")
	}
	call("GET", "/api/v1/cities", "", "", cookie, 200)
	call("GET", "/api/v1/cities", "valid", "", nil, 200)
	call("GET", "/api/v1/cities", "invalid", "", cookie, 401)
	call("POST", browserSessionPath, "", "", cookie, 401)
	call("POST", garminOAuthPath, "", "", cookie, 403)
	call("POST", garminOAuthPath, "", browserRequestValue, cookie, 503)
	call("POST", garminOAuthPath, "valid", "", nil, 503)
	crossOrigin := httptest.NewRequest(http.MethodPost, "https://noroadleft.com"+garminOAuthPath, nil)
	crossOrigin.Header.Set(browserRequestHeader, browserRequestValue)
	crossOrigin.Header.Set("Sec-Fetch-Site", "same-site")
	crossOrigin.AddCookie(cookie)
	rejected := httptest.NewRecorder()
	server.ServeHTTP(rejected, crossOrigin)
	if rejected.Code != http.StatusForbidden {
		t.Fatalf("cross-origin cookie-authenticated write returned %d", rejected.Code)
	}
	call("DELETE", browserSessionPath, "", "", cookie, 403)
	call("DELETE", browserSessionPath, "", "wrong", cookie, 403)
	signedOut := call("DELETE", browserSessionPath, "", browserRequestValue, cookie, 204).Result()
	cleared := signedOut.Cookies()
	if len(cleared) != 1 || cleared[0].MaxAge >= 0 || !cleared[0].Secure || !cleared[0].HttpOnly ||
		cleared[0].SameSite != http.SameSiteLaxMode {
		t.Fatalf("session cookie was not cleared: %v", cleared)
	}
	call("GET", "/api/v1/cities", "", "", cookie, 401)
	call("DELETE", browserSessionPath, "", browserRequestValue, nil, 204)
	call("GET", "/api/v1/cities", "valid", "", nil, 200)

	path := api.OpenAPI().Paths[browserSessionPath]
	params := path.Delete.Parameters
	if len(params) != 1 || params[0].Name != browserRequestHeader || !params[0].Required ||
		len(params[0].Schema.Enum) != 1 || params[0].Schema.Enum[0] != browserRequestValue {
		t.Fatalf("unexpected logout header schema: %+v", params)
	}
}

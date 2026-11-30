package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestGarminOAuthProtocol(t *testing.T) {
	ctx := t.Context()
	g := &garminLinker{
		id: "app-id", secret: "app-secret", redirect: "https://noroadleft.com" + garminCallbackPath,
		authorizeURL: "https://connect.garmin.com/oauth2Confirm",
		tokenURL:     "https://diauth.garmin.com/di-oauth2-service/oauth/token",
		apiURL:       "https://apis.garmin.com/wellness-api/rest/user",
	}
	allowActivities := true
	g.client = &http.Client{Transport: garminTestTransport(func(req *http.Request) (*http.Response, error) {
		var response string
		switch req.URL.String() {
		case g.tokenURL:
			if err := req.ParseForm(); err != nil {
				t.Fatal(err)
			}
			id, secret, ok := req.BasicAuth()
			if !ok || id != g.id || secret != g.secret || req.Method != http.MethodPost ||
				req.Form.Has("client_id") || req.Form.Has("client_secret") ||
				req.Form.Get("grant_type") != "authorization_code" || req.Form.Get("state") != "state" ||
				req.Form.Get("code") != "approved-code" || req.Form.Get("code_verifier") != "verifier" ||
				req.Form.Get("redirect_uri") != g.redirect {
				t.Fatal("invalid token exchange")
			}
			response = `{"access_token":"access","refresh_token":"refresh","expires_in":86400}`
		case g.apiURL + "/id":
			response = `{"userId":"garmin-user"}`
		case g.apiURL + "/permissions":
			if allowActivities {
				response = `{"permissions":["ACTIVITY_EXPORT"]}`
			} else {
				response = `{"permissions":["COURSE_IMPORT"]}`
			}
		default:
			t.Fatal("unexpected provider request")
		}
		if req.Method == http.MethodGet && req.Header.Get("Authorization") != "Bearer access" {
			t.Fatal("provider request is missing access token")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})}
	target, err := url.Parse(g.authorizationURL("state", "verifier"))
	if err != nil {
		t.Fatal(err)
	}
	query := target.Query()
	challenge := sha256.Sum256([]byte("verifier"))
	if query.Get("code_challenge") != base64.RawURLEncoding.EncodeToString(challenge[:]) ||
		query.Get("code_challenge_method") != "S256" || query.Get("state") != "state" ||
		query.Get("redirect_uri") != g.redirect || strings.Contains(target.String(), g.secret) {
		t.Fatal("invalid PKCE redirect")
	}
	tokens, err := g.exchange(ctx, url.Values{"grant_type": {"authorization_code"}, "code": {"approved-code"},
		"code_verifier": {"verifier"}, "redirect_uri": {g.redirect}, "state": {"state"}})
	if err != nil {
		t.Fatal(err)
	}
	if id, err := g.identify(ctx, tokens.Access); id != "garmin-user" || err != nil {
		t.Fatalf("identify = %q, %v", id, err)
	}
	allowActivities = false
	if _, err := g.identify(ctx, tokens.Access); !errors.Is(err, errGarminPermission) {
		t.Fatalf("missing permission = %v", err)
	}
}

func TestGarminCallbackContract(t *testing.T) {
	const state = "ABCDEFGHIJKLMNOPQRSTUVWXYZ"
	server, api := newAPI(newUserExploration(nil), func(_ context.Context, token string) signedInIdentity {
		if token == "test" {
			return signedInIdentity{User: "test-user"}
		}
		return signedInIdentity{}
	})
	tests := []struct {
		name, query, cookie string
		status              int
	}{
		{"valid response with integration disabled", "state=" + state + "&code=x", state, 503},
		{"valid denial", "state=" + state + "&error=access_denied", state, 503},
		{"missing state", "code=x", state, 422},
		{"missing cookie", "state=" + state + "&code=x", "", 422},
		{"mismatched cookie", "state=" + state + "&code=x", strings.Repeat("A", 26), 400},
		{"short state", "state=" + state[:25] + "&code=x", state, 422},
		{"invalid alphabet", "state=" + strings.Repeat("1", 26) + "&code=x", state, 422},
		{"long state", "state=" + state + "A&code=x", state, 422},
		{"short cookie", "state=" + state + "&code=x", state[:25], 422},
		{"invalid cookie alphabet", "state=" + state + "&code=x", strings.Repeat("1", 26), 422},
		{"maximum code length", "state=" + state + "&code=" + strings.Repeat("x", 2048), state, 503},
		{"maximum error length", "state=" + state + "&error=" + strings.Repeat("x", 128), state, 503},
		{"oversized error", "state=" + state + "&error=" + strings.Repeat("x", 129), state, 422},
		{"oversized code", "state=" + state + "&code=" + strings.Repeat("x", 2049), state, 422},
		{"ambiguous result", "state=" + state + "&code=x&error=access_denied", state, 400},
		{"missing result", "state=" + state, state, 400},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, garminCallbackPath+"?"+tt.query, nil)
			if tt.cookie != "" {
				req.AddCookie(&http.Cookie{Name: garminStateCookie, Value: tt.cookie})
			}
			res := httptest.NewRecorder()
			server.ServeHTTP(res, req)
			if res.Code != tt.status {
				t.Fatalf("status = %d, want %d: %s", res.Code, tt.status, res.Body)
			}
		})
	}
	for _, method := range []string{http.MethodGet, http.MethodPost, http.MethodDelete} {
		res := httptest.NewRecorder()
		server.ServeHTTP(res, httptest.NewRequest(method, garminOAuthPath, nil))
		if res.Code != http.StatusUnauthorized {
			t.Fatalf("%s without token = %d", method, res.Code)
		}
	}
	operation := api.OpenAPI().Paths[garminCallbackPath].Get
	for _, param := range operation.Parameters {
		switch param.Name {
		case "state", garminStateCookie:
			if !param.Required || param.Schema.Pattern == "" || param.Schema.MinLength == nil || *param.Schema.MinLength != 26 ||
				param.Schema.MaxLength == nil || *param.Schema.MaxLength != 26 {
				t.Errorf("missing state constraints for %s", param.Name)
			}
		case "code", "error":
			limit := map[string]int{"code": 2048, "error": 128}[param.Name]
			if param.Required || param.Schema.MinLength == nil || *param.Schema.MinLength != 1 ||
				param.Schema.MaxLength == nil || *param.Schema.MaxLength != limit {
				t.Errorf("missing response constraints for %s", param.Name)
			}
		}
	}
	if len(operation.Parameters) != 4 {
		t.Fatalf("callback parameters = %d, want 4", len(operation.Parameters))
	}
}

func TestGarminLinkPersistence(t *testing.T) {
	dsn := os.Getenv("TEST_DELETION_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DELETION_DATABASE_URL to a PostgreSQL test database")
	}
	ctx := t.Context()
	deletions, err := openUserDeletions(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer deletions.db.Close()
	t.Setenv("GARMIN_CLIENT_ID", "test-app")
	t.Setenv("GARMIN_ACTIVITY_WEBHOOK_KEY", strings.Repeat("a", 32))
	t.Setenv("GARMIN_CLIENT_SECRET", "test-app-secret")
	t.Setenv("GARMIN_REDIRECT_URI", "https://noroadleft.com"+garminCallbackPath)
	g, err := openGarmin(ctx, deletions.db)
	if err != nil {
		t.Fatal(err)
	}
	suffix := rand.Text()
	alice, bob := userID("garmin-test-alice-"+suffix), userID("garmin-test-bob-"+suffix)
	garminID := "garmin-test-provider-" + suffix
	defer func() {
		_, _ = g.db.ExecContext(ctx, "DELETE FROM garmin_links WHERE user_id IN ($1, $2)", alice, bob)
		_, _ = g.db.ExecContext(ctx, "DELETE FROM garmin_oauth_attempts WHERE user_id IN ($1, $2)", alice, bob)
	}()
	consume := func(user userID) string {
		t.Helper()
		state, _, err := g.begin(ctx, user)
		if err != nil {
			t.Fatal(err)
		}
		linkedUser, verifier, err := g.consume(ctx, state)
		if linkedUser != user || len(verifier) < 43 || err != nil {
			t.Fatalf("invalid state consumption: %v", err)
		}
		if _, _, err := g.consume(ctx, state); err == nil {
			t.Fatal("authorization state was reusable")
		}
		return state
	}
	revoked := false
	var backfills [][2]int64
	var downloads int
	var backfillStatus = http.StatusAccepted
	fit := garminFIT(t, []position{{-122.33, 47.61}, {-122.33, 47.6101}})
	g.client.Transport = garminTestTransport(func(req *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, ""
		switch req.URL.String() {
		case g.tokenURL:
			if err := req.ParseForm(); err != nil {
				t.Fatal(err)
			}
			id, secret, ok := req.BasicAuth()
			if !ok || id != g.id || secret != g.secret ||
				req.Form.Get("grant_type") != "authorization_code" || req.Form.Get("code") != "approved-code" ||
				len(req.Form.Get("code_verifier")) < 43 || len(req.Form.Get("state")) != 26 {
				t.Fatal("invalid token exchange")
			}
			body = `{"access_token":"private-token","refresh_token":"refresh","expires_in":86400}`
		case g.apiURL + "/id":
			identity, _ := json.Marshal(map[string]string{"userId": garminID})
			body = string(identity)
		case g.apiURL + "/permissions":
			body = `["ACTIVITY_EXPORT"]`
		case g.apiURL + "/registration":
			if req.Method != http.MethodDelete || req.Header.Get("Authorization") != "Bearer private-token" {
				t.Fatal("invalid registration deletion")
			}
			revoked, status = true, http.StatusNoContent
		default:
			switch req.URL.Path {
			case "/wellness-api/rest/backfill/activities":
				query := req.URL.Query()
				if req.Header.Get("Authorization") != "Bearer private-token" ||
					query.Get("summaryStartTimeInSeconds") == "" || query.Get("summaryEndTimeInSeconds") == "" {
					t.Fatal("invalid backfill request")
				}
				from, fromErr := strconv.ParseInt(query.Get("summaryStartTimeInSeconds"), 10, 64)
				to, toErr := strconv.ParseInt(query.Get("summaryEndTimeInSeconds"), 10, 64)
				if fromErr != nil || toErr != nil || from >= to || to-from > int64(garminBackfillWindow/time.Second) {
					t.Fatalf("invalid Garmin backfill window: %v", query)
				}
				backfills = append(backfills, [2]int64{from, to})
				status = backfillStatus
			case "/wellness-api/rest/activityFile":
				downloads++
				if downloads == 1 {
					status = http.StatusBadGateway
					break
				}
				return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(fit))}, nil
			default:
				t.Fatal("unexpected provider request")
			}
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	store := newUserExploration(newTestExplorationStorage())
	store.garmin = g
	server, _ := newAPI(store, func(_ context.Context, token string) signedInIdentity {
		if token == "alice" {
			return signedInIdentity{User: alice}
		}
		return signedInIdentity{}
	})
	start := httptest.NewRequest(http.MethodPost, garminOAuthPath, nil)
	start.Header.Set("Authorization", "Bearer alice")
	started := httptest.NewRecorder()
	server.ServeHTTP(started, start)
	if started.Code != http.StatusOK {
		t.Fatalf("start status = %d: %s", started.Code, started.Body)
	}
	var authorization struct{ URL string }
	if err := json.Unmarshal(started.Body.Bytes(), &authorization); err != nil {
		t.Fatal(err)
	}
	target, err := url.Parse(authorization.URL)
	if err != nil {
		t.Fatal(err)
	}
	cookies := started.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].Secure || !cookies[0].HttpOnly ||
		cookies[0].Value != target.Query().Get("state") || cookies[0].SameSite != http.SameSiteLaxMode {
		t.Fatal("missing callback cookie")
	}
	callback := httptest.NewRequest(http.MethodGet,
		garminCallbackPath+"?code=approved-code&state="+cookies[0].Value, nil)
	callback.AddCookie(cookies[0])
	finished := httptest.NewRecorder()
	server.ServeHTTP(finished, callback)
	if finished.Code != http.StatusSeeOther || finished.Header().Get("Location") != "/?garmin=linked" {
		t.Fatalf("callback = %d %q: %s", finished.Code, finished.Header().Get("Location"), finished.Body)
	}
	if err := g.runGarminBackfill(ctx, slog.Default()); err != nil || len(backfills) != 1 {
		t.Fatalf("expected immediate backfill, got %d requests: %v", len(backfills), err)
	}
	var dailyDue time.Time
	var through int64
	if err := g.db.QueryRowContext(ctx, "SELECT sync_due, sync_through FROM garmin_links WHERE user_id = $1", alice).Scan(&dailyDue, &through); err != nil || through == 0 || time.Until(dailyDue) < 59*time.Minute || time.Until(dailyDue) > 25*time.Hour {
		t.Fatalf("daily sync not staggered after backfill: %v (%v)", dailyDue, err)
	}
	// Simulate an already-linked account upgraded from the 30-day importer.
	if _, err := g.db.ExecContext(ctx, "UPDATE garmin_links SET history_before = NULL, history_floor = NULL, history_due = NULL WHERE user_id = $1", alice); err != nil {
		t.Fatal(err)
	}
	backfillStatus = http.StatusTooManyRequests
	if err := g.runGarminHistory(ctx, slog.Default()); err != nil || len(backfills) != 2 || backfills[1][1] != backfills[0][0] {
		t.Fatalf("expected the next older window: %v, %v", backfills, err)
	}
	if err := g.runGarminHistory(ctx, slog.Default()); err != nil || len(backfills) != 2 {
		t.Fatalf("historical request ignored retry delay: %v, %v", backfills, err)
	}
	if _, err := g.db.ExecContext(ctx, "UPDATE garmin_links SET history_due = now() WHERE user_id = $1", alice); err != nil {
		t.Fatal(err)
	}
	backfillStatus = http.StatusConflict
	if err := g.runGarminHistory(ctx, slog.Default()); err != nil || len(backfills) != 3 || backfills[2] != backfills[1] {
		t.Fatalf("retry changed the requested window: %v, %v", backfills, err)
	}
	backfillStatus = http.StatusAccepted
	floor := garminHistoryFloor(through)
	for backfills[len(backfills)-1][0] > floor && len(backfills) < 70 {
		previous := backfills[len(backfills)-1]
		if _, err := g.db.ExecContext(ctx, "UPDATE garmin_links SET history_due = now() WHERE user_id = $1", alice); err != nil {
			t.Fatal(err)
		}
		if err := g.runGarminHistory(ctx, slog.Default()); err != nil {
			t.Fatal(err)
		}
		current := backfills[len(backfills)-1]
		if current[1] != previous[0] || current[0] < floor {
			t.Fatalf("historical backfill skipped a window or passed its limit: %v, %v", previous, current)
		}
	}
	if backfills[len(backfills)-1][0] != floor {
		t.Fatalf("historical requests did not reach the five-year limit")
	}
	var historicalDue sql.NullTime
	var unchangedThrough int64
	if err := g.db.QueryRowContext(ctx, "SELECT history_due, sync_through FROM garmin_links WHERE user_id = $1", alice).Scan(&historicalDue, &unchangedThrough); err != nil || historicalDue.Valid || unchangedThrough != through {
		t.Fatalf("historical backfill affected daily sync or did not finish: %v", err)
	}
	queueFile := func(providerUser string, id int) {
		t.Helper()
		ping := httptest.NewRequest(http.MethodPost, garminActivityPath+"?key="+g.webhookKey, strings.NewReader(garminTestPing(providerUser, id)))
		ping.Header.Set("Content-Type", "application/json")
		result := httptest.NewRecorder()
		server.ServeHTTP(result, ping)
		if result.Code != http.StatusOK {
			t.Fatalf("webhook status = %d: %s", result.Code, result.Body)
		}
	}
	queueFile("unlinked-account", 2)
	queueFile(garminID, 1)
	queueFile(garminID, 1)
	if err := store.runGarminActivity(ctx, slog.Default()); err != nil || downloads != 1 {
		t.Fatalf("expected one failed download: %d, %v", downloads, err)
	}
	var count int
	if err := g.db.QueryRowContext(ctx, "SELECT count(*) FROM garmin_activity_jobs WHERE user_id = $1 AND due > now()", alice).Scan(&count); err != nil || count != 1 {
		t.Fatalf("expected one retry, got %d: %v", count, err)
	}
	if _, err := g.db.ExecContext(ctx, "UPDATE garmin_activity_jobs SET due = now() WHERE user_id = $1", alice); err != nil {
		t.Fatal(err)
	}
	if err := store.runGarminActivity(ctx, slog.Default()); err != nil || downloads != 2 {
		t.Fatalf("expected a successful retry: %d, %v", downloads, err)
	}
	queueFile(garminID, 1)
	if err := store.runGarminActivity(ctx, slog.Default()); err != nil || downloads != 2 {
		t.Fatalf("duplicate file was downloaded: %d, %v", downloads, err)
	}
	exploration, err := newUserExploration(store.storage).forUser(alice)
	if err != nil || len(exploration.Imports) != 1 {
		t.Fatalf("expected one persisted import: %v", err)
	}
	queueFile(garminID, 3)
	finished = httptest.NewRecorder()
	server.ServeHTTP(finished, callback)
	if finished.Code != http.StatusBadRequest {
		t.Fatalf("callback replay = %d", finished.Code)
	}
	bobState := consume(bob)
	if err := g.save(ctx, bob, garminID, bobState, garminTokens{}); !errors.Is(err, errGarminConflict) {
		t.Fatalf("duplicate Garmin account = %v", err)
	}
	if err := g.disconnect(ctx, bob); err != nil {
		t.Fatal(err)
	}
	if err := g.save(ctx, bob, "another-garmin-user", bobState, garminTokens{}); !errors.Is(err, errGarminConflict) {
		t.Fatalf("callback after disconnection = %v", err)
	}
	var encrypted []byte
	if err := g.db.QueryRowContext(ctx, "SELECT tokens FROM garmin_links WHERE user_id = $1", alice).Scan(&encrypted); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encrypted), "private-token") {
		t.Fatal("stored access token is plaintext")
	}
	if err := g.disconnect(ctx, alice); err != nil || !revoked {
		t.Fatalf("Garmin registration was not revoked: %v", err)
	}
	var linked bool
	if err := g.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM garmin_links WHERE user_id = $1)", alice).Scan(&linked); err != nil || linked {
		t.Fatalf("local Garmin registration still exists: %v", err)
	}
	if err := g.db.QueryRowContext(ctx, "SELECT count(*) FROM garmin_activity_jobs WHERE user_id = $1", alice).Scan(&count); err != nil || count != 0 {
		t.Fatalf("disconnect left %d pending job(s): %v", count, err)
	}
}

func TestParseGarminPermissions(t *testing.T) {
	for _, tc := range []struct {
		body string
		want string
		bad  bool
	}{
		{`["ACTIVITY_EXPORT"]`, "ACTIVITY_EXPORT", false},
		{`[["ACTIVITY_EXPORT"]]`, "ACTIVITY_EXPORT", false},
		{`{"permissions":["COURSE_IMPORT"]}`, "COURSE_IMPORT", false},
		{`{"userPermissions":[["ACTIVITY_EXPORT"]]}`, "ACTIVITY_EXPORT", false},
		{`{"unrelated":["ACTIVITY_EXPORT"]}`, "", true},
		{`{"permissions":null}`, "", true},
		{`{"permissions":[],"userPermissions":["ACTIVITY_EXPORT"]}`, "", true},
	} {
		t.Run(tc.body, func(t *testing.T) {
			permissions, err := parseGarminPermissions(json.RawMessage(tc.body))
			if tc.bad {
				if err == nil {
					t.Fatal("accepted invalid response")
				}
			} else if err != nil || len(permissions) != 1 || permissions[0] != tc.want {
				t.Fatalf("permissions = %v, error = %v", permissions, err)
			}
		})
	}
}

func TestGarminStateCookieRequiresHTTPS(t *testing.T) {
	state := strings.Repeat("A", 26)
	for _, ttl := range []int{int(garminLifetime.Seconds()), -1} {
		cookie, err := http.ParseSetCookie(garminCookie(state, ttl))
		if err != nil {
			t.Fatal(err)
		}
		if cookie.Name != "__Host-nrl_garmin" || cookie.Path != "/" || cookie.Domain != "" ||
			!cookie.Secure || !cookie.HttpOnly || cookie.SameSite != http.SameSiteLaxMode || cookie.MaxAge != ttl {
			t.Fatalf("unexpected state cookie attributes: %s", cookie)
		}
	}
	t.Setenv("GARMIN_CLIENT_ID", "test-app")
	t.Setenv("GARMIN_CLIENT_SECRET", "test-secret")
	t.Setenv("GARMIN_REDIRECT_URI", "http://noroadleft.com"+garminCallbackPath)
	if _, err := openGarmin(t.Context(), nil); err == nil {
		t.Fatal("accepted a non-HTTPS Garmin callback")
	}
}

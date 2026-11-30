package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

const (
	browserSessionCookie   = "__Host-nrl_session"
	browserSessionPath     = "/api/v1/session"
	browserRequestHeader   = "X-NoRoadLeft-Request"
	browserRequestValue    = "browser"
	browserSessionLifetime = 8 * time.Hour
)

type browserSessions interface {
	create(context.Context, signedInIdentity, [32]byte, [32]byte, time.Time) error
	find(context.Context, [32]byte) (signedInIdentity, error)
	revoke(context.Context, [32]byte) error
}

type postgresBrowserSessions struct{ db *sql.DB }

func (s postgresBrowserSessions) create(ctx context.Context, identity signedInIdentity, old, hash [32]byte, expires time.Time) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM browser_sessions WHERE expires_at <= now() OR token_hash = $1", old[:]); err != nil {
		return err
	}
	res, err := tx.ExecContext(ctx, `
		INSERT INTO browser_sessions (token_hash, user_id, expires_at, display_name)
		SELECT $1, $2, $3, $4 WHERE NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $2)
	`, hash[:], identity.User, expires, identity.DisplayName)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errBrowserAccountDeleted
	}
	return tx.Commit()
}

var errBrowserAccountDeleted = errors.New("account is unenrolled")

func (s postgresBrowserSessions) find(ctx context.Context, hash [32]byte) (signedInIdentity, error) {
	var identity signedInIdentity
	err := s.db.QueryRowContext(ctx, "SELECT user_id, display_name FROM browser_sessions WHERE token_hash = $1 AND expires_at > now()", hash[:]).Scan(&identity.User, &identity.DisplayName)
	if errors.Is(err, sql.ErrNoRows) {
		return signedInIdentity{}, nil
	}
	return identity, err
}

func (s postgresBrowserSessions) revoke(ctx context.Context, hash [32]byte) error {
	_, err := s.db.ExecContext(ctx, "DELETE FROM browser_sessions WHERE token_hash = $1", hash[:])
	return err
}

func sessionCookie(value string, ttl int) string {
	return (&http.Cookie{Name: browserSessionCookie, Value: value, Path: "/", Secure: true,
		HttpOnly: true, SameSite: http.SameSiteLaxMode, MaxAge: ttl}).String()
}

func sessionHash(req *http.Request) ([32]byte, bool) {
	cookie, err := req.Cookie(browserSessionCookie)
	if err != nil || len(cookie.Value) != 52 || len(req.CookiesNamed(browserSessionCookie)) != 1 {
		return [32]byte{}, false
	}
	return sha256.Sum256([]byte(cookie.Value)), true
}

// Cookie-authenticated writes require a non-safelisted header. A cross-origin
// script cannot send it because the API does not allow CORS preflights.
func isBrowserWrite(req *http.Request) bool {
	headers := req.Header.Values(browserRequestHeader)
	site := req.Header.Get("Sec-Fetch-Site")
	return len(headers) == 1 && headers[0] == browserRequestValue && (site == "" || site == "same-origin")
}

type browserSessionResponse struct {
	Cookie string `header:"Set-Cookie"`
	Cache  string `header:"Cache-Control"`
}

type endBrowserSessionInput struct {
	BrowserRequest string `header:"X-NoRoadLeft-Request" required:"true" enum:"browser" doc:"Required same-origin browser write header"`
}

func registerBrowserSession(api huma.API, store *userExploration, verify bearerVerifier, limitUser func(huma.Context, func(huma.Context))) {
	huma.Register(api, huma.Operation{
		OperationID: "create-browser-session", Method: http.MethodPost, Path: browserSessionPath,
		Summary: "Exchange a Google ID token for a browser session", Tags: []string{"account"},
		Security:      []map[string][]string{{"bearerAuth": {}}},
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{401, 403, 429, 503}, Middlewares: huma.Middlewares{requireBearer(api, verify), limitUser},
	}, func(ctx context.Context, _ *struct{}) (*browserSessionResponse, error) {
		if store.sessions == nil {
			return nil, huma.Error503ServiceUnavailable("Browser sessions are unavailable")
		}
		identity := identityFromContext(ctx)
		old, _ := ctx.Value(browserSessionHashKey{}).([32]byte)
		token := rand.Text() + rand.Text()
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		err := store.sessions.create(ctx, identity, old, sha256.Sum256([]byte(token)), time.Now().Add(browserSessionLifetime))
		if errors.Is(err, errBrowserAccountDeleted) {
			return nil, huma.Error403Forbidden("This account is unenrolled")
		}
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Cannot create browser session")
		}
		return &browserSessionResponse{Cookie: sessionCookie(token, int(browserSessionLifetime.Seconds())), Cache: "no-store"}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "delete-browser-session", Method: http.MethodDelete, Path: browserSessionPath,
		Summary: "Sign out of the browser session", Tags: []string{"account"},
		Description:   "Revokes the session identified by the browser cookie and clears the cookie. Repeated requests are safe.",
		DefaultStatus: http.StatusNoContent,
		Errors:        []int{403, 503}, Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
			req, _ := humago.Unwrap(ctx)
			if !isBrowserWrite(req) {
				huma.WriteErr(api, ctx, http.StatusForbidden, "Browser write header is required")
				return
			}
			withBrowserSessionHash(req)
			next(ctx)
		}},
	}, func(ctx context.Context, _ *endBrowserSessionInput) (*browserSessionResponse, error) {
		if hash, ok := ctx.Value(browserSessionHashKey{}).([32]byte); ok && store.sessions != nil {
			ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			defer cancel()
			if err := store.sessions.revoke(ctx, hash); err != nil {
				return nil, huma.Error503ServiceUnavailable("Cannot revoke browser session")
			}
		}
		return &browserSessionResponse{Cookie: sessionCookie("", -1), Cache: "no-store"}, nil
	})
}

type browserSessionHashKey struct{}

func withBrowserSessionHash(req *http.Request) {
	if hash, ok := sessionHash(req); ok {
		*req = *req.WithContext(context.WithValue(req.Context(), browserSessionHashKey{}, hash))
	}
}

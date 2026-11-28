package main

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/lib/pq"
)

const (
	garminCallbackPath = "/api/v1/garmin/callback"
	garminStateCookie  = "__Host-nrl_garmin"
	garminOAuthPath    = "/api/v1/garmin"
	garminLifetime     = 10 * time.Minute
)

type garminLinker struct {
	db                                                   *sql.DB
	client                                               *http.Client
	id, secret, redirect, authorizeURL, tokenURL, apiURL string
	cipher                                               cipher.AEAD
	webhookKey, backfillURL                              string
}

func openGarmin(ctx context.Context, db *sql.DB) (*garminLinker, error) {
	id := strings.TrimSpace(os.Getenv("GARMIN_CLIENT_ID"))
	secret := strings.TrimSpace(os.Getenv("GARMIN_CLIENT_SECRET"))
	redirect := strings.TrimSpace(os.Getenv("GARMIN_REDIRECT_URI"))
	if id == "" && secret == "" && redirect == "" {
		return nil, nil
	}
	u, err := url.Parse(redirect)
	if id == "" || secret == "" || err != nil || u.Scheme != "https" || u.Hostname() == "" ||
		u.User != nil || u.Path != garminCallbackPath || u.RawPath != "" || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" {
		return nil, errors.New("set GARMIN_CLIENT_ID, GARMIN_CLIENT_SECRET and GARMIN_REDIRECT_URI with the HTTPS Garmin callback URL")
	}
	key := sha256.Sum256([]byte("NoRoadLeft Garmin token encryption\x00" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	wrapper, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, err
	}
	keyText := strings.TrimSpace(os.Getenv("GARMIN_ACTIVITY_WEBHOOK_KEY"))
	if keyText != "" && !validWebhookKey(keyText) {
		return nil, errors.New("invalid GARMIN_ACTIVITY_WEBHOOK_KEY")
	}
	g := &garminLinker{
		webhookKey: keyText, backfillURL: "https://apis.garmin.com/wellness-api/rest/backfill/activities",
		db: db, id: id, secret: secret, redirect: redirect, cipher: wrapper,
		authorizeURL: "https://connect.garmin.com/oauth2Confirm",
		tokenURL:     "https://diauth.garmin.com/di-oauth2-service/oauth/token",
		apiURL:       "https://apis.garmin.com/wellness-api/rest/user",
		client: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
	}
	_, err = db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS garmin_oauth_attempts (
			state_hash bytea PRIMARY KEY,
			user_id text NOT NULL UNIQUE,
			verifier text NOT NULL,
			expires_at timestamptz NOT NULL,
			consumed boolean NOT NULL DEFAULT false
		);
		CREATE TABLE IF NOT EXISTS garmin_links (
			user_id text PRIMARY KEY,
			garmin_user_id text NOT NULL UNIQUE,
			tokens bytea NOT NULL
		);
	`)
	if err != nil {
		return nil, errors.New("cannot create Garmin link tables")
	}
	if _, err := db.ExecContext(ctx, garminSyncSchema); err != nil {
		return nil, errors.New("cannot initialize Garmin activity jobs")
	}
	return g, nil
}

type garminTokens struct {
	Access    string    `json:"access_token"`
	Refresh   string    `json:"refresh_token"`
	ExpiresIn int64     `json:"expires_in"`
	Expires   time.Time `json:"expires_at"`
}

type garminProviderError int

func (status garminProviderError) Error() string {
	return fmt.Sprintf("Garmin returned HTTP %d", status)
}

func (g *garminLinker) providerRequest(ctx context.Context, method, endpoint, token string, form url.Values, out any) error {
	var body *strings.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	} else {
		body = strings.NewReader("")
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, body)
	if err != nil {
		return errors.New("cannot create Garmin request")
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if endpoint == g.tokenURL && form.Get("grant_type") == "authorization_code" {
		req.SetBasicAuth(g.id, g.secret)
	} else if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	req.Header.Set("Accept", "application/json")
	resp, err := g.client.Do(req)
	if err != nil {
		return errors.New("cannot reach Garmin")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		if endpoint == g.tokenURL && resp.StatusCode == http.StatusBadRequest {
			data, err := readGarminBody(resp.Body, 64<<10)
			var result struct {
				Error string `json:"error"`
			}
			if err == nil && json.Unmarshal(data, &result) == nil && result.Error == "invalid_grant" {
				return errGarminInvalidGrant
			}
		}
		return garminProviderError(resp.StatusCode)
	}
	if out == nil {
		return nil
	}
	data, err := readGarminBody(resp.Body, 64<<10)
	if err != nil || json.Unmarshal(data, out) != nil {
		return errors.New("invalid Garmin response")
	}
	return nil
}

func (g *garminLinker) exchange(ctx context.Context, form url.Values) (garminTokens, error) {
	if form.Get("grant_type") == "refresh_token" {
		form.Set("client_id", g.id)
		form.Set("client_secret", g.secret)
	}
	var tokens garminTokens
	err := g.providerRequest(ctx, http.MethodPost, g.tokenURL, "", form, &tokens)
	if err != nil {
		return garminTokens{}, err
	}
	if tokens.Access == "" || tokens.Refresh == "" || tokens.ExpiresIn <= 0 || tokens.ExpiresIn > 365*86400 {
		return garminTokens{}, errors.New("invalid Garmin token response")
	}
	tokens.Expires = time.Now().Add(time.Duration(tokens.ExpiresIn) * time.Second)
	return tokens, nil
}

func (g *garminLinker) identify(ctx context.Context, access string) (string, error) {
	var identity struct {
		ID string `json:"userId"`
	}
	if err := g.providerRequest(ctx, http.MethodGet, g.apiURL+"/id", access, nil, &identity); err != nil {
		return "", fmt.Errorf("user ID: %w", err)
	}
	if strings.TrimSpace(identity.ID) == "" || len(identity.ID) > 256 {
		return "", errors.New("invalid Garmin user ID")
	}
	var rawPermissions json.RawMessage
	if err := g.providerRequest(ctx, http.MethodGet, g.apiURL+"/permissions", access, nil, &rawPermissions); err != nil {
		return "", fmt.Errorf("permissions: %w", err)
	}
	permissions, err := parseGarminPermissions(rawPermissions)
	if err != nil {
		return "", err
	}
	if !slices.Contains(permissions, "ACTIVITY_EXPORT") {
		return "", errGarminPermission
	}
	return identity.ID, nil
}

func parseGarminPermissions(data json.RawMessage) ([]string, error) {
	// Accept the array formats from the PKCE spec and object-wrapped lists.
	var envelope struct {
		Permissions     json.RawMessage `json:"permissions"`
		UserPermissions json.RawMessage `json:"userPermissions"`
	}
	if json.Unmarshal(data, &envelope) == nil {
		switch {
		case len(envelope.Permissions) > 0 && len(envelope.UserPermissions) == 0:
			data = envelope.Permissions
		case len(envelope.UserPermissions) > 0 && len(envelope.Permissions) == 0:
			data = envelope.UserPermissions
		default:
			return nil, errors.New("unrecognized Garmin permission object")
		}
	}
	var permissions []string
	if json.Unmarshal(data, &permissions) == nil && permissions != nil {
		return permissions, nil
	}
	var groups [][]string
	if json.Unmarshal(data, &groups) != nil || groups == nil {
		return nil, errors.New("invalid Garmin permission list")
	}
	permissions = nil
	for _, group := range groups {
		permissions = append(permissions, group...)
	}
	return permissions, nil
}

var errGarminInvalidGrant = errors.New("Garmin authorization has expired or been revoked")

var errGarminPermission = errors.New("Garmin activity sharing permission is required")

func (g *garminLinker) authorizationURL(state, verifier string) string {
	challenge := sha256.Sum256([]byte(verifier))
	query := url.Values{
		"client_id": {g.id}, "response_type": {"code"}, "redirect_uri": {g.redirect},
		"state": {state}, "code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])},
		"code_challenge_method": {"S256"},
	}
	return g.authorizeURL + "?" + query.Encode()
}

func (g *garminLinker) begin(ctx context.Context, user userID) (state, target string, err error) {
	state, verifier := rand.Text(), rand.Text()+rand.Text()
	hash := sha256.Sum256([]byte(state))
	tx, err := g.lockUser(ctx, user)
	if err != nil {
		return "", "", err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM garmin_oauth_attempts WHERE expires_at <= now()"); err != nil {
		return "", "", err
	}
	result, err := tx.ExecContext(ctx, `
		INSERT INTO garmin_oauth_attempts (state_hash, user_id, verifier, expires_at)
		SELECT $1, $2, $3, now() + interval '10 minutes'
		WHERE NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $2)
		ON CONFLICT (user_id) DO UPDATE SET state_hash = EXCLUDED.state_hash,
		verifier = EXCLUDED.verifier, expires_at = EXCLUDED.expires_at, consumed = false
	`, hash[:], user, verifier)
	if err != nil {
		return "", "", err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return "", "", errGarminConflict
	}
	return state, g.authorizationURL(state, verifier), tx.Commit()
}

func (g *garminLinker) consume(ctx context.Context, state string) (userID, string, error) {
	hash := sha256.Sum256([]byte(state))
	var user userID
	var verifier string
	err := g.db.QueryRowContext(ctx, `
		UPDATE garmin_oauth_attempts SET consumed = true
		WHERE state_hash = $1 AND expires_at > now() AND NOT consumed
		RETURNING user_id, verifier
	`, hash[:]).Scan(&user, &verifier)
	return user, verifier, err
}

func (g *garminLinker) lockUser(ctx context.Context, user userID) (*sql.Tx, error) {
	tx, err := g.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	if _, err := tx.ExecContext(ctx, "SELECT pg_advisory_xact_lock(hashtextextended($1, 0))", "garmin:"+string(user)); err != nil {
		tx.Rollback()
		return nil, err
	}
	return tx, nil
}

func (g *garminLinker) save(ctx context.Context, user userID, garminID, state string, tokens garminTokens) error {
	tx, err := g.lockUser(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	hash := sha256.Sum256([]byte(state))
	var active bool
	err = tx.QueryRowContext(ctx, `
		SELECT EXISTS (SELECT 1 FROM garmin_oauth_attempts WHERE state_hash = $1 AND
		user_id = $2 AND consumed AND expires_at > now())
	`, hash[:], user).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return errGarminConflict
	}
	payload, err := json.Marshal(tokens)
	if err != nil {
		return err
	}
	sealed := g.cipher.Seal(nil, nil, payload, []byte(user))
	result, err := tx.ExecContext(ctx, `
		INSERT INTO garmin_links (user_id, garmin_user_id, tokens, sync_due)
		SELECT $1, $2, $3, now() WHERE NOT EXISTS (SELECT 1 FROM pending_user_deletes WHERE user_id = $1)
		ON CONFLICT (user_id) DO UPDATE SET tokens = EXCLUDED.tokens, sync_due = now()
		WHERE garmin_links.garmin_user_id = EXCLUDED.garmin_user_id
	`, user, garminID, sealed)
	var pgErr *pq.Error
	if errors.As(err, &pgErr) && pgErr.Code == "23505" {
		return errGarminConflict
	}
	if err != nil {
		return err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		return errGarminConflict
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM garmin_oauth_attempts WHERE state_hash = $1", hash[:]); err != nil {
		return err
	}
	return tx.Commit()
}

var errGarminConflict = errors.New("Garmin account link conflicts with an existing link or account status")

func (g *garminLinker) disconnect(ctx context.Context, user userID) error {
	tx, err := g.lockUser(ctx, user)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM garmin_oauth_attempts WHERE user_id = $1", user); err != nil {
		return err
	}
	var sealed []byte
	err = tx.QueryRowContext(ctx, "SELECT tokens FROM garmin_links WHERE user_id = $1", user).Scan(&sealed)
	if errors.Is(err, sql.ErrNoRows) {
		return tx.Commit()
	}
	if err != nil {
		return err
	}
	payload, err := g.cipher.Open(nil, nil, sealed, []byte(user))
	if err != nil {
		return err
	}
	var tokens garminTokens
	if err := json.Unmarshal(payload, &tokens); err != nil {
		return err
	}
	if time.Until(tokens.Expires) > 0 {
		err = g.providerRequest(ctx, http.MethodDelete, g.apiURL+"/registration", tokens.Access, nil, nil)
	} else {
		err = garminProviderError(http.StatusUnauthorized)
	}
	if err == garminProviderError(http.StatusUnauthorized) {
		tokens, err = g.exchange(ctx, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {tokens.Refresh}})
		if err == nil {
			// Garmin rotates refresh tokens. Save the new one if revocation must be retried.
			payload, err = json.Marshal(tokens)
			if err != nil {
				return err
			}
			sealed = g.cipher.Seal(nil, nil, payload, []byte(user))
			if _, err := tx.ExecContext(ctx, "UPDATE garmin_links SET tokens = $2 WHERE user_id = $1", user, sealed); err != nil {
				return err
			}
			err = g.providerRequest(ctx, http.MethodDelete, g.apiURL+"/registration", tokens.Access, nil, nil)
			if err != nil && err != garminProviderError(http.StatusNotFound) {
				return errors.Join(err, tx.Commit())
			}
		}
	}
	if err != nil && err != garminProviderError(http.StatusNotFound) && !errors.Is(err, errGarminInvalidGrant) {
		return err
	}
	if _, err := tx.ExecContext(ctx, "DELETE FROM garmin_links WHERE user_id = $1", user); err != nil {
		return err
	}
	return tx.Commit()
}

type garminStatus struct {
	Body struct {
		Available bool `json:"available"`
		Linked    bool `json:"linked"`
	}
}

type garminBegin struct {
	Cookie string `header:"Set-Cookie"`
	Cache  string `header:"Cache-Control"`
	Body   struct {
		URL string `json:"url" format:"uri"`
	}
}

type garminCallbackInput struct {
	State   string `query:"state" required:"true" minLength:"26" maxLength:"26" pattern:"^[A-Z2-7]+$" doc:"Single-use OAuth state issued when linking began"`
	Code    string `query:"code" minLength:"1" maxLength:"2048" doc:"Authorization code returned by Garmin"`
	Error   string `query:"error" minLength:"1" maxLength:"128" doc:"OAuth error returned by Garmin"`
	Browser string `cookie:"__Host-nrl_garmin" required:"true" minLength:"26" maxLength:"26" pattern:"^[A-Z2-7]+$" doc:"Browser binding issued when linking began"`
}

type garminCallbackOutput struct {
	Location string `header:"Location"`
	Cookie   string `header:"Set-Cookie"`
	Cache    string `header:"Cache-Control"`
	Referrer string `header:"Referrer-Policy"`
}

func garminCookie(value string, ttl int) string {
	return (&http.Cookie{Name: garminStateCookie, Value: value, Path: "/",
		HttpOnly: true, Secure: true, SameSite: http.SameSiteLaxMode, MaxAge: ttl}).String()
}

func registerGarmin(api huma.API, store *userExploration, secure func(huma.Operation) huma.Operation) {
	huma.Register(api, secure(huma.Operation{OperationID: "get-garmin-link", Method: http.MethodGet,
		Path: garminOAuthPath, Summary: "Get Garmin account linking status", Tags: []string{"garmin"}}), func(ctx context.Context, _ *struct{}) (*garminStatus, error) {
		out := &garminStatus{}
		if store.garmin == nil {
			return out, nil
		}
		out.Body.Available = true
		user := ctx.Value(authenticatedUserKey{}).(userID)
		err := store.garmin.db.QueryRowContext(ctx, "SELECT EXISTS (SELECT 1 FROM garmin_links WHERE user_id = $1)", user).Scan(&out.Body.Linked)
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Cannot check Garmin link")
		}
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "start-garmin-link", Method: http.MethodPost,
		Path: garminOAuthPath, Summary: "Start Garmin authorization", Tags: []string{"garmin"}}), func(ctx context.Context, _ *struct{}) (*garminBegin, error) {
		if store.garmin == nil {
			return nil, huma.Error503ServiceUnavailable("Garmin account linking is unavailable")
		}
		state, target, err := store.garmin.begin(ctx, ctx.Value(authenticatedUserKey{}).(userID))
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Cannot start Garmin linking")
		}
		out := &garminBegin{Cookie: garminCookie(state, int(garminLifetime.Seconds())), Cache: "no-store"}
		out.Body.URL = target
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "delete-garmin-link", Method: http.MethodDelete,
		Path: garminOAuthPath, Summary: "Disconnect the linked Garmin account", Tags: []string{"garmin"},
		Errors: []int{http.StatusBadGateway}}), func(ctx context.Context, _ *struct{}) (*garminStatus, error) {
		if store.garmin == nil {
			return nil, huma.Error503ServiceUnavailable("Garmin account linking is unavailable")
		}
		ctx, cancel := context.WithTimeout(ctx, 25*time.Second)
		defer cancel()
		if err := store.garmin.disconnect(ctx, ctx.Value(authenticatedUserKey{}).(userID)); err != nil {
			return nil, huma.Error502BadGateway("Could not disconnect Garmin. Try again.")
		}
		out := &garminStatus{}
		out.Body.Available = true
		return out, nil
	})
	api.OpenAPI().Components.SecuritySchemes["garminCallbackCookie"] = &huma.SecurityScheme{
		Type: "apiKey", In: "cookie", Name: garminStateCookie, Description: "Single-use browser binding issued when Garmin linking starts.",
	}
	huma.Register(api, huma.Operation{OperationID: "finish-garmin-link", Method: http.MethodGet,
		Path: garminCallbackPath, Summary: "Complete Garmin authorization", Tags: []string{"garmin"}, DefaultStatus: http.StatusSeeOther,
		Security:    []map[string][]string{{"garminCallbackCookie": {}}},
		Description: "The browser cookie must match the single-use state. Garmin returns exactly one of code or error.",
		Errors:      []int{http.StatusBadRequest, http.StatusServiceUnavailable},
		Middlewares: huma.Middlewares{func(ctx huma.Context, next func(huma.Context)) {
			ctx.SetHeader("Cache-Control", "no-store")
			ctx.SetHeader("Referrer-Policy", "no-referrer")
			next(ctx)
		}},
	}, func(ctx context.Context, in *garminCallbackInput) (*garminCallbackOutput, error) {
		if subtle.ConstantTimeCompare([]byte(in.State), []byte(in.Browser)) != 1 || (in.Code == "") == (in.Error == "") {
			return nil, huma.Error400BadRequest("Invalid Garmin authorization response")
		}
		g := store.garmin
		if g == nil {
			return nil, huma.Error503ServiceUnavailable("Garmin account linking is unavailable")
		}
		user, verifier, err := g.consume(ctx, in.State)
		if errors.Is(err, sql.ErrNoRows) {
			return nil, huma.Error400BadRequest("Garmin authorization has expired or already been used")
		}
		if err != nil {
			return nil, huma.Error503ServiceUnavailable("Cannot verify Garmin authorization")
		}
		result := "canceled"
		if in.Error == "" {
			result = g.finish(ctx, user, in.Code, verifier, in.State)
		}
		return &garminCallbackOutput{Location: "/?garmin=" + result, Cookie: garminCookie("", -1),
			Cache: "no-store", Referrer: "no-referrer"}, nil
	})
}

func (g *garminLinker) finish(ctx context.Context, user userID, code, verifier, state string) string {
	tokens, err := g.exchange(ctx, url.Values{"grant_type": {"authorization_code"},
		"code": {code}, "code_verifier": {verifier}, "redirect_uri": {g.redirect}, "state": {state}})
	if err != nil {
		slog.WarnContext(ctx, "Garmin authorization failed", "step", "token exchange", "reason", err.Error())
		return "failed"
	}
	id, err := g.identify(ctx, tokens.Access)
	if errors.Is(err, errGarminPermission) {
		return "permission"
	}
	if err != nil {
		slog.WarnContext(ctx, "Garmin authorization failed", "step", "load user ID or permissions", "reason", err.Error())
		return "failed"
	}
	if err := g.save(ctx, user, id, state, tokens); errors.Is(err, errGarminConflict) {
		return "conflict"
	} else if err != nil {
		slog.WarnContext(ctx, "Garmin authorization failed", "step", "save link")
		return "failed"
	}
	return "linked"
}

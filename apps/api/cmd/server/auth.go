package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

const googleIssuer = "https://accounts.google.com"
const googleJWKSURL = "https://www.googleapis.com/oauth2/v3/certs"

type userID string

type authenticatedUserKey struct{}
type authenticatedIdentityKey struct{}

type signedInIdentity struct {
	User        userID
	DisplayName string
}

func identityFromContext(ctx context.Context) signedInIdentity {
	identity, _ := ctx.Value(authenticatedIdentityKey{}).(signedInIdentity)
	return identity
}

func identityUser(issuer, subject string) userID {
	return userID(fmt.Sprintf("%x", sha256.Sum256([]byte(issuer+"\x00"+subject))))
}

type bearerVerifier func(context.Context, string) signedInIdentity

func configureBearer(clientID string) (bearerVerifier, error) {
	if strings.TrimSpace(clientID) == "" {
		return nil, errors.New("GOOGLE_OAUTH_CLIENT_ID is required")
	}

	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 5 * time.Second})
	keys := oidc.NewRemoteKeySet(ctx, googleJWKSURL)
	return googleBearer(clientID, keys), nil
}

func googleBearer(clientID string, keys oidc.KeySet) bearerVerifier {
	verifier := oidc.NewVerifier(googleIssuer, keys, &oidc.Config{ClientID: clientID})
	return func(ctx context.Context, token string) signedInIdentity {
		idToken, err := verifier.Verify(ctx, token)
		if err != nil || idToken.Subject == "" || len(idToken.Audience) != 1 {
			return signedInIdentity{}
		}
		var profile struct {
			Name string `json:"name"`
		}
		_ = idToken.Claims(&profile)
		return signedInIdentity{User: identityUser(googleIssuer, idToken.Subject), DisplayName: strings.TrimSpace(profile.Name)}
	}
}

func requireBearer(api huma.API, verify bearerVerifier) func(huma.Context, func(huma.Context)) {
	return requireAuthentication(api, verify, nil)
}

func requireAuthentication(api huma.API, verify bearerVerifier, store *userExploration) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		request, _ := humago.Unwrap(ctx)
		headers := request.Header.Values("Authorization")
		var identity signedInIdentity
		if len(headers) > 0 {
			fields := strings.Fields(headers[0])
			if len(headers) == 1 && verify != nil && len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
				identity = verify(ctx.Context(), fields[1])
			}
		} else if hash, ok := sessionHash(request); ok && store != nil && store.sessions != nil {
			sessionCtx, cancel := context.WithTimeout(ctx.Context(), 5*time.Second)
			var err error
			identity, err = store.sessions.find(sessionCtx, hash)
			cancel()
			if err != nil {
				huma.WriteErr(api, ctx, http.StatusServiceUnavailable, "Cannot verify browser session")
				return
			}
			ctx.SetHeader("Cache-Control", "private, no-store")
			if identity.User != "" && request.Method != http.MethodGet && request.Method != http.MethodHead && !isBrowserWrite(request) {
				huma.WriteErr(api, ctx, http.StatusForbidden, "Browser write header is required")
				return
			}
		}
		if identity.User == "" {
			ctx.SetHeader("WWW-Authenticate", "Bearer")
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "A valid bearer token or browser session is required")
			return
		}
		requestCtx := context.WithValue(request.Context(), authenticatedUserKey{}, identity.User)
		*request = *request.WithContext(context.WithValue(requestCtx, authenticatedIdentityKey{}, identity))
		withBrowserSessionHash(request)
		next(ctx)
	}
}

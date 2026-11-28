package main

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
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

const localUser userID = "local"

func identityUser(issuer, subject string) userID {
	return userID(fmt.Sprintf("%x", sha256.Sum256([]byte(issuer+"\x00"+subject))))
}

type bearerVerifier func(context.Context, string) userID

func configureBearer(clientID, subject, apiToken string) (bearerVerifier, error) {
	clientID = strings.TrimSpace(clientID)
	subject = strings.TrimSpace(subject)
	if clientID == "" && subject == "" {
		if apiToken == "" {
			apiToken = "local-token"
		}
		return staticBearer(apiToken), nil
	}
	if clientID == "" {
		return nil, errors.New("GOOGLE_ALLOWED_SUBJECT requires GOOGLE_OAUTH_CLIENT_ID")
	}

	ctx := oidc.ClientContext(context.Background(), &http.Client{Timeout: 5 * time.Second})
	keys := oidc.NewRemoteKeySet(ctx, googleJWKSURL)
	return googleBearer(clientID, subject, keys), nil
}

func staticBearer(token string) bearerVerifier {
	expected := sha256.Sum256([]byte(token))
	return func(_ context.Context, token string) userID {
		actual := sha256.Sum256([]byte(token))
		if subtle.ConstantTimeCompare(actual[:], expected[:]) == 1 {
			return localUser
		}
		return ""
	}
}

func googleBearer(clientID, subject string, keys oidc.KeySet) bearerVerifier {
	verifier := oidc.NewVerifier(googleIssuer, keys, &oidc.Config{ClientID: clientID})
	return func(ctx context.Context, token string) userID {
		idToken, err := verifier.Verify(ctx, token)
		if err != nil || idToken.Subject == "" || len(idToken.Audience) != 1 || (subject != "" && idToken.Subject != subject) {
			return ""
		}
		return identityUser(googleIssuer, idToken.Subject)
	}
}

func requireBearer(api huma.API, verify bearerVerifier) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		request, _ := humago.Unwrap(ctx)
		headers := request.Header.Values("Authorization")
		if len(headers) == 1 && verify != nil {
			fields := strings.Fields(headers[0])
			if len(fields) == 2 && strings.EqualFold(fields[0], "Bearer") {
				if user := verify(ctx.Context(), fields[1]); user != "" {
					// Keep Huma's adapter context available to the upload middleware.
					*request = *request.WithContext(context.WithValue(request.Context(), authenticatedUserKey{}, user))
					next(ctx)
					return
				}
			}
		}
		ctx.SetHeader("WWW-Authenticate", "Bearer")
		huma.WriteErr(api, ctx, http.StatusUnauthorized, "A valid bearer token is required")
	}
}

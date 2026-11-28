package main

import (
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/danielgtaylor/huma/v2"
	"github.com/go-jose/go-jose/v4"
	"github.com/go-jose/go-jose/v4/jwt"
)

func TestGoogleBearerProtectsV1(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := jose.NewSigner(jose.SigningKey{Algorithm: jose.RS256, Key: key}, nil)
	if err != nil {
		t.Fatal(err)
	}
	const clientID = "test.apps.googleusercontent.com"
	const owner = "123456789"
	keys := &oidc.StaticKeySet{PublicKeys: []crypto.PublicKey{&key.PublicKey}}
	mux, _ := newAPI(nil, googleBearer(clientID, owner, keys))
	multiUserMux, _ := newAPI(nil, googleBearer(clientID, "", keys))

	for _, tc := range []struct {
		name   string
		change func(*jwt.Claims)
		status int
	}{
		{"valid", nil, http.StatusOK},
		{"legacy Google issuer", func(c *jwt.Claims) { c.Issuer = "accounts.google.com" }, http.StatusOK},
		{"different account", func(c *jwt.Claims) { c.Subject = "987654321" }, http.StatusUnauthorized},
		{"missing subject", func(c *jwt.Claims) { c.Subject = "" }, http.StatusUnauthorized},
		{"wrong audience", func(c *jwt.Claims) { c.Audience = jwt.Audience{"other-client"} }, http.StatusUnauthorized},
		{"multiple audiences", func(c *jwt.Claims) { c.Audience = jwt.Audience{clientID, "other-client"} }, http.StatusUnauthorized},
		{"wrong issuer", func(c *jwt.Claims) { c.Issuer = "https://example.com" }, http.StatusUnauthorized},
		{"expired", func(c *jwt.Claims) { c.Expiry = jwt.NewNumericDate(time.Now().Add(-time.Minute)) }, http.StatusUnauthorized},
		{"missing expiry", func(c *jwt.Claims) { c.Expiry = nil }, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			claims := jwt.Claims{Issuer: googleIssuer, Subject: owner, Audience: jwt.Audience{clientID}, Expiry: jwt.NewNumericDate(time.Now().Add(time.Hour))}
			if tc.change != nil {
				tc.change(&claims)
			}
			token, err := jwt.Signed(signer).Claims(claims).Serialize()
			if err != nil {
				t.Fatal(err)
			}
			assertBearerStatus(t, mux, tc.status, "Bearer "+token)
			if tc.name == "different account" {
				assertBearerStatus(t, multiUserMux, http.StatusOK, "Bearer "+token)
			}
			if tc.name == "valid" {
				assertBearerStatus(t, mux, http.StatusUnauthorized, "Bearer "+token, "Bearer "+token)
				untrustedKeys := &oidc.StaticKeySet{}
				untrustedMux, _ := newAPI(nil, googleBearer(clientID, owner, untrustedKeys))
				assertBearerStatus(t, untrustedMux, http.StatusUnauthorized, "Bearer "+token)
			}
		})
	}
	assertBearerStatus(t, mux, http.StatusUnauthorized)
	assertBearerStatus(t, mux, http.StatusUnauthorized, "Bearer local-token")
	assertBearerStatus(t, mux, http.StatusUnauthorized, "Basic local-token")
}

func assertBearerStatus(t *testing.T, handler http.Handler, status int, authorization ...string) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/cities", nil)
	for _, value := range authorization {
		req.Header.Add("Authorization", value)
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != status {
		t.Fatalf("status = %d, want %d; body: %s", rec.Code, status, rec.Body.String())
	}
	if status == http.StatusUnauthorized && rec.Header().Get("WWW-Authenticate") != "Bearer" {
		t.Fatal("missing bearer challenge")
	}
}

func TestConfigureBearer(t *testing.T) {
	for _, pair := range [][2]string{{"", "owner"}} {
		if _, err := configureBearer(pair[0], pair[1], "static-token"); err == nil {
			t.Fatalf("accepted incomplete Google configuration %q", pair)
		}
	}
	verify, err := configureBearer("client-id", "owner", "static-token")
	if err != nil {
		t.Fatal(err)
	}
	if verify(context.Background(), "static-token") != "" || verify(context.Background(), "local-token") != "" {
		t.Fatal("Google authentication accepted an API token")
	}
}

func TestV1BearerSecuritySchema(t *testing.T) {
	_, api := newAPI(nil, nil)
	spec := api.OpenAPI()
	scheme := spec.Components.SecuritySchemes["bearerAuth"]
	if scheme == nil || scheme.Type != "http" || scheme.Scheme != "bearer" {
		t.Fatalf("unexpected bearer security scheme: %+v", scheme)
	}
	for path, item := range spec.Paths {
		for _, op := range []*huma.Operation{item.Get, item.Post} {
			if op == nil {
				continue
			}
			if len(op.Security) != 1 || op.Responses["401"] == nil {
				t.Fatalf("%s %s is missing required authentication", op.Method, path)
			}
			if _, ok := op.Security[0]["bearerAuth"]; !ok {
				t.Fatalf("%s %s is missing the bearer scheme", op.Method, path)
			}
		}
	}
}

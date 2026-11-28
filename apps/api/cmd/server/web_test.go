package main

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrowserShellAndAssets(t *testing.T) {
	state, err := loadExploration("")
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(testUserExploration(state), staticBearer("test-token"))
	registerBrowser(server, "example.apps.googleusercontent.com")

	for _, item := range []struct {
		path, marker string
	}{
		{"/", "example.apps.googleusercontent.com"},
		{"/", `<link rel="icon" type="image/svg+xml" href="/web/brand-mark.svg">`},
		{"/web/brand-mark.svg", "<svg "},
		{"/web/app.js", "/api/v1"},
		{"/web/styles.css", ".sidebar"},
		{"/web/vendor/leaflet.js", "Leaflet 1.9.4"},
	} {
		response := httptest.NewRecorder()
		server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, item.path, nil))
		if response.Code != 200 || !strings.Contains(response.Body.String(), item.marker) {
			t.Fatalf("unexpected browser response at %s: HTTP %d", item.path, response.Code)
		}
		if item.path == "/web/brand-mark.svg" && response.Header().Get("Content-Type") != "image/svg+xml" {
			t.Fatalf("unexpected favicon content type: %q", response.Header().Get("Content-Type"))
		}
	}
	response := httptest.NewRecorder()
	server.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/api/v1/cities", nil))
	if response.Code != http.StatusUnauthorized {
		t.Fatal("browser shell must preserve API authentication")
	}
}

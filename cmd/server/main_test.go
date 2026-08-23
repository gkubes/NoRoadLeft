package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestHelloAndOpenAPI(t *testing.T) {
	server := newServer()
	for _, test := range []struct {
		path       string
		wantStatus int
	}{
		{path: "/api/v1/hello", wantStatus: http.StatusOK},
		{path: "/openapi.json", wantStatus: http.StatusOK},
		{path: "/metrics", wantStatus: http.StatusOK},
	} {
		t.Run(test.path, func(t *testing.T) {
			recorder := httptest.NewRecorder()
			request := httptest.NewRequest(http.MethodGet, test.path, nil)
			server.ServeHTTP(recorder, request)
			if recorder.Code != test.wantStatus {
				t.Fatalf("status = %d, want %d; body: %s", recorder.Code, test.wantStatus, recorder.Body.String())
			}
			if got := recorder.Header().Get("Content-Type"); got == "" {
				t.Fatalf("Content-Type header is empty")
			}
		})
	}
}

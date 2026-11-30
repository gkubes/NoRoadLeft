package main

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"net/textproto"
	"strings"
	"testing"
)

func TestSupportRoutes(t *testing.T) {
	server := testServer(t)
	for _, test := range []struct {
		path       string
		wantStatus int
	}{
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

func v1Request(t *testing.T, server http.Handler, method, path string, body *bytes.Buffer, contentType string) *httptest.ResponseRecorder {
	t.Helper()
	var request *http.Request
	if body == nil {
		request = httptest.NewRequest(method, path, nil)
	} else {
		request = httptest.NewRequest(method, path, body)
		request.Header.Set("Content-Type", contentType)
	}
	request.Header.Set("Authorization", "Bearer test-token")
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, request)
	return recorder
}

func TestV1EndpointsRequireBearerAuthentication(t *testing.T) {
	server := testServer(t)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/api/v1/cities", nil))
	if recorder.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d; body: %s", recorder.Code, http.StatusUnauthorized, recorder.Body.String())
	}
}

func TestV1ReadEndpointsAndValidation(t *testing.T) {
	server := testServer(t)
	for _, path := range []string{
		"/api/v1/cities",
		"/api/v1/cities/018f72ee-4d7a-7000-8000-000000000001",
		"/api/v1/cities/018f72ee-4d7a-7000-8000-000000000001/neighborhoods",
		"/api/v1/neighborhoods/018f72ee-4d7a-7000-8000-000000000053",
		"/api/v1/neighborhoods/018f72ee-4d7a-7000-8000-000000000053/roads?limit=1",
	} {
		if recorder := v1Request(t, server, http.MethodGet, path, nil, ""); recorder.Code != http.StatusOK {
			t.Fatalf("%s status = %d; body: %s", path, recorder.Code, recorder.Body.String())
		}
	}
	if recorder := v1Request(t, server, http.MethodGet, "/api/v1/neighborhoods/018f72ee-4d7a-7000-8000-000000000053/roads?limit=5001", nil, ""); recorder.Code != http.StatusUnprocessableEntity {
		t.Fatalf("limit validation status = %d, want 422; body: %s", recorder.Code, recorder.Body.String())
	}
}

func uploadGPX(t *testing.T, server http.Handler, track string) *httptest.ResponseRecorder {
	t.Helper()
	return uploadGPXWithPrivacy(t, server, track, "")
}

func uploadGPXWithPrivacy(t *testing.T, server http.Handler, track, privacy string) *httptest.ResponseRecorder {
	t.Helper()
	body := &bytes.Buffer{}
	writer := multipart.NewWriter(body)
	if privacy != "" {
		if err := writer.WriteField("keepPrivate", privacy); err != nil {
			t.Fatal(err)
		}
	}
	if track != "" {
		header := textproto.MIMEHeader{}
		header.Set("Content-Disposition", `form-data; name="file"; filename="walk.gpx"`)
		header.Set("Content-Type", "application/gpx+xml")
		file, err := writer.CreatePart(header)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := file.Write([]byte(track)); err != nil {
			t.Fatal(err)
		}
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	return v1Request(t, server, http.MethodPost, "/api/v1/activity-imports", body, writer.FormDataContentType())
}

func TestActivityImportIsMultipartAndIdempotent(t *testing.T) {
	server := testServer(t)
	first := uploadGPX(t, server, capitolHillTrack)
	if first.Code != http.StatusAccepted {
		t.Fatalf("first upload status = %d; body: %s", first.Code, first.Body.String())
	}
	second := uploadGPX(t, server, capitolHillTrack)
	if second.Code != http.StatusOK {
		t.Fatalf("duplicate upload status = %d; body: %s", second.Code, second.Body.String())
	}
	var result struct {
		ID        string `json:"id"`
		Duplicate bool   `json:"duplicate"`
	}
	if err := json.Unmarshal(second.Body.Bytes(), &result); err != nil {
		t.Fatal(err)
	}
	if !result.Duplicate || result.ID == "" {
		t.Fatalf("duplicate result = %#v", result)
	}
	if recorder := v1Request(t, server, http.MethodGet, "/api/v1/activity-imports/"+result.ID, nil, ""); recorder.Code != http.StatusOK {
		t.Fatalf("import status = %d; body: %s", recorder.Code, recorder.Body.String())
	}
}

func TestActivityImportRequiresOneBoundedGPXFile(t *testing.T) {
	server := testServer(t)
	for _, track := range []string{"", "<gpx/>"} {
		if response := uploadGPX(t, server, track); response.Code != http.StatusUnprocessableEntity {
			t.Fatalf("invalid upload = %d, want 422: %s", response.Code, response.Body.String())
		}
	}

	oversized := httptest.NewRequest(http.MethodPost, "/api/v1/activity-imports", nil)
	oversized.Header.Set("Authorization", "Bearer test-token")
	oversized.ContentLength = maxGPXBytes + (64 << 10) + 1
	response := httptest.NewRecorder()
	server.ServeHTTP(response, oversized)
	if response.Code != http.StatusRequestEntityTooLarge {
		t.Fatalf("oversized request (%d bytes) = %d, want 413", oversized.ContentLength, response.Code)
	}
}

func TestOpenAPIV1Contract(t *testing.T) {
	server := testServer(t)
	recorder := httptest.NewRecorder()
	server.ServeHTTP(recorder, httptest.NewRequest(http.MethodGet, "/openapi.json", nil))
	if recorder.Code != http.StatusOK {
		t.Fatal(recorder.Code)
	}
	for _, required := range []string{"/api/v1/cities", "/api/v1/activity-imports", "bearerAuth",
		`"maximum":5000`, `"minimum":1`, `"maxItems":3`, `"maxLength":128`,
		`"format":"uuid"`, `"enum":["unvisited","partial","completed"]`,
		`"name":"If-None-Match"`, `"required":["file"]`, "multipart/form-data",
		`"completionPercent":`, `"boundaryDataRevision":`} {
		if !strings.Contains(recorder.Body.String(), required) {
			t.Fatalf("OpenAPI is missing %q", required)
		}
	}
	var spec struct {
		Paths map[string]map[string]struct {
			Tags []string
		}
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &spec); err != nil {
		t.Fatal(err)
	}
	for path, methods := range map[string][]string{
		garminOAuthPath:    {"get", "post", "delete"},
		garminCallbackPath: {"get"},
	} {
		for _, method := range methods {
			tags := spec.Paths[path][method].Tags
			if len(tags) != 1 || tags[0] != "garmin" {
				t.Errorf("%s %s tags = %v, want [garmin]", method, path, tags)
			}
		}
	}
}

func testServer(t *testing.T) http.Handler {
	t.Helper()
	state := newExplorationState(testUser, nil, bundledCities)
	return newServer(testUserExploration(state), verifyTestBearer)
}

func testUserExploration(state *apiState) *userExploration {
	state.Owner = testUser
	store := newUserExploration(nil)
	store.cities = state.cities
	store.states[testUser] = state
	return store
}

var testUser = identityUser("test-issuer", "test-user")

func verifyTestBearer(_ context.Context, token string) signedInIdentity {
	if token == "test-token" {
		return signedInIdentity{User: testUser}
	}
	return signedInIdentity{}
}

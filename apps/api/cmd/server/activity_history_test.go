package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestActivityHistoryPaginatesSavedImportsForTheAuthenticatedUser(t *testing.T) {
	const path = "/api/v1/activities"
	alice := identityUser("test", "alice")
	bob := identityUser("test", "bob")
	storage := newTestExplorationStorage()
	store := newUserExploration(storage)
	state, err := store.forUser(alice)
	if err != nil {
		t.Fatal(err)
	}
	date := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	older := "00000000-0000-4000-8000-000000000001"
	newer := "00000000-0000-4000-8000-000000000002"
	incomplete := "00000000-0000-4000-8000-000000000003"
	state.Imports[older] = importRecord{ID: older, Status: "completed", CreatedAt: date, Hash: "legacy-gpx"}
	state.Imports[newer] = importRecord{ID: newer, Status: "completed", CreatedAt: date, Hash: "garmin:legacy", NewlyExploredM: 42}
	state.Imports[incomplete] = importRecord{ID: incomplete, Status: "failed", CreatedAt: date}
	if err := storage.save(t.Context(), state.explorationSnapshot); err != nil {
		t.Fatal(err)
	}

	server, api := newAPI(newUserExploration(storage), func(_ context.Context, token string) signedInIdentity {
		return signedInIdentity{User: map[string]userID{"alice": alice, "bob": bob}[token]}
	})
	request := func(token, query string, status int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(http.MethodGet, path+query, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s returned %d, want %d: %s", query, res.Code, status, res.Body)
		}
		return res
	}
	decode := func(res *httptest.ResponseRecorder) activityHistoryPage {
		return decodeResponse[activityHistoryPage](t, res)
	}

	request("", "", http.StatusUnauthorized)
	for _, query := range []string{"", "?limit=100"} {
		full := decode(request("alice", query, http.StatusOK))
		if len(full.Items) != 2 || full.NextCursor != "" {
			t.Fatalf("unexpected full page: %+v", full)
		}
	}
	first := decode(request("alice", "?limit=1", http.StatusOK))
	if len(first.Items) != 1 || first.Items[0].ID != newer || first.Items[0].Source != "garmin" ||
		first.Items[0].NewlyExploredLengthM != 42 || first.NextCursor != newer {
		t.Fatalf("unexpected first page: %+v", first)
	}
	last := decode(request("alice", "?limit=1&cursor="+first.NextCursor, http.StatusOK))
	if len(last.Items) != 1 || last.Items[0].ID != older || last.Items[0].Source != "gpx" || last.NextCursor != "" {
		t.Fatalf("unexpected last page: %+v", last)
	}
	empty := decode(request("bob", "", http.StatusOK))
	if empty.Items == nil || len(empty.Items) != 0 || empty.NextCursor != "" {
		t.Fatalf("unexpected empty page: %+v", empty)
	}
	for _, query := range []string{"?limit=0", "?limit=101", "?limit=abc", "?cursor=invalid", "?cursor=" + incomplete} {
		request("alice", query, http.StatusUnprocessableEntity)
	}
	request("bob", "?cursor="+newer, http.StatusUnprocessableEntity)

	params := api.OpenAPI().Paths[path].Get.Parameters
	if len(params) != 2 {
		t.Fatalf("unexpected history parameters: %+v", params)
	}
	limit, cursor := params[0], params[1]
	if limit.Name != "limit" || limit.Required || limit.Schema.Default != 25 ||
		limit.Schema.Minimum == nil || *limit.Schema.Minimum != 1 ||
		limit.Schema.Maximum == nil || *limit.Schema.Maximum != 100 {
		t.Fatalf("unexpected limit schema: %+v", limit.Schema)
	}
	if cursor.Name != "cursor" || cursor.Required || cursor.Schema.Format != "uuid" ||
		cursor.Schema.MinLength == nil || *cursor.Schema.MinLength != 36 ||
		cursor.Schema.MaxLength == nil || *cursor.Schema.MaxLength != 36 {
		t.Fatalf("unexpected cursor schema: %+v", cursor.Schema)
	}
}

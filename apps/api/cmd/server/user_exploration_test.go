package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestV1ExplorationIsScopedToTheAuthenticatedUser(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exploration.json")
	a := identityUser("test-issuer", "a")
	b := identityUser("test-issuer", "b")
	verify := func(_ context.Context, token string) userID {
		return map[string]userID{"a": a, "b": b}[token]
	}
	open := func() *userExploration {
		t.Helper()
		store, err := openUserExploration(path, "")
		if err != nil {
			t.Fatal(err)
		}
		return store
	}
	store := open()
	server := newServer(store, verify)
	asUser := func(token string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			r.Header.Set("Authorization", "Bearer "+token)
			server.ServeHTTP(w, r)
		})
	}
	alice, bob := asUser("a"), asUser("b")

	roads := capitolHillPath + "/roads?limit=1"
	etag := v1Request(t, alice, http.MethodGet, roads, nil, "").Header().Get("ETag")
	req := httptest.NewRequest(http.MethodGet, roads, nil)
	req.Header.Set("If-None-Match", etag)
	res := httptest.NewRecorder()
	bob.ServeHTTP(res, req)
	if etag == "" || res.Code != http.StatusOK || res.Header().Get("ETag") == etag {
		t.Fatal("a road cache validator matched another user's representation")
	}

	upload := func(handler http.Handler) string {
		t.Helper()
		res := uploadGPX(t, handler, capitolHillTrack)
		var out importResponse
		if res.Code != http.StatusAccepted {
			t.Fatalf("upload status = %d: %s", res.Code, res.Body)
		}
		if err := json.Unmarshal(res.Body.Bytes(), &out.Body); err != nil {
			t.Fatal(err)
		}
		return out.Body.ID
	}
	state, err := store.forUser(a)
	if err != nil {
		t.Fatal(err)
	}
	id := upload(alice)
	waitForImport(t, state, id)
	progress := func(handler http.Handler) float64 {
		t.Helper()
		res := v1Request(t, handler, http.MethodGet, capitolHillPath, nil, "")
		return decodeResponse[struct {
			Feature neighborhoodFeature
		}](t, res).Feature.Properties.ExploredLengthM
	}
	for _, current := range []*userExploration{store, open()} {
		store = current
		server = newServer(store, verify)
		if progress(alice) <= 0 || progress(bob) != 0 {
			t.Fatal("exploration progress was lost or shared across users")
		}
		for _, path := range []string{
			"/api/v1/activity-imports/" + id,
			"/api/v1/activities/" + id,
			"/api/v1/activities/" + id + "/matched-roads",
		} {
			if res := v1Request(t, alice, http.MethodGet, path, nil, ""); res.Code != http.StatusOK {
				t.Fatalf("owner GET %s = %d", path, res.Code)
			}
			if res := v1Request(t, bob, http.MethodGet, path, nil, ""); res.Code != http.StatusNotFound {
				t.Fatalf("non-owner GET %s = %d", path, res.Code)
			}
		}
	}

	bobID := upload(bob)
	if bobID == id {
		t.Fatal("identical uploads by different users shared an import ID")
	}
	state, err = store.forUser(b)
	if err != nil {
		t.Fatal(err)
	}
	waitForImport(t, state, bobID)
}

func TestLegacyExplorationStaysWithItsAssignedOwner(t *testing.T) {
	path := filepath.Join(t.TempDir(), "exploration.json")
	legacy, err := loadExploration(path)
	if err != nil {
		t.Fatal(err)
	}
	legacy.Revision = 12
	if err := writeSnapshot(path, legacy.explorationSnapshot); err != nil {
		t.Fatal(err)
	}
	if _, err := openUserExploration(path, ""); err == nil {
		t.Fatal("opened unassigned legacy progress without an owner")
	}

	owner := identityUser(googleIssuer, "owner")
	other := identityUser(googleIssuer, "other")
	if _, err := openUserExploration(path, owner); err != nil {
		t.Fatal(err)
	}
	if _, err := openUserExploration(path, other); err == nil {
		t.Fatal("reassigned legacy progress to a different owner")
	}
	store, err := openUserExploration(path, "")
	if err != nil {
		t.Fatal(err)
	}
	for user, revision := range map[userID]uint64{owner: 12, other: 0} {
		state, err := store.forUser(user)
		if err != nil {
			t.Fatal(err)
		}
		if state.Revision != revision {
			t.Fatalf("revision = %d, want %d", state.Revision, revision)
		}
	}
}

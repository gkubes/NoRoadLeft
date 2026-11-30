package main

import (
	"context"
	"crypto/sha256"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"testing"
	"time"
)

type testUserDeletionQueue map[userID]bool // true while cleanup is pending

func (queue testUserDeletionQueue) request(_ context.Context, user userID) error {
	if _, exists := queue[user]; !exists {
		queue[user] = true
	}
	return nil
}

func (queue testUserDeletionQueue) requested(_ context.Context, user userID) (bool, error) {
	_, exists := queue[user]
	return exists, nil
}

func (queue testUserDeletionQueue) pending(context.Context) ([]userID, error) {
	var users []userID
	for user, pending := range queue {
		if pending {
			users = append(users, user)
		}
	}
	return users, nil
}

func (queue testUserDeletionQueue) complete(_ context.Context, user userID) error {
	queue[user] = false
	return nil
}

func TestAccountDeletionUnenrollsAndPurgesOnlyTheCaller(t *testing.T) {
	storage := newTestExplorationStorage()
	store := newUserExploration(storage)
	queue := testUserDeletionQueue{}
	store.deletions = queue
	alice := identityUser("test", "alice")
	bob := identityUser("test", "bob")
	verify := func(_ context.Context, token string) signedInIdentity {
		return signedInIdentity{User: map[string]userID{"alice": alice, "bob": bob}[token]}
	}
	server, api := newAPI(store, verify)
	request := func(method, path, token string, status int) {
		t.Helper()
		req := httptest.NewRequest(method, path, nil)
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		res := httptest.NewRecorder()
		server.ServeHTTP(res, req)
		if res.Code != status {
			t.Fatalf("%s %s = %d, want %d: %s", method, path, res.Code, status, res.Body)
		}
	}

	aliceState, err := store.forUser(alice)
	if err != nil {
		t.Fatal(err)
	}
	bobState, err := store.forUser(bob)
	if err != nil {
		t.Fatal(err)
	}
	pendingImport, _ := aliceState.reserveImport("pending")
	for _, state := range []*apiState{aliceState, bobState} {
		if err := storage.save(t.Context(), state.explorationSnapshot); err != nil {
			t.Fatal(err)
		}
	}

	request(http.MethodDelete, "/api/v1/account", "", http.StatusUnauthorized)
	request(http.MethodDelete, "/api/v1/account", "invalid", http.StatusUnauthorized)
	if len(queue) != 0 {
		t.Fatal("unauthenticated requests changed the queue")
	}
	request(http.MethodDelete, "/api/v1/account", "alice", http.StatusAccepted)
	request(http.MethodDelete, "/api/v1/account", "alice", http.StatusAccepted)
	request(http.MethodGet, "/api/v1/cities", "alice", http.StatusForbidden)
	request(http.MethodGet, "/api/v1/cities", "bob", http.StatusOK)
	if !queue[alice] {
		t.Fatal("deletion did not queue cleanup")
	}
	if _, found, err := storage.load(t.Context(), alice); err != nil || !found {
		t.Fatalf("request performed synchronous cleanup: %v", err)
	}

	if err := store.processUserDeletions(t.Context()); err != nil {
		t.Fatal(err)
	}
	aliceState.finishImport(pendingImport, nil)
	if record, _ := aliceState.reserveImport("after-purge"); record.ID != "" {
		t.Fatal("stale state accepted an import after cleanup")
	}
	if _, found, err := storage.load(t.Context(), alice); err != nil || found {
		t.Fatalf("deleted user's snapshot still exists or load failed: %v", err)
	}
	if _, found, err := storage.load(t.Context(), bob); err != nil || !found {
		t.Fatalf("other user's snapshot was lost: %v", err)
	}
	if queue[alice] || store.states[alice] != nil || len(aliceState.pending) != 0 {
		t.Fatal("cleanup left pending work or cached account data")
	}
	restarted := newUserExploration(storage)
	restarted.deletions = queue
	server, _ = newAPI(restarted, verify)
	request(http.MethodGet, "/api/v1/cities", "alice", http.StatusForbidden)
	request(http.MethodDelete, "/api/v1/account", "alice", http.StatusAccepted)
	if queue[alice] {
		t.Fatal("a duplicate deletion requeued a completed job")
	}

	op := api.OpenAPI().Paths["/api/v1/account"].Delete
	if op.RequestBody != nil || len(op.Security) != 2 || op.Security[0]["bearerAuth"] == nil || op.Security[1]["browserSession"] == nil ||
		op.Responses["202"] == nil || op.Responses["401"] == nil || op.Responses["503"] == nil {
		t.Fatalf("unexpected deletion OpenAPI operation: %+v", op)
	}
}

func TestUserDeletionRetriesFailedCleanupAfterRestart(t *testing.T) {
	storage := newTestExplorationStorage()
	user := identityUser("test", "alice")
	queue := testUserDeletionQueue{user: true}
	store := newUserExploration(storage)
	store.deletions = queue
	storage.purgeErr = errors.New("storage unavailable")
	if err := store.processUserDeletions(t.Context()); err == nil || !queue[user] {
		t.Fatal("failed cleanup should remain pending")
	}
	storage.purgeErr = nil
	restarted := newUserExploration(storage)
	restarted.deletions = queue
	if err := restarted.processUserDeletions(t.Context()); err != nil || queue[user] {
		t.Fatalf("cleanup did not finish after restart: %v", err)
	}
}

func TestPostgresDeletionSurvivesReconnection(t *testing.T) {
	dsn := os.Getenv("TEST_DELETION_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DELETION_DATABASE_URL to a PostgreSQL test database")
	}
	ctx := t.Context()
	queue, err := openUserDeletions(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer queue.db.Close()
	user := identityUser("deletion-test", t.TempDir())
	hash := sha256.Sum256([]byte(user))
	sessions := postgresBrowserSessions{db: queue.db}
	if err := sessions.create(ctx, signedInIdentity{User: user, DisplayName: "Google Name"}, [32]byte{}, hash, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		// The test uses a unique synthetic account in the test database.
		cleanup, err := openUserDeletions(context.Background(), dsn)
		if err != nil {
			t.Error(err)
			return
		}
		defer cleanup.db.Close()
		if _, err := cleanup.db.Exec("DELETE FROM browser_sessions WHERE user_id = $1", user); err != nil {
			t.Error(err)
		}
		if _, err := cleanup.db.Exec("DELETE FROM pending_user_deletes WHERE user_id = $1", user); err != nil {
			t.Error(err)
		}
	})

	if err := queue.request(ctx, user); err != nil {
		t.Fatal(err)
	}
	if err := queue.db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := openUserDeletions(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.db.Close()
	sessions = postgresBrowserSessions{db: reopened.db}
	if authenticated, err := sessions.find(ctx, hash); err != nil || authenticated != (signedInIdentity{User: user, DisplayName: "Google Name"}) {
		t.Fatalf("browser session was lost after reconnecting: %v", err)
	}
	pending, err := reopened.pending(ctx)
	if err != nil || !slices.Contains(pending, user) {
		t.Fatalf("request was lost after reconnecting: %v", err)
	}
	if err := reopened.complete(ctx, user); err != nil {
		t.Fatal(err)
	}
	if authenticated, err := sessions.find(ctx, hash); err != nil || authenticated.User != "" {
		t.Fatalf("browser session survived account cleanup: %v", err)
	}
	if err := sessions.create(ctx, signedInIdentity{User: user, DisplayName: "Google Name"}, [32]byte{}, hash, time.Now().Add(time.Hour)); !errors.Is(err, errBrowserAccountDeleted) {
		t.Fatalf("unenrolled account session creation returned %v", err)
	}
	if err := reopened.request(ctx, user); err != nil {
		t.Fatal(err)
	}
	pending, err = reopened.pending(ctx)
	if err != nil || slices.Contains(pending, user) {
		t.Fatalf("completed deletion was queued again: %v", err)
	}
	if disabled, err := reopened.requested(ctx, user); err != nil || !disabled {
		t.Fatalf("completed deletion did not keep the account disabled: %v", err)
	}
}

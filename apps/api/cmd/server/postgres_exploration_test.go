package main

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"sync"
	"testing"
)

type testExplorationStorage struct {
	mu        sync.Mutex
	snapshots map[userID][]byte
	purgeErr  error
}

func newTestExplorationStorage() *testExplorationStorage {
	return &testExplorationStorage{snapshots: map[userID][]byte{}}
}

func (storage *testExplorationStorage) save(_ context.Context, snapshot explorationSnapshot) error {
	data, err := json.Marshal(snapshot)
	if err != nil {
		return err
	}
	storage.mu.Lock()
	defer storage.mu.Unlock()
	storage.snapshots[snapshot.Owner] = data
	return nil
}

func (storage *testExplorationStorage) load(_ context.Context, user userID) (explorationSnapshot, bool, error) {
	storage.mu.Lock()
	defer storage.mu.Unlock()
	var snapshot explorationSnapshot
	data, found := storage.snapshots[user]
	if !found {
		return snapshot, false, nil
	}
	err := json.Unmarshal(data, &snapshot)
	return snapshot, true, err
}

func (storage *testExplorationStorage) purge(_ context.Context, user userID) error {
	storage.mu.Lock()
	defer storage.mu.Unlock()
	if storage.purgeErr != nil {
		return storage.purgeErr
	}
	delete(storage.snapshots, user)
	return nil
}

func TestPostgresExplorationSurvivesBackendRestart(t *testing.T) {
	dsn := os.Getenv("TEST_DELETION_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DELETION_DATABASE_URL to a PostgreSQL test database")
	}
	user := identityUser("exploration-test", t.TempDir())
	open := func() (*postgresUserDeletions, *userExploration) {
		t.Helper()
		queue, err := openUserDeletions(t.Context(), dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { queue.db.Close() })
		storage, err := openPostgresExploration(t.Context(), queue.db)
		if err != nil {
			t.Fatal(err)
		}
		store := newUserExploration(storage)
		store.deletions = queue
		return queue, store
	}
	queue, store := open()
	t.Cleanup(func() {
		cleanup, err := openUserDeletions(context.Background(), dsn)
		if err != nil {
			t.Error(err)
			return
		}
		defer cleanup.db.Close()
		for _, query := range []string{
			"DELETE FROM user_exploration WHERE user_id = $1",
			"DELETE FROM pending_user_deletes WHERE user_id = $1",
		} {
			if _, err := cleanup.db.Exec(query, user); err != nil {
				t.Error(err)
			}
		}
	})
	verify := func(_ context.Context, token string) signedInIdentity {
		if token == "test-token" {
			return signedInIdentity{User: user}
		}
		return signedInIdentity{}
	}
	server := newServer(store, verify)
	upload := uploadGPX(t, server, capitolHillTrack)
	var out importResponse
	if upload.Code != http.StatusAccepted {
		t.Fatalf("upload = %d: %s", upload.Code, upload.Body)
	}
	if err := json.Unmarshal(upload.Body.Bytes(), &out.Body); err != nil {
		t.Fatal(err)
	}
	state, err := store.forUser(user)
	if err != nil {
		t.Fatal(err)
	}
	completed := waitForImport(t, state, out.Body.ID)
	if completed.NewlyExploredM <= 0 {
		t.Fatal("GPX upload did not explore any streets")
	}
	if err := queue.db.Close(); err != nil {
		t.Fatal(err)
	}

	queue, store = open()
	server = newServer(store, verify)
	history := decodeResponse[activityHistoryPage](t, v1Request(t, server, http.MethodGet, "/api/v1/activities", nil, ""))
	if len(history.Items) != 1 || history.Items[0].ID != completed.ID {
		t.Fatalf("uploaded activity missing after restart: %+v", history)
	}
	progress := decodeResponse[struct{ Feature neighborhoodFeature }](t,
		v1Request(t, server, http.MethodGet, capitolHillPath, nil, ""))
	if progress.Feature.Properties.ExploredLengthM <= 0 {
		t.Fatal("explored length was lost after restart")
	}
	track, hash, err := parseTrack([]byte(capitolHillTrack))
	if err != nil {
		t.Fatal(err)
	}
	state, err = store.forUser(user)
	if err != nil {
		t.Fatal(err)
	}
	if record, duplicate := state.beginImport(hash, track); !duplicate || record.ID != completed.ID {
		t.Fatal("duplicate upload was not recognized after restart")
	}

	if err := queue.request(t.Context(), user); err != nil {
		t.Fatal(err)
	}
	if err := store.processUserDeletions(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.storage.load(t.Context(), user); err != nil || found {
		t.Fatalf("deleted user's snapshot still exists or load failed: %v", err)
	}
}

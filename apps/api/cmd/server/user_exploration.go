package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type userExploration struct {
	mu          sync.Mutex
	path        string
	states      map[userID]*apiState
	deletions   userDeletionQueue
	garminOwner userID
	stopGarmin  context.CancelFunc
}

func newUserExploration(path string) *userExploration {
	return &userExploration{path: path, states: make(map[userID]*apiState)}
}

func (store *userExploration) forUser(user userID) (*apiState, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.loadUser(user)
}

func (store *userExploration) loadUser(user userID) (*apiState, error) {
	if state := store.states[user]; state != nil {
		return state, nil
	}
	var path string
	if store.path != "" {
		dir := store.path + ".users"
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		path = store.userPath(user)
	}
	state, err := loadExploration(path)
	if err != nil {
		return nil, err
	}
	if state.Owner != "" && state.Owner != user {
		return nil, errors.New("exploration file belongs to another user")
	}
	state.Owner = user
	store.states[user] = state
	return state, nil
}

func (store *userExploration) forRequest(ctx context.Context) (*apiState, error) {
	user, ok := ctx.Value(authenticatedUserKey{}).(userID)
	if !ok || user == "" {
		return nil, huma.Error401Unauthorized("A valid bearer token is required")
	}
	store.mu.Lock()
	defer store.mu.Unlock()
	if state := store.states[user]; state != nil {
		return state, nil
	}
	// Recheck before loading so a request admitted before deletion cannot
	// recreate state after cleanup has removed it from the cache.
	if err := store.checkEnrollment(ctx, user); err != nil {
		return nil, err
	}
	state, err := store.loadUser(user)
	if err != nil {
		return nil, huma.Error500InternalServerError("Cannot load exploration state")
	}
	return state, nil
}

func (store *userExploration) checkEnrollment(ctx context.Context, user userID) huma.StatusError {
	if store == nil || store.deletions == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	deleted, err := store.deletions.requested(ctx, user)
	if err != nil {
		return huma.Error503ServiceUnavailable("Cannot check account status")
	}
	if deleted {
		return huma.Error403Forbidden("This account is unenrolled")
	}
	return nil
}

func (store *userExploration) requestDeletion(ctx context.Context, user userID) error {
	if store == nil || store.deletions == nil {
		return huma.Error503ServiceUnavailable("Account deletion is unavailable")
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	if err := store.deletions.request(ctx, user); err != nil {
		return huma.Error503ServiceUnavailable("Cannot record account deletion")
	}
	if user == store.garminOwner && store.stopGarmin != nil {
		store.stopGarmin()
	}
	return nil
}

func (store *userExploration) userPath(user userID) string {
	return filepath.Join(store.path+".users", string(user)+".json")
}

func (store *userExploration) purgeUser(user userID) error {
	store.mu.Lock()
	defer store.mu.Unlock()
	if state := store.states[user]; state != nil {
		state.mu.Lock()
		state.deleted = true
		state.explorationSnapshot = explorationSnapshot{}
		state.pending = nil
		state.hashes = nil
		state.mu.Unlock()
		delete(store.states, user)
	}

	if store.path == "" {
		return nil
	}
	path := store.userPath(user)
	dir, err := os.Open(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	// The staging file can survive an interrupted snapshot write.
	for _, file := range []string{path, snapshotStagingPath(path)} {
		if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	entries, err := dir.ReadDir(-1)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if !entry.Type().IsRegular() || !strings.HasPrefix(entry.Name(), ".exploration-") {
			continue
		}
		if err := removeLegacyStagingFile(filepath.Join(dir.Name(), entry.Name()), user); err != nil {
			return err
		}
	}
	return dir.Sync()
}

// Older servers used anonymous staging filenames. Owner was encoded first,
// so it can be read even if the rest of an interrupted write is incomplete.
func removeLegacyStagingFile(path string, user userID) error {
	file, err := os.Open(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	decoder := json.NewDecoder(io.LimitReader(file, 128))
	start, _ := decoder.Token()
	field, _ := decoder.Token()
	owner, _ := decoder.Token()
	file.Close()
	if start == json.Delim('{') && field == "Owner" && owner == string(user) {
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return nil
}

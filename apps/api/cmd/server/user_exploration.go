package main

import (
	"context"
	"errors"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type userExploration struct {
	mu        sync.Mutex
	storage   explorationStorage
	cities    *cityCatalog
	states    map[userID]*apiState
	deletions userDeletionQueue
	garmin    *garminLinker
	sessions  browserSessions
	sharing   *walkSharing
}

func newUserExploration(storage explorationStorage) *userExploration {
	return &userExploration{storage: storage, sharing: newWalkSharing(), cities: bundledCities, states: make(map[userID]*apiState)}
}

func (store *userExploration) forUser(user userID) (*apiState, error) {
	store.mu.Lock()
	defer store.mu.Unlock()
	return store.loadUser(context.Background(), user)
}

func (store *userExploration) loadUser(ctx context.Context, user userID) (*apiState, error) {
	if state := store.states[user]; state != nil {
		return state, nil
	}
	state := newExplorationState(user, store.storage, store.cities)
	if store.storage != nil {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		snapshot, found, err := store.storage.load(ctx, user)
		if err != nil {
			return nil, err
		}
		if found {
			if snapshot.Owner != user ||
				snapshot.Coverage == nil || snapshot.Imports == nil {
				return nil, errors.New("invalid exploration snapshot for user or road-data revision")
			}
			if err := store.cities.upgradeCoverage(&snapshot); err != nil {
				return nil, err
			}
			state.explorationSnapshot = snapshot
			for id, record := range snapshot.Imports {
				state.hashes[record.Hash] = id
			}
		}
	}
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
	state, err := store.loadUser(ctx, user)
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
	return nil
}

func (store *userExploration) purgeUser(ctx context.Context, user userID) error {
	if err := store.sharing.purge(ctx, user); err != nil {
		return err
	}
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

	if store.storage == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	return store.storage.purge(ctx, user)
}

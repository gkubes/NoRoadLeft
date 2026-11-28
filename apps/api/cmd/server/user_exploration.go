package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"sync"

	"github.com/danielgtaylor/huma/v2"
)

type userExploration struct {
	mu     sync.Mutex
	path   string
	states map[userID]*apiState
}

func newUserExploration(path string) *userExploration {
	return &userExploration{path: path, states: make(map[userID]*apiState)}
}

func (store *userExploration) forUser(user userID) (*apiState, error) {
	store.mu.Lock()
	defer store.mu.Unlock()

	if state := store.states[user]; state != nil {
		return state, nil
	}
	var path string
	if store.path != "" {
		dir := store.path + ".users"
		if err := os.MkdirAll(dir, 0700); err != nil {
			return nil, err
		}
		path = filepath.Join(dir, string(user)+".json")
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
	state, err := store.forUser(user)
	if err != nil {
		return nil, huma.Error500InternalServerError("Cannot load exploration state")
	}
	return state, nil
}

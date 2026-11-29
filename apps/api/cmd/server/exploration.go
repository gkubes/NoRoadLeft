package main

import (
	"context"
	"crypto/rand"
	"fmt"
	"maps"
	"slices"
	"sync"
	"time"
)

type importRecord struct {
	ID, Hash, Status string
	CreatedAt        time.Time
	KeepPrivate      bool `json:",omitempty"`
	MatchedLengthM   float64
	NewlyExploredM   float64
	NeighborhoodIDs  []string
	Matches          map[string][]interval
}

type explorationSnapshot struct {
	Owner                 userID `json:",omitempty"`
	RoadDataRevisions     map[string]string
	LegacySeattleRevision string `json:"RoadDataRevision,omitempty"`
	Revision              uint64
	Coverage              map[string][]interval
	Imports               map[string]importRecord
}

type apiState struct {
	mu sync.RWMutex
	explorationSnapshot
	hashes  map[string]string
	pending map[string]importRecord
	storage explorationStorage
	cities  *cityCatalog
	deleted bool
}

func newExplorationState(user userID, storage explorationStorage, cities *cityCatalog) *apiState {
	return &apiState{
		explorationSnapshot: explorationSnapshot{Owner: user, RoadDataRevisions: cities.roadRevisions(),
			Coverage: map[string][]interval{}, Imports: map[string]importRecord{}},
		hashes: map[string]string{}, pending: map[string]importRecord{}, storage: storage, cities: cities,
	}
}

func (state *apiState) persist(snapshot explorationSnapshot) error {
	if state.storage == nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return state.storage.save(ctx, snapshot)
}

func (state *apiState) beginImport(hash string, track [][]position) (importRecord, bool) {
	return state.beginImportWithPrivacy(hash, track, false)
}

func (state *apiState) beginImportWithPrivacy(hash string, track [][]position, keepPrivate bool) (importRecord, bool) {
	record, duplicate := state.reserveImportWithPrivacy(hash, keepPrivate)
	if !duplicate && record.ID != "" {
		go state.finishImport(record, track)
	}
	return record, duplicate
}

func (state *apiState) reserveImport(hash string) (importRecord, bool) {
	return state.reserveImportWithPrivacy(hash, false)
}

func (state *apiState) reserveImportWithPrivacy(hash string, keepPrivate bool) (importRecord, bool) {
	state.mu.Lock()
	defer state.mu.Unlock()
	if state.deleted {
		return importRecord{}, false
	}
	if id, found := state.hashes[hash]; found {
		if record, complete := state.Imports[id]; complete {
			return record, true
		}
		return state.pending[id], true
	}
	var id [16]byte
	rand.Read(id[:])
	id[6] = (id[6] & 0x0f) | 0x40
	id[8] = (id[8] & 0x3f) | 0x80
	uuid := fmt.Sprintf("%x-%x-%x-%x-%x", id[:4], id[4:6], id[6:8], id[8:10], id[10:])
	record := importRecord{ID: uuid, Hash: hash, KeepPrivate: keepPrivate, Status: "queued", CreatedAt: time.Now().UTC()}
	state.hashes[hash] = uuid
	state.pending[uuid] = record
	return record, false
}

func (state *apiState) finishImport(record importRecord, track [][]position) {
	record.Status = "processing"
	state.mu.Lock()
	if state.deleted {
		state.mu.Unlock()
		return
	}
	state.pending[record.ID] = record
	state.mu.Unlock()
	record.Matches = state.cities.match(track)

	state.mu.Lock()
	defer state.mu.Unlock()
	if state.deleted {
		return
	}
	next := state.explorationSnapshot
	next.Coverage = maps.Clone(next.Coverage)
	next.Imports = maps.Clone(next.Imports)
	affected := map[string]bool{}
	for id, matched := range record.Matches {
		existing := next.Coverage[id]
		union := mergeCoverage(append(slices.Clone(existing), matched...))
		gain := coveredLength(union) - coveredLength(existing)
		next.Coverage[id] = union
		record.MatchedLengthM += coveredLength(matched)
		record.NewlyExploredM += max(0, gain)
		if gain > 0 {
			for _, area := range state.cities.roadCities[id].streets[id].NeighborhoodIDs {
				affected[area] = true
			}
		}
	}
	record.NeighborhoodIDs = slices.Sorted(maps.Keys(affected))
	record.Status = "completed"
	if record.NewlyExploredM > 0 {
		next.Revision++
	}
	next.Imports[record.ID] = record
	if err := state.persist(next); err != nil {
		record.Status = "failed"
		state.pending[record.ID] = record
		delete(state.hashes, record.Hash)
		return
	}
	state.explorationSnapshot = next
	delete(state.pending, record.ID)
}

func (state *apiState) getImport(id string) (importRecord, bool) {
	state.mu.RLock()
	defer state.mu.RUnlock()
	if record, found := state.Imports[id]; found {
		return record, true
	}
	record, found := state.pending[id]
	return record, found
}

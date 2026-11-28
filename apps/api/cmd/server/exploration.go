package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"os"
	"slices"
	"sync"
	"time"
)

type importRecord struct {
	ID, Hash, Status string
	CreatedAt        time.Time
	MatchedLengthM   float64
	NewlyExploredM   float64
	NeighborhoodIDs  []string
	Matches          map[string][]interval
}

type explorationSnapshot struct {
	Owner            userID `json:",omitempty"`
	RoadDataRevision string
	Revision         uint64
	Coverage         map[string][]interval
	Imports          map[string]importRecord
}

type apiState struct {
	mu sync.RWMutex
	explorationSnapshot
	hashes  map[string]string
	pending map[string]importRecord
	path    string
	deleted bool
}

func loadExploration(path string) (*apiState, error) {
	state := &apiState{
		explorationSnapshot: explorationSnapshot{RoadDataRevision: seattle.RoadDataRevision,
			Coverage: map[string][]interval{}, Imports: map[string]importRecord{}},
		hashes: map[string]string{}, pending: map[string]importRecord{}, path: path,
	}
	if path == "" {
		return state, nil
	}
	content, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return state, nil
	}
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal(content, &state.explorationSnapshot); err != nil {
		return nil, err
	}
	if state.RoadDataRevision != seattle.RoadDataRevision {
		return nil, errors.New("stored progress belongs to another road-data revision")
	}
	if state.Coverage == nil || state.Imports == nil {
		return nil, errors.New("invalid exploration snapshot")
	}
	for id, record := range state.Imports {
		state.hashes[record.Hash] = id
	}
	return state, nil
}

func snapshotStagingPath(path string) string {
	return path + ".tmp"
}

func writeSnapshot(path string, snapshot explorationSnapshot) error {
	if path == "" {
		return nil
	}
	file, err := os.OpenFile(snapshotStagingPath(path), os.O_WRONLY|os.O_CREATE|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	defer file.Close()
	if err := json.NewEncoder(file).Encode(snapshot); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return err
	}
	if err := file.Close(); err != nil {
		return err
	}
	return os.Rename(file.Name(), path)
}

func (state *apiState) beginImport(hash string, track [][]position) (importRecord, bool) {
	record, duplicate := state.reserveImport(hash)
	if !duplicate && record.ID != "" {
		go state.finishImport(record, track)
	}
	return record, duplicate
}

func (state *apiState) reserveImport(hash string) (importRecord, bool) {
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
	record := importRecord{ID: uuid, Hash: hash, Status: "queued", CreatedAt: time.Now().UTC()}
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
	record.Matches = seattle.match(track)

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
			for _, area := range seattle.streets[id].NeighborhoodIDs {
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
	if err := writeSnapshot(state.path, next); err != nil {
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

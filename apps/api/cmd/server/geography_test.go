package main

import "testing"

func TestWalkingEitherSideCreditsSameStreet(t *testing.T) {
	road := &street{
		ID: "main-street", HasSidewalk: true, LengthM: 60,
		Coordinates: []position{{-122.33, 47.60}, {-122.3292, 47.60}},
		bounds:      bounds{-122.33, 47.60, -122.3292, 47.60},
	}
	data := geography{grid: make(map[gridCell][]*street)}
	data.index(road)
	for _, latitude := range []float64{47.60008, 47.59992} {
		covered := data.match([][]position{{{-122.33, latitude}, {-122.3292, latitude}}})
		if len(covered) != 1 || road.feature(covered[road.ID]).Properties.Status != "completed" {
			t.Fatalf("walking at latitude %f gave coverage %v", latitude, covered)
		}
	}
}

func TestUpgradeCoverageKeepsCompatibleSegments(t *testing.T) {
	data := geography{
		Revisions: Revisions{RoadDataRevision: "new"}, AncestorRoadDataRevisions: []string{"old", "intermediate"},
		streets: map[string]*street{"unchanged": {}, "changed": {CoverageSinceRevision: 1}},
	}
	snapshot := explorationSnapshot{
		RoadDataRevision: "old",
		Coverage:         map[string][]interval{"unchanged": {{0, 20}}, "changed": {{0, 10}}},
		Imports:          map[string]importRecord{"walk": {Hash: "original", Matches: map[string][]interval{"changed": {{0, 10}}}}},
	}
	if err := data.upgradeCoverage(&snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.RoadDataRevision != "new" || len(snapshot.Coverage) != 1 || coveredLength(snapshot.Coverage["unchanged"]) != 20 {
		t.Fatalf("unexpected migrated coverage: %+v", snapshot)
	}
	if walk := snapshot.Imports["walk"]; walk.Hash != "original" || len(walk.Matches) != 0 {
		t.Fatalf("unexpected migrated activity: %+v", walk)
	}
}

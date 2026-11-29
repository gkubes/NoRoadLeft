package main

import "testing"

func TestWalkingEitherSideCreditsSameStreet(t *testing.T) {
	road := &street{
		ID: "main-street", HasSidewalk: true, LengthM: 60,
		Coordinates: []position{{-122.33, 47.60}, {-122.3292, 47.60}},
		bounds:      bounds{-122.33, 47.60, -122.3292, 47.60},
	}
	data := geography{grid: make(map[gridCell][]*street), longitudeScale: 75000, roadBounds: road.bounds}
	catalog := cityCatalog{cities: []*geography{&data}}
	data.index(road)
	for _, latitude := range []float64{47.60008, 47.59992} {
		covered := catalog.match([][]position{{{-122.33, latitude}, {-122.3292, latitude}}})
		if len(covered) != 1 || road.feature(covered[road.ID]).Properties.Status != "completed" {
			t.Fatalf("walking at latitude %f gave coverage %v", latitude, covered)
		}
	}
}

func TestUpgradeCoverageKeepsCompatibleSegments(t *testing.T) {
	data := geography{
		City: City{ID: "city"}, Revisions: Revisions{RoadDataRevision: "new"}, AncestorRoadDataRevisions: []string{"old", "intermediate"},
		streets: map[string]*street{"unchanged": {}, "changed": {CoverageSinceRevision: 1}},
	}
	other := geography{City: City{ID: "other"}, Revisions: Revisions{RoadDataRevision: "current"}, streets: map[string]*street{"other-road": {CoverageSinceRevision: 2}}}
	snapshot := explorationSnapshot{
		RoadDataRevisions: map[string]string{"city": "old", "other": "current"},
		Coverage:          map[string][]interval{"unchanged": {{0, 20}}, "changed": {{0, 10}}, "other-road": {{0, 15}}},
		Imports:           map[string]importRecord{"walk": {Hash: "original", Matches: map[string][]interval{"changed": {{0, 10}}}}},
	}
	catalog := cityCatalog{cities: []*geography{&data, &other}, roadCities: map[string]*geography{"unchanged": &data, "changed": &data, "other-road": &other}}
	if err := catalog.upgradeCoverage(&snapshot); err != nil {
		t.Fatal(err)
	}
	if snapshot.RoadDataRevisions["city"] != "new" || len(snapshot.Coverage) != 2 || coveredLength(snapshot.Coverage["unchanged"]) != 20 || coveredLength(snapshot.Coverage["other-road"]) != 15 {
		t.Fatalf("unexpected migrated coverage: %+v", snapshot)
	}
	if walk := snapshot.Imports["walk"]; walk.Hash != "original" || len(walk.Matches) != 0 {
		t.Fatalf("unexpected migrated activity: %+v", walk)
	}
}

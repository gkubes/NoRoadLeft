package main

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/qedus/osmpbf/OSMPBF"
	"google.golang.org/protobuf/proto"
)

func TestRefreshPublishesAtomically(t *testing.T) {
	root := t.TempDir()
	boundaries := filepath.Join(root, "boundaries.json")
	roads := filepath.Join(root, "roads.pbf")
	config := filepath.Join(root, "config.json")
	output := filepath.Join(root, "output")
	baselines := filepath.Join(root, "baselines")
	writeTestFile(t, boundaries, []byte(`{
		"type":"FeatureCollection",
		"features":[{"type":"Feature","properties":{"id":"district","name":"Example"},
			"geometry":{"type":"Polygon","coordinates":[[[0,-1],[1,-1],[1,1],[0,1],[0,-1]]]}}]
	}`))
	writeTestFile(t, roads, testPBF(t))
	areas := []areaConfig{
		{Slug: "test-city-display", Snapshot: "test-city.json.gz", BoundaryURL: "file://" + boundaries, RoadURL: "file://" + roads,
			BoundaryIDProperty: "id", BoundaryNameProperty: "name"},
	}
	configuration, err := json.Marshal(areas)
	if err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, config, configuration)

	if err := refreshAreas(config, output, baselines); err != nil {
		t.Fatal(err)
	}
	candidate := filepath.Join(output, "test-city.json.gz")
	data, err := readSnapshot(candidate)
	if err != nil {
		t.Fatal(err)
	}
	if len(data.Roads) != 1 {
		t.Fatalf("got %d roads, want 1", len(data.Roads))
	}
	road := data.Roads[0]
	want := []coordinate{{0, 0}, {.5, 0}, {1, 0}}
	if !road.HasSidewalk || !slices.Equal(road.Coordinates, want) || len(road.NeighborhoodIDs) != 1 {
		t.Fatalf("unexpected clipped road: %+v", road)
	}
	before, err := os.Stat(candidate)
	if err != nil {
		t.Fatal(err)
	}
	// The scheduled and on-change jobs can target the same snapshot at once.
	results := make(chan error, 2)
	for range 2 {
		go func() { results <- refreshAreas(config, output, baselines) }()
	}
	for range 2 {
		if err := <-results; err != nil {
			t.Fatal(err)
		}
	}
	unchanged, err := os.Stat(candidate)
	if err != nil || !os.SameFile(before, unchanged) {
		t.Fatalf("unchanged revision replaced the candidate: %v", err)
	}
	writeTestFile(t, roads, []byte("invalid PBF"))
	if err := refreshAreas(config, output, baselines); err == nil {
		t.Fatal("invalid extract should fail")
	}
	after, err := os.Stat(candidate)
	if err != nil || !os.SameFile(before, after) {
		t.Fatalf("failed refresh replaced the candidate: %v", err)
	}
}

func TestCarryForwardCoverage(t *testing.T) {
	previousIndex := 0
	a, b := coordinate{0, 0}, coordinate{1, 0}
	previous := dataset{
		RoadDataRevision: "previous", AncestorRoadDataRevisions: []string{"first"},
		Roads: []*roadSegment{{ID: "unchanged", LengthM: 10, Coordinates: []coordinate{a, b}, CoverageSinceRevision: &previousIndex}},
	}
	current := dataset{Roads: []*roadSegment{
		{ID: "unchanged", LengthM: 10, Coordinates: []coordinate{a, b}},
		{ID: "new", LengthM: 15, Coordinates: []coordinate{a, b}},
	}}
	current.carryForwardCoverage(previous)
	if !slices.Equal(current.AncestorRoadDataRevisions, []string{"first", "previous"}) ||
		*current.Roads[0].CoverageSinceRevision != 0 || *current.Roads[1].CoverageSinceRevision != 2 {
		t.Fatalf("unexpected lineage: %v", current)
	}
}

func TestWalkingEligibility(t *testing.T) {
	for _, test := range []struct {
		tags                       map[string]string
		included, legacy, sidewalk bool
	}{
		{map[string]string{"highway": "residential", "sidewalk:right": "separate", "foot": "use_sidepath"}, true, true, true},
		{map[string]string{"highway": "residential", "sidewalk": "left", "sidewalk:left": "no"}, true, true, false},
		{map[string]string{"highway": "footway", "footway": "sidewalk"}, false, false, false},
		{map[string]string{"highway": "motorway_link", "sidewalk": "both"}, false, false, true},
		{map[string]string{"highway": "path", "access": "private"}, false, false, false},
		{map[string]string{"highway": "path"}, true, false, false},
	} {
		if eligible(test.tags) != test.included || legacyEligible(test.tags) != test.legacy || hasSidewalk(test.tags) != test.sidewalk {
			t.Errorf("unexpected eligibility for %v", test.tags)
		}
	}
}

func writeTestFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
}

func testPBF(t *testing.T) []byte {
	t.Helper()
	var output bytes.Buffer
	writeBlock := func(kind string, message proto.Message) {
		t.Helper()
		data, err := proto.Marshal(message)
		if err != nil {
			t.Fatal(err)
		}
		blob, err := proto.Marshal(&OSMPBF.Blob{Data: &OSMPBF.Blob_Raw{Raw: data}})
		if err != nil {
			t.Fatal(err)
		}
		header, err := proto.Marshal(&OSMPBF.BlobHeader{Type: proto.String(kind), Datasize: proto.Int32(int32(len(blob)))})
		if err != nil {
			t.Fatal(err)
		}
		if err := binary.Write(&output, binary.BigEndian, uint32(len(header))); err != nil {
			t.Fatal(err)
		}
		output.Write(header)
		output.Write(blob)
	}
	writeBlock("OSMHeader", &OSMPBF.HeaderBlock{RequiredFeatures: []string{"OsmSchema-V0.6"}})
	writeBlock("OSMData", &OSMPBF.PrimitiveBlock{
		Stringtable: &OSMPBF.StringTable{S: []string{"", "highway", "residential", "sidewalk", "right"}},
		Primitivegroup: []*OSMPBF.PrimitiveGroup{
			{Nodes: []*OSMPBF.Node{
				{Id: proto.Int64(1), Lon: proto.Int64(-5_000_000), Lat: proto.Int64(0)},
				{Id: proto.Int64(2), Lon: proto.Int64(5_000_000), Lat: proto.Int64(0)},
				{Id: proto.Int64(3), Lon: proto.Int64(15_000_000), Lat: proto.Int64(0)},
			}},
			{Ways: []*OSMPBF.Way{{Id: proto.Int64(4), Keys: []uint32{1, 3}, Vals: []uint32{2, 4}, Refs: []int64{1, 1, 1}}}},
		},
	})
	return output.Bytes()
}

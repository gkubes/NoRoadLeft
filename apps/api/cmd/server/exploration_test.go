package main

import (
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const capitolHillPath = "/api/v1/neighborhoods/018f72ee-4d7a-7000-8000-000000000053"
const capitolHillTrack = `<gpx><trk><trkseg>
<trkpt lat="47.6197" lon="-122.31692"><time>2026-11-21T14:30:00Z</time></trkpt>
<trkpt lat="47.6194" lon="-122.31692"><time>2026-11-21T14:30:25Z</time></trkpt>
<trkpt lat="47.6191" lon="-122.31691"><time>2026-11-21T14:30:50Z</time></trkpt>
</trkseg></trk></gpx>`

func decodeResponse[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d: %s", response.Code, response.Body.String())
	}
	if err := json.Unmarshal(response.Body.Bytes(), &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSeattleNeighborhoodsHaveRoadsAndVersionedBoundaries(t *testing.T) {
	server := testServer(t)
	response := v1Request(t, server, http.MethodGet, "/api/v1/cities/"+seattleID+"/neighborhoods", nil, "")
	list := decodeResponse[featureCollection[neighborhoodFeature]](t, response)
	if len(list.Features) != 53 || list.RoadDataRevision == "" || list.BoundaryDataRevision == "" {
		t.Fatalf("unexpected Seattle snapshot: %d areas, revisions %+v", len(list.Features), list.Revisions)
	}
	ids := map[string]bool{}
	for _, area := range list.Features {
		if ids[area.ID] || len(area.Geometry.Coordinates) == 0 || area.Properties.TotalEligibleLengthM <= 0 {
			t.Fatalf("invalid neighborhood %s", area.Properties.Name)
		}
		if area.Properties.CompletionPercent != 0 {
			t.Fatalf("new account has nonzero progress in %s", area.Properties.Name)
		}
		ids[area.ID] = true
	}
}

func TestRoadsPaginateFilterAndValidateCache(t *testing.T) {
	server := testServer(t)
	path := capitolHillPath + "/roads?limit=1"
	response := v1Request(t, server, http.MethodGet, path, nil, "")
	first := decodeResponse[featureCollection[roadFeature]](t, response)
	second := decodeResponse[featureCollection[roadFeature]](t,
		v1Request(t, server, http.MethodGet, path+"&cursor="+first.NextCursor, nil, ""))
	if len(first.Features) != 1 || len(second.Features) != 1 || first.Features[0].ID == second.Features[0].ID {
		t.Fatal("road pages must be ordered and disjoint")
	}
	filtered := decodeResponse[featureCollection[roadFeature]](t,
		v1Request(t, server, http.MethodGet, path+"&status=completed&status=partial", nil, ""))
	if len(filtered.Features) != 0 {
		t.Fatal("a fresh account should have no explored streets")
	}
	outside := decodeResponse[featureCollection[roadFeature]](t, v1Request(t, server, http.MethodGet,
		path+"&bbox=-180,-90,-170,-80", nil, ""))
	if len(outside.Features) != 0 {
		t.Fatal("an unrelated viewport should be empty")
	}
	for _, suffix := range []string{
		"&status=other", "&status=partial&status=partial&status=partial&status=partial",
		"&bbox=-122.2,47.7,-122.4,47.5", "&bbox=-181,-90,-170,-80",
		"&bbox=invalid", "&cursor=invalid", "&cursor=00000000-0000-4000-8000-000000000000",
	} {
		bad := v1Request(t, server, http.MethodGet, path+suffix, nil, "")
		if bad.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d, want 422: %s", suffix, bad.Code, bad.Body.String())
		}
	}
	for _, limit := range []string{"0", "5001"} {
		bad := v1Request(t, server, http.MethodGet, capitolHillPath+"/roads?limit="+limit, nil, "")
		if bad.Code != http.StatusUnprocessableEntity {
			t.Errorf("limit=%s yielded %d", limit, bad.Code)
		}
	}

	request := httptest.NewRequest(http.MethodGet, path, nil)
	request.Header.Set("Authorization", "Bearer test-token")
	request.Header.Set("If-None-Match", response.Header().Get("ETag"))
	notModified := httptest.NewRecorder()
	server.ServeHTTP(notModified, request)
	if notModified.Code != http.StatusNotModified || notModified.Body.Len() != 0 ||
		notModified.Header().Get("ETag") == "" {
		t.Fatalf("invalid cache validation: %d %s", notModified.Code, notModified.Body.String())
	}
}

func TestWalkUpdatesLengthWeightedProgressAndSurvivesRestart(t *testing.T) {
	path := filepath.Join(t.TempDir(), "progress.json")
	state, err := loadExploration(path)
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(testUserExploration(state), staticBearer("test-token"))
	view := func(server http.Handler) neighborhoodProperties {
		response := v1Request(t, server, http.MethodGet, capitolHillPath, nil, "")
		return decodeResponse[struct {
			Feature neighborhoodFeature
		}](t, response).Feature.Properties
	}
	before := view(server)
	roadsPath := capitolHillPath + "/roads"
	oldETag := v1Request(t, server, http.MethodGet, roadsPath, nil, "").Header().Get("ETag")
	track, hash, err := parseTrack([]byte(capitolHillTrack))
	if err != nil {
		t.Fatal(err)
	}
	response := uploadGPX(t, server, capitolHillTrack)
	if response.Code != http.StatusAccepted {
		t.Fatalf("upload = %d: %s", response.Code, response.Body.String())
	}
	var upload importResponse
	if err := json.Unmarshal(response.Body.Bytes(), &upload.Body); err != nil {
		t.Fatal(err)
	}
	completed := waitForImport(t, state, upload.Body.ID)
	after := view(server)
	if completed.NewlyExploredM <= 0 || after.ExploredLengthM <= 0 ||
		after.TotalEligibleLengthM != before.TotalEligibleLengthM ||
		math.Abs(after.CompletionPercent-100*after.ExploredLengthM/after.TotalEligibleLengthM) > 1e-9 {
		t.Fatalf("progress not updated by accepted coverage: before %+v, after %+v", before, after)
	}
	newETag := v1Request(t, server, http.MethodGet, roadsPath, nil, "").Header().Get("ETag")
	if oldETag == "" || oldETag == newETag {
		t.Fatal("progress updates must change the roads cache validator")
	}
	reloaded, err := loadExploration(path)
	if err != nil {
		t.Fatal(err)
	}
	if result := view(newServer(testUserExploration(reloaded), staticBearer("test-token"))); result != after {
		t.Fatalf("progress changed after restart: %+v", result)
	}
	if duplicateRecord, duplicate := reloaded.beginImport(hash, track); !duplicate || duplicateRecord.ID != completed.ID {
		t.Fatal("duplicate detection did not survive restart")
	}
	for _, points := range track {
		points[0], points[len(points)-1] = points[len(points)-1], points[0]
	}
	reverse, _ := reloaded.beginImport("reverse", track)
	if newLength := waitForImport(t, reloaded, reverse.ID).NewlyExploredM; newLength > 1e-8 {
		t.Fatalf("overlapping reversed walk awarded %.3f extra meters", newLength)
	}
}

func waitForImport(t *testing.T, state *apiState, id string) importRecord {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if record, _ := state.getImport(id); record.Status == "completed" || record.Status == "failed" {
			if record.Status == "failed" {
				t.Fatal("persisting the import failed")
			}
			return record
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("import did not finish")
	return importRecord{}
}

func TestGPXValidationAndNormalizedHash(t *testing.T) {
	_, hash, err := parseTrack([]byte(capitolHillTrack))
	if err != nil {
		t.Fatal(err)
	}
	_, formatted, err := parseTrack([]byte(strings.ReplaceAll(capitolHillTrack, "-122.31692", "-122.3169200")))
	if err != nil || hash != formatted {
		t.Fatal("formatting must not change the normalized hash")
	}
	for _, bad := range []string{
		"<gpx/>",
		"<!DOCTYPE gpx>" + capitolHillTrack,
		capitolHillTrack + "<gpx/>",
		strings.Replace(capitolHillTrack, "47.6197", "NaN", 1),
		strings.Replace(capitolHillTrack, "47.6197", "91", 1),
		strings.Replace(capitolHillTrack, "14:30:25Z", "14:30:bad", 1),
		strings.Replace(capitolHillTrack, "14:30:25Z", "14:29:25Z", 1),
	} {
		if _, _, err := parseTrack([]byte(bad)); err == nil {
			t.Errorf("accepted invalid GPX: %s", bad)
		}
	}
}

func TestMatcherRejectsAmbiguousParallelStreets(t *testing.T) {
	makeRoad := func(id string, y float64) *street {
		west, east := -122.33, -122.328
		return &street{ID: id, Coordinates: []position{{west, y}, {east, y}}, LengthM: 150,
			bounds: bounds{west, y, east, y}}
	}
	upper, lower := makeRoad("upper", 47.6001), makeRoad("lower", 47.5999)
	geo := geography{grid: map[gridCell][]*street{}}
	geo.index(upper)
	geo.index(lower)
	if road, _ := geo.matchPair(position{-122.3298, 47.6}, position{-122.3293, 47.6}); road != nil {
		t.Fatalf("credited ambiguous samples to %s", road.ID)
	}
	if road, _ := geo.matchPair(position{-122.3298, 47.6001}, position{-122.3293, 47.6001}); road != upper {
		t.Fatal("failed to match clear travel along the upper street")
	}
}

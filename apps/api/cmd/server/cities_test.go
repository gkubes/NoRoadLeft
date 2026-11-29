package main

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/fstest"
)

func TestCityDatasetsScopeMapDataAndMatchUploadsByCoordinates(t *testing.T) {
	const apiPath = "/api/v1"
	assets := fstest.MapFS{}
	configs := make([]cityDataset, 0, 2)
	for i, origin := range []position{{-122, 47}, {18, -34}} {
		id := func(kind int) string { return fmt.Sprintf("018f72ee-4d7a-7000-8000-%012d", 10*i+kind) }
		config := cityDataset{
			City:           City{ID: id(1), Slug: fmt.Sprintf("city-%d", i), Name: fmt.Sprintf("City %d", i), CountryCode: "US"},
			BoundarySource: fmt.Sprintf("city_%d_boundaries", i),
			Snapshot:       fmt.Sprintf("city-%d.json.gz", i),
		}
		configs = append(configs, config)
		x, y := origin[0], origin[1]
		snapshot := geography{
			Revisions: Revisions{RoadDataRevision: config.Slug + "-roads", BoundaryDataRevision: config.Slug + "-boundaries"},
			Neighborhoods: []area{{ID: id(2), Name: config.Name + " Neighborhood",
				Coordinates: [][][]position{{{{x - .01, y - .01}, {x + .01, y - .01}, {x + .01, y + .01}, {x - .01, y + .01}, {x - .01, y - .01}}}}}},
			Roads: []street{{ID: id(3), Name: config.Name + " Road", Coordinates: []position{{x, y}, {x + .0005, y}},
				LengthM: 40, NeighborhoodIDs: []string{id(2)}}},
		}
		var compressed bytes.Buffer
		writer := gzip.NewWriter(&compressed)
		if err := json.NewEncoder(writer).Encode(snapshot); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		assets["assets/"+config.Snapshot] = &fstest.MapFile{Data: compressed.Bytes()}
	}
	pending := cityDataset{
		City:           City{ID: "018f72ee-4d7a-7000-8000-000000000021", Slug: "pending-city", Name: "Pending City", CountryCode: "US"},
		BoundarySource: "pending_boundaries",
		Snapshot:       "pending-city.json.gz",
	}
	manifest, err := json.Marshal(append(configs, pending))
	if err != nil {
		t.Fatal(err)
	}
	assets["assets/cities.json"] = &fstest.MapFile{Data: manifest}
	cities, err := loadCities(assets)
	if err != nil {
		t.Fatal(err)
	}

	store := newUserExploration(newTestExplorationStorage())
	store.cities = cities
	state, err := store.forUser(testUser)
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(store, verifyTestBearer)
	get := func(path string) *httptest.ResponseRecorder {
		return v1Request(t, server, http.MethodGet, apiPath+path, nil, "")
	}

	list := decodeResponse[struct{ Items []City }](t, get("/cities"))
	if len(list.Items) != len(configs) {
		t.Fatalf("cities = %+v", list.Items)
	}
	for i, city := range cities.cities {
		if list.Items[i] != city.City || list.Items[i].NeighborhoodCount != 1 {
			t.Fatalf("catalog entry = %+v", list.Items[i])
		}
		detail := decodeResponse[struct {
			City
			Bounds bounds
			Revisions
		}](t, get("/cities/"+city.ID))
		if detail.City != city.City || detail.Bounds != city.bounds || detail.Revisions != city.Revisions {
			t.Fatalf("city detail = %+v", detail)
		}
	}

	submit := func(segments string) importRecord {
		response := uploadGPX(t, server, "<gpx><trk>"+segments+"</trk></gpx>")
		if response.Code != http.StatusAccepted {
			t.Fatalf("upload = %d: %s", response.Code, response.Body)
		}
		var receipt struct{ ID string }
		if err := json.Unmarshal(response.Body.Bytes(), &receipt); err != nil {
			t.Fatal(err)
		}
		record := waitForImport(t, state, receipt.ID)
		if record.Status != "completed" {
			t.Fatalf("import status = %s", record.Status)
		}
		return record
	}
	outside := submit(`<trkseg><trkpt lon="0" lat="0"/><trkpt lon="0.0005" lat="0"/></trkseg>`)
	empty := decodeResponse[activityRoadCollection](t, get("/activities/"+outside.ID+"/matched-roads"))
	if outside.MatchedLengthM != 0 || outside.NewlyExploredM != 0 || empty.Features == nil || len(empty.Features) != 0 ||
		empty.CityRevisions == nil || len(empty.CityRevisions) != 0 {
		t.Fatalf("outside upload = %+v, roads = %+v", outside, empty)
	}

	walk := submit(`<trkseg><trkpt lon="-122" lat="47"/><trkpt lon="-121.9995" lat="47"/></trkseg>
		<trkseg><trkpt lon="18" lat="-34"/><trkpt lon="18.0005" lat="-34"/></trkseg>`)
	restarted := newUserExploration(store.storage)
	restarted.cities = cities
	server = newServer(restarted, verifyTestBearer)
	matched := decodeResponse[activityRoadCollection](t, get("/activities/"+walk.ID+"/matched-roads"))
	if len(matched.Features) != 2 || len(matched.CityRevisions) != 2 || walk.NewlyExploredM < 79 || walk.NewlyExploredM > 80.01 {
		t.Fatalf("walk = %+v, roads = %+v", walk, matched)
	}
	for i, city := range cities.cities {
		neighborhoodID := city.Neighborhoods[0].ID
		neighborhoodPath := "/neighborhoods/" + neighborhoodID
		neighborhoods := decodeResponse[featureCollection[neighborhoodFeature]](t, get("/cities/"+city.ID+"/neighborhoods"))
		neighborhood := decodeResponse[struct {
			Feature neighborhoodFeature
			Revisions
		}](t, get(neighborhoodPath))
		roads := decodeResponse[featureCollection[roadFeature]](t, get(neighborhoodPath+"/roads"))
		if neighborhoods.Revisions != city.Revisions || len(neighborhoods.Features) != 1 || neighborhoods.Features[0].ID != neighborhoodID ||
			neighborhood.Revisions != city.Revisions || neighborhood.Feature.Properties.BoundarySource != configs[i].BoundarySource ||
			neighborhood.Feature.Properties.ExploredLengthM < 39 || roads.Revisions != city.Revisions || len(roads.Features) != 1 ||
			roads.Features[0].ID != city.Roads[0].ID || roads.Features[0].Properties.Status != "completed" ||
			matched.CityRevisions[city.ID] != city.Revisions || matched.Features[i].ID != city.Roads[0].ID {
			t.Fatalf("wrong data for %s: %+v, %+v, %+v", city.Slug, neighborhoods, neighborhood, roads)
		}
	}
}

package main

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

const (
	seattleID        = "018f72ee-4d7a-7000-8000-000000000001"
	capitolHillID    = "018f72ee-4d7a-7000-8000-000000000053"
	roadRevision     = "osm-2026-08-22-eligibility-v1"
	boundaryRevision = "seattle-cra-2026-08-22"
)

type apiState struct {
	mu      sync.Mutex
	imports map[string]importRecord
	hashes  map[string]string
}
type importRecord struct {
	ID, Hash  string
	CreatedAt time.Time
}

type city struct {
	ID                string `json:"id" format:"uuid" example:"018f72ee-4d7a-7000-8000-000000000001"`
	Slug              string `json:"slug" example:"seattle-wa"`
	Name              string `json:"name" example:"Seattle"`
	Region            string `json:"region" example:"WA"`
	CountryCode       string `json:"countryCode" pattern:"^[A-Z]{2}$" example:"US"`
	NeighborhoodCount int    `json:"neighborhoodCount" minimum:"1" example:"53"`
}
type revisions struct {
	RoadDataRevision     string `json:"roadDataRevision" example:"osm-2026-08-22-eligibility-v1"`
	BoundaryDataRevision string `json:"boundaryDataRevision" example:"seattle-cra-2026-08-22"`
}
type geometry struct {
	Type        string `json:"type" enum:"MultiPolygon,LineString"`
	Coordinates any    `json:"coordinates"`
}
type feature struct {
	Type       string   `json:"type" enum:"Feature"`
	ID         string   `json:"id" format:"uuid"`
	Geometry   geometry `json:"geometry"`
	Properties any      `json:"properties"`
}
type featureCollection struct {
	Type                 string    `json:"type" enum:"FeatureCollection"`
	Features             []feature `json:"features"`
	RoadDataRevision     string    `json:"roadDataRevision,omitempty"`
	BoundaryDataRevision string    `json:"boundaryDataRevision,omitempty"`
	NextCursor           string    `json:"nextCursor,omitempty"`
}
type progress struct {
	CompletionPercent    float64 `json:"completionPercent" minimum:"0" maximum:"100"`
	ExploredLengthM      float64 `json:"exploredLengthM" minimum:"0"`
	TotalEligibleLengthM float64 `json:"totalEligibleLengthM" minimum:"0"`
}
type neighborhoodProperties struct {
	Name           string `json:"name"`
	BoundarySource string `json:"boundarySource" enum:"seattle_cra"`
	progress
}
type roadProperties struct {
	RoadSegmentID   string  `json:"roadSegmentId" format:"uuid"`
	Name            string  `json:"name"`
	Class           string  `json:"class"`
	LengthM         float64 `json:"lengthM" minimum:"0"`
	Status          string  `json:"status" enum:"unvisited,partial,completed"`
	CoveredLengthM  float64 `json:"coveredLengthM" minimum:"0"`
	CoveragePercent float64 `json:"coveragePercent" minimum:"0" maximum:"100"`
}

type listCitiesResponse struct {
	Body struct {
		Items []city `json:"items" minItems:"1"`
	}
}
type getCityInput struct {
	CityID string `path:"cityId" format:"uuid" doc:"Opaque city identifier" example:"018f72ee-4d7a-7000-8000-000000000001"`
}
type getCityResponse struct {
	Body struct {
		city
		Bounds [4]float64 `json:"bounds"`
		revisions
	}
}
type neighborhoodsInput struct {
	CityID string `path:"cityId" format:"uuid"`
	BBox   string `query:"bbox,omitempty" pattern:"^-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?$" doc:"minLon,minLat,maxLon,maxLat" example:"-122.4,47.5,-122.2,47.7"`
}
type neighborhoodInput struct {
	NeighborhoodID string `path:"neighborhoodId" format:"uuid" example:"018f72ee-4d7a-7000-8000-000000000053"`
}
type roadsInput struct {
	NeighborhoodID string   `path:"neighborhoodId" format:"uuid"`
	BBox           string   `query:"bbox,omitempty" pattern:"^-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?$"`
	Status         []string `query:"status,omitempty" enum:"unvisited,partial,completed"`
	Limit          int      `query:"limit,omitempty" default:"2000" minimum:"1" maximum:"5000"`
	Cursor         string   `query:"cursor,omitempty" minLength:"1" maxLength:"512"`
	IfNoneMatch    string   `header:"If-None-Match,omitempty" maxLength:"256"`
}
type roadsResponse struct {
	ETag string `header:"ETag"`
	Body featureCollection
}
type importInput struct {
	IdempotencyKey string `header:"Idempotency-Key,omitempty" minLength:"1" maxLength:"255"`
	RawBody        huma.MultipartFormFiles[struct {
		File huma.FormFile `form:"file" contentType:"application/gpx+xml,application/xml,text/xml" required:"true" doc:"GPX activity file"`
	}]
}
type importResponse struct {
	Status int `json:"-"`
	Body   struct {
		ID        string    `json:"id" format:"uuid"`
		Status    string    `json:"status" enum:"queued"`
		Duplicate bool      `json:"duplicate"`
		CreatedAt time.Time `json:"createdAt" format:"date-time"`
	}
}
type importStatusInput struct {
	ImportID string `path:"importId" format:"uuid"`
}
type importStatusResponse struct {
	Body struct {
		ID        string    `json:"id" format:"uuid"`
		Status    string    `json:"status" enum:"queued,processing,completed,failed"`
		CreatedAt time.Time `json:"createdAt" format:"date-time"`
	}
}
type activityInput struct {
	ActivityID string `path:"activityId" format:"uuid"`
}
type activityResponse struct {
	Body struct {
		ID                    string   `json:"id" format:"uuid"`
		ImportID              string   `json:"importId" format:"uuid"`
		Status                string   `json:"status" enum:"queued,processing,completed,failed"`
		MatchedLengthM        float64  `json:"matchedLengthM" minimum:"0"`
		NewlyExploredLengthM  float64  `json:"newlyExploredLengthM" minimum:"0"`
		AffectedNeighborhoods []string `json:"affectedNeighborhoodIds"`
	}
}

func sampleNeighborhood() feature {
	return feature{Type: "Feature", ID: capitolHillID, Geometry: geometry{Type: "MultiPolygon", Coordinates: []any{}}, Properties: neighborhoodProperties{Name: "Capitol Hill", BoundarySource: "seattle_cra", progress: progress{TotalEligibleLengthM: 40695.2}}}
}
func sampleRoad() feature {
	return feature{Type: "Feature", ID: "018f72ee-4d7a-7000-8000-000000000101", Geometry: geometry{Type: "LineString", Coordinates: [][]float64{{-122.320, 47.615}, {-122.319, 47.616}}}, Properties: roadProperties{RoadSegmentID: "018f72ee-4d7a-7000-8000-000000000101", Name: "Pike Street", Class: "residential", LengthM: 150, Status: "unvisited", CoveredLengthM: 0, CoveragePercent: 0}}
}
func requireBearer(api huma.API) func(huma.Context, func(huma.Context)) {
	return func(ctx huma.Context, next func(huma.Context)) {
		if !strings.HasPrefix(ctx.Header("Authorization"), "Bearer ") || len(strings.TrimPrefix(ctx.Header("Authorization"), "Bearer ")) == 0 {
			huma.WriteErr(api, ctx, http.StatusUnauthorized, "Bearer authentication is required")
			return
		}
		next(ctx)
	}
}
func notFoundID(id, want string) error {
	if id != want {
		return huma.Error404NotFound("resource not found")
	}
	return nil
}
func registerV1(api huma.API) {
	api.OpenAPI().Components.SecuritySchemes = map[string]*huma.SecurityScheme{"bearerAuth": {Type: "http", Scheme: "bearer", BearerFormat: "JWT", Description: "Bearer token for the current user."}}
	secure := func(op huma.Operation) huma.Operation {
		op.Security = []map[string][]string{{"bearerAuth": {}}}
		op.Middlewares = huma.Middlewares{requireBearer(api)}
		return op
	}
	huma.Register(api, secure(huma.Operation{OperationID: "list-cities", Method: http.MethodGet, Path: "/api/v1/cities", Summary: "List supported cities", Tags: []string{"cities"}}), func(context.Context, *struct{}) (*listCitiesResponse, error) {
		var out listCitiesResponse
		out.Body.Items = []city{{ID: seattleID, Slug: "seattle-wa", Name: "Seattle", Region: "WA", CountryCode: "US", NeighborhoodCount: 53}}
		return &out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-city", Method: http.MethodGet, Path: "/api/v1/cities/{cityId}", Summary: "Get city metadata", Tags: []string{"cities"}}), func(_ context.Context, in *getCityInput) (*getCityResponse, error) {
		if err := notFoundID(in.CityID, seattleID); err != nil {
			return nil, err
		}
		var out getCityResponse
		out.Body.city = city{ID: seattleID, Slug: "seattle-wa", Name: "Seattle", Region: "WA", CountryCode: "US", NeighborhoodCount: 53}
		out.Body.Bounds = [4]float64{-122.436, 47.495, -122.235, 47.734}
		out.Body.revisions = revisions{roadRevision, boundaryRevision}
		return &out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "list-city-neighborhoods", Method: http.MethodGet, Path: "/api/v1/cities/{cityId}/neighborhoods", Summary: "List neighborhood boundaries and progress", Tags: []string{"neighborhoods"}}), func(_ context.Context, in *neighborhoodsInput) (*struct{ Body featureCollection }, error) {
		if err := notFoundID(in.CityID, seattleID); err != nil {
			return nil, err
		}
		return &struct{ Body featureCollection }{Body: featureCollection{Type: "FeatureCollection", Features: []feature{sampleNeighborhood()}, BoundaryDataRevision: boundaryRevision, RoadDataRevision: roadRevision}}, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-neighborhood", Method: http.MethodGet, Path: "/api/v1/neighborhoods/{neighborhoodId}", Summary: "Get a neighborhood boundary and progress", Tags: []string{"neighborhoods"}}), func(_ context.Context, in *neighborhoodInput) (*struct {
		Body struct {
			Feature feature `json:"feature"`
			revisions
		}
	}, error) {
		if err := notFoundID(in.NeighborhoodID, capitolHillID); err != nil {
			return nil, err
		}
		out := &struct {
			Body struct {
				Feature feature `json:"feature"`
				revisions
			}
		}{}
		out.Body.Feature = sampleNeighborhood()
		out.Body.revisions = revisions{roadRevision, boundaryRevision}
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "list-neighborhood-roads", Method: http.MethodGet, Path: "/api/v1/neighborhoods/{neighborhoodId}/roads", Summary: "List road segments and exploration state", Tags: []string{"roads"}}), func(_ context.Context, in *roadsInput) (*roadsResponse, error) {
		if err := notFoundID(in.NeighborhoodID, capitolHillID); err != nil {
			return nil, err
		}
		etag := fmt.Sprintf("\"%s-%s\"", roadRevision, "exploration-0")
		if in.IfNoneMatch == etag {
			return nil, huma.Status304NotModified()
		}
		return &roadsResponse{ETag: etag, Body: featureCollection{Type: "FeatureCollection", Features: []feature{sampleRoad()}, RoadDataRevision: roadRevision}}, nil
	})
	state := &apiState{imports: map[string]importRecord{}, hashes: map[string]string{}}
	huma.Register(api, secure(huma.Operation{OperationID: "create-activity-import", Method: http.MethodPost, Path: "/api/v1/activity-imports", Summary: "Upload a GPX activity", Tags: []string{"activity-imports"}, DefaultStatus: http.StatusAccepted}), func(_ context.Context, in *importInput) (*importResponse, error) {
		file := in.RawBody.Data().File
		if file.Size > 25<<20 {
			return nil, huma.Error422UnprocessableEntity("GPX file exceeds 25 MiB limit")
		}
		data, err := io.ReadAll(io.LimitReader(file, 25<<20+1))
		if err != nil {
			return nil, err
		}
		if len(data) > 25<<20 {
			return nil, huma.Error422UnprocessableEntity("GPX file exceeds 25 MiB limit")
		}
		var root struct{ XMLName xml.Name }
		if err := xml.Unmarshal(data, &root); err != nil || root.XMLName.Local != "gpx" {
			return nil, huma.Error422UnprocessableEntity("file is not a valid GPX document")
		}
		sum := sha256.Sum256(data)
		hash := hex.EncodeToString(sum[:])
		state.mu.Lock()
		defer state.mu.Unlock()
		id, duplicate := state.hashes[hash], false
		if id == "" {
			id = fmt.Sprintf("018f72ee-4d7a-7000-8000-%012x", len(state.imports)+1000)
			state.hashes[hash] = id
			state.imports[id] = importRecord{ID: id, Hash: hash, CreatedAt: time.Now().UTC()}
		} else {
			duplicate = true
		}
		record := state.imports[id]
		out := &importResponse{Status: http.StatusAccepted}
		if duplicate {
			out.Status = http.StatusOK
		}
		out.Body.ID = id
		out.Body.Status = "queued"
		out.Body.Duplicate = duplicate
		out.Body.CreatedAt = record.CreatedAt
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-activity-import", Method: http.MethodGet, Path: "/api/v1/activity-imports/{importId}", Summary: "Get GPX import status", Tags: []string{"activity-imports"}}), func(_ context.Context, in *importStatusInput) (*importStatusResponse, error) {
		state.mu.Lock()
		record, ok := state.imports[in.ImportID]
		state.mu.Unlock()
		if !ok {
			return nil, huma.Error404NotFound("activity import not found")
		}
		out := &importStatusResponse{}
		out.Body.ID = record.ID
		out.Body.Status = "queued"
		out.Body.CreatedAt = record.CreatedAt
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-activity", Method: http.MethodGet, Path: "/api/v1/activities/{activityId}", Summary: "Get activity result", Tags: []string{"activities"}}), func(_ context.Context, in *activityInput) (*activityResponse, error) {
		state.mu.Lock()
		record, ok := state.imports[in.ActivityID]
		state.mu.Unlock()
		if !ok {
			return nil, huma.Error404NotFound("activity not found")
		}
		out := &activityResponse{}
		out.Body.ID = record.ID
		out.Body.ImportID = record.ID
		out.Body.Status = "queued"
		out.Body.AffectedNeighborhoods = []string{}
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-activity-matched-roads", Method: http.MethodGet, Path: "/api/v1/activities/{activityId}/matched-roads", Summary: "Get accepted matched road geometry", Tags: []string{"activities"}}), func(_ context.Context, in *activityInput) (*struct{ Body featureCollection }, error) {
		state.mu.Lock()
		_, ok := state.imports[in.ActivityID]
		state.mu.Unlock()
		if !ok {
			return nil, huma.Error404NotFound("activity not found")
		}
		return &struct{ Body featureCollection }{Body: featureCollection{Type: "FeatureCollection", Features: []feature{}, RoadDataRevision: roadRevision}}, nil
	})
}

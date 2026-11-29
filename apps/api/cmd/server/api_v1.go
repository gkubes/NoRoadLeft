package main

import (
	"context"
	"errors"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humago"
)

const seattleID = "018f72ee-4d7a-7000-8000-000000000001"

type City struct {
	ID                string `json:"id" format:"uuid" example:"018f72ee-4d7a-7000-8000-000000000001"`
	Slug              string `json:"slug" example:"seattle-wa"`
	Name              string `json:"name" example:"Seattle"`
	Region            string `json:"region" example:"WA"`
	CountryCode       string `json:"countryCode" pattern:"^[A-Z]{2}$" example:"US"`
	NeighborhoodCount int    `json:"neighborhoodCount" minimum:"1" example:"53"`
}
type Revisions struct {
	RoadDataRevision     string `json:"roadDataRevision" example:"bbbike-seattle-cd2f63becf6f-walking-v2"`
	BoundaryDataRevision string `json:"boundaryDataRevision" example:"seattle-cra-acs5y10"`
}
type neighborhoodGeometry struct {
	Type        string         `json:"type" enum:"MultiPolygon"`
	Coordinates [][][]position `json:"coordinates"`
}
type roadGeometry struct {
	Type        string     `json:"type" enum:"LineString"`
	Coordinates []position `json:"coordinates"`
}
type neighborhoodFeature struct {
	Type       string                 `json:"type" enum:"Feature"`
	ID         string                 `json:"id" format:"uuid"`
	Geometry   neighborhoodGeometry   `json:"geometry"`
	Properties neighborhoodProperties `json:"properties"`
}
type roadFeature struct {
	Type       string         `json:"type" enum:"Feature"`
	ID         string         `json:"id" format:"uuid"`
	Geometry   roadGeometry   `json:"geometry"`
	Properties roadProperties `json:"properties"`
}
type featureCollection[T any] struct {
	Type     string `json:"type" enum:"FeatureCollection"`
	Features []T    `json:"features" nullable:"false"`
	Revisions
	NextCursor string `json:"nextCursor,omitempty"`
}
type activityRoadCollection struct {
	Type          string               `json:"type" enum:"FeatureCollection"`
	Features      []roadFeature        `json:"features" nullable:"false"`
	CityRevisions map[string]Revisions `json:"cityRevisions" doc:"Current revisions keyed by city ID for the datasets represented in features."`
}

type Progress struct {
	CompletionPercent    float64 `json:"completionPercent" minimum:"0" maximum:"100"`
	ExploredLengthM      float64 `json:"exploredLengthM" minimum:"0"`
	TotalEligibleLengthM float64 `json:"totalEligibleLengthM" minimum:"0"`
}
type neighborhoodProperties struct {
	Name           string `json:"name"`
	BoundarySource string `json:"boundarySource" example:"seattle_cra" doc:"Source identifier for this city’s neighborhood boundaries."`
	Progress
	ProgressWithSharedWalks Progress `json:"progressWithSharedWalks"`
}
type roadProperties struct {
	RoadSegmentID   string  `json:"roadSegmentId" format:"uuid"`
	Name            string  `json:"name"`
	Class           string  `json:"class"`
	HasSidewalk     bool    `json:"hasSidewalk" doc:"Whether OpenStreetMap tags indicate at least one sidewalk along this segment."`
	LengthM         float64 `json:"lengthM" minimum:"0"`
	Status          string  `json:"status" enum:"unvisited,partial,completed"`
	CoveredLengthM  float64 `json:"coveredLengthM" minimum:"0"`
	CoveragePercent float64 `json:"coveragePercent" minimum:"0" maximum:"100"`
}

type listCitiesResponse struct {
	Body struct {
		Items []City `json:"items" nullable:"false" minItems:"1"`
	}
}
type getCityInput struct {
	CityID string `path:"cityId" format:"uuid" doc:"Opaque city identifier" example:"018f72ee-4d7a-7000-8000-000000000001"`
}
type getCityResponse struct {
	Body struct {
		City
		Bounds [4]float64 `json:"bounds"`
		Revisions
	}
}
type neighborhoodsInput struct {
	CityID string `path:"cityId" format:"uuid"`
	BBox   string `query:"bbox" pattern:"^-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?$" maxLength:"128" doc:"minLon,minLat,maxLon,maxLat" example:"-122.4,47.5,-122.2,47.7"`
}
type neighborhoodInput struct {
	NeighborhoodID string `path:"neighborhoodId" format:"uuid" example:"018f72ee-4d7a-7000-8000-000000000053"`
}
type roadsInput struct {
	NeighborhoodID string   `path:"neighborhoodId" format:"uuid"`
	BBox           string   `query:"bbox" maxLength:"128" doc:"minLon,minLat,maxLon,maxLat" pattern:"^-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?,-?\\d+(\\.\\d+)?$"`
	Status         []string `query:"status,explode" nullable:"false" maxItems:"3" enum:"unvisited,partial,completed"`
	Limit          int      `query:"limit,omitempty" default:"2000" minimum:"1" maximum:"5000"`
	Cursor         string   `query:"cursor" format:"uuid" doc:"Continuation token returned by the previous road page"`
	IfNoneMatch    string   `header:"If-None-Match" maxLength:"256"`
}
type roadsResponse struct {
	Status       int
	CacheControl string `header:"Cache-Control"`
	ETag         string `header:"ETag"`
	Body         featureCollection[roadFeature]
}
type importInput struct {
	IdempotencyKey string `header:"Idempotency-Key" minLength:"1" maxLength:"255"`
	RawBody        huma.MultipartFormFiles[struct {
		KeepPrivate bool          `form:"keepPrivate" doc:"Skip automatic and historical sharing for this walk."`
		File        huma.FormFile `form:"file" contentType:"application/gpx+xml,application/xml,text/xml" required:"true" doc:"GPX activity file"`
	}]
}
type importResponse struct {
	Status int `json:"-"`
	Body   struct {
		ID        string    `json:"id" format:"uuid"`
		Status    string    `json:"status" enum:"queued,processing,completed,failed"`
		Duplicate bool      `json:"duplicate"`
		CreatedAt time.Time `json:"createdAt" format:"date-time"`
	}
}
type importStatusInput struct {
	ImportID string `path:"importId" format:"uuid"`
}
type importStatusResponse struct {
	Body struct {
		ID          string    `json:"id" format:"uuid"`
		Status      string    `json:"status" enum:"queued,processing,completed,failed"`
		CreatedAt   time.Time `json:"createdAt" format:"date-time"`
		FailureCode string    `json:"failureCode,omitempty"`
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

const maxGPXBytes = 25 << 20

func limitUpload(api huma.API) func(huma.Context, func(huma.Context)) {
	slot := make(chan struct{}, 1)
	return func(ctx huma.Context, next func(huma.Context)) {
		request, writer := humago.Unwrap(ctx)
		const maxMultipartBytes = maxGPXBytes + (64 << 10)
		if request.ContentLength > maxMultipartBytes {
			huma.WriteErr(api, ctx, http.StatusRequestEntityTooLarge, "GPX file exceeds 25 MiB limit")
			return
		}
		select {
		case slot <- struct{}{}:
			defer func() { <-slot }()
		default:
			ctx.SetHeader("Retry-After", "1")
			ctx.SetHeader("Cache-Control", "no-store")
			huma.WriteErr(api, ctx, http.StatusTooManyRequests, "Another GPX upload is in progress. Try again shortly.")
			return
		}
		request.Body = http.MaxBytesReader(writer, request.Body, maxMultipartBytes)
		// Parse within the bounded buffer so location data stays out of temporary files.
		if err := request.ParseMultipartForm(maxMultipartBytes); err != nil {
			var tooLarge *http.MaxBytesError
			if errors.As(err, &tooLarge) {
				huma.WriteErr(api, ctx, http.StatusRequestEntityTooLarge, "GPX file exceeds 25 MiB limit")
			} else {
				huma.WriteErr(api, ctx, http.StatusUnprocessableEntity, "Expected a multipart GPX upload")
			}
			return
		}
		defer request.MultipartForm.RemoveAll()
		if len(request.MultipartForm.File["file"]) != 1 {
			huma.WriteErr(api, ctx, http.StatusUnprocessableEntity, "Expected exactly one GPX file",
				&huma.ErrorDetail{Location: "body.file", Message: "Provide one file in the file field."})
			return
		}
		next(ctx)
	}
}

func registerV1(api huma.API, store *userExploration, verify bearerVerifier) {
	cities := bundledCities
	if store != nil {
		cities = store.cities
	}
	api.OpenAPI().Components.SecuritySchemes = map[string]*huma.SecurityScheme{"bearerAuth": {Type: "http", Scheme: "bearer", Description: "Google OpenID Connect ID token."},
		"browserSession": {Type: "apiKey", In: "cookie", Name: browserSessionCookie, Description: "Server-issued HTTPS session. Cookie-authenticated writes require X-NoRoadLeft-Request: browser."}}
	limits := &userRateLimits{buckets: make(map[userID]userRequestBucket)}
	limitUser := limits.middleware(api)
	api.OpenAPI().OnAddOperation = append(api.OpenAPI().OnAddOperation, documentRateLimit)
	secure := func(op huma.Operation) huma.Operation {
		op.Security = []map[string][]string{{"bearerAuth": {}}, {"browserSession": {}}}
		op.Errors = append(op.Errors, http.StatusUnauthorized, http.StatusTooManyRequests)
		if op.Method != http.MethodGet && op.Method != http.MethodHead {
			op.Parameters = append(op.Parameters, &huma.Param{
				Name: browserRequestHeader, In: "header", Description: "Required when authenticating with a browser session cookie.",
				Schema: &huma.Schema{Type: "string", Enum: []any{browserRequestValue}},
			})
		}
		if strings.Contains(op.Path, "{") {
			op.Errors = append(op.Errors, http.StatusNotFound)
		}
		op.Middlewares = huma.Middlewares{requireAuthentication(api, verify, store), limitUser}
		if op.OperationID != "delete-account" {
			op.Errors = append(op.Errors, http.StatusForbidden, http.StatusServiceUnavailable)
			op.Middlewares = append(op.Middlewares, func(ctx huma.Context, next func(huma.Context)) {
				user := ctx.Context().Value(authenticatedUserKey{}).(userID)
				if err := store.checkEnrollment(ctx.Context(), user); err != nil {
					huma.WriteErr(api, ctx, err.GetStatus(), err.Error())
					return
				}
				next(ctx)
			})
		}
		if op.OperationID == "create-activity-import" {
			op.Middlewares = append(op.Middlewares, limitUpload(api))
		}
		return op
	}
	registerBrowserSession(api, store, verify, limitUser)
	registerGarmin(api, store, secure)
	registerGarminActivityFiles(api, store)
	registerActivityHistory(api, store, secure)
	registerWalkSharing(api, store, secure)
	huma.Register(api, secure(huma.Operation{
		OperationID: "delete-account", Method: http.MethodDelete, Path: "/api/v1/account",
		Summary: "Unenroll and delete the authenticated account", Tags: []string{"account"},
		Description:   "Immediately unenrolls the authenticated account and queues deletion of saved exploration and activity data. Repeated requests are safe. A minimal account marker prevents future sign-ins from recreating the account.",
		DefaultStatus: http.StatusAccepted, Errors: []int{http.StatusForbidden, http.StatusServiceUnavailable},
	}), func(ctx context.Context, _ *struct{}) (*browserSessionResponse, error) {
		user := ctx.Value(authenticatedUserKey{}).(userID)
		if err := store.requestDeletion(ctx, user); err != nil {
			return nil, err
		}
		return &browserSessionResponse{Cookie: sessionCookie("", -1), Cache: "no-store"}, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "list-cities", Method: http.MethodGet, Path: "/api/v1/cities", Summary: "List supported cities", Tags: []string{"cities"}}), func(context.Context, *struct{}) (*listCitiesResponse, error) {
		var out listCitiesResponse
		out.Body.Items = make([]City, 0, len(cities.cities))
		for _, city := range cities.cities {
			out.Body.Items = append(out.Body.Items, city.City)
		}
		return &out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-city", Method: http.MethodGet, Path: "/api/v1/cities/{cityId}", Summary: "Get city metadata", Tags: []string{"cities"}}), func(_ context.Context, in *getCityInput) (*getCityResponse, error) {
		city := cities.byID[in.CityID]
		if city == nil {
			return nil, huma.Error404NotFound("city not found")
		}
		var out getCityResponse
		out.Body.City = city.City
		out.Body.Bounds = city.bounds
		out.Body.Revisions = city.Revisions
		return &out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "list-city-neighborhoods", Errors: []int{http.StatusInternalServerError}, Method: http.MethodGet, Path: "/api/v1/cities/{cityId}/neighborhoods", Summary: "List neighborhood boundaries and progress", Description: "Bounding box coordinates must be ordered and within WGS84 bounds.", Tags: []string{"neighborhoods"}}), func(ctx context.Context, in *neighborhoodsInput) (*struct {
		Body featureCollection[neighborhoodFeature]
	}, error) {
		city := cities.byID[in.CityID]
		if city == nil {
			return nil, huma.Error404NotFound("city not found")
		}
		box, err := parseBounds(in.BBox)
		if err != nil {
			return nil, err
		}
		state, err := store.forRequest(ctx)
		if err != nil {
			return nil, err
		}
		shared, err := store.sharedCoverage(ctx, sharingUser(ctx))
		if err != nil {
			return nil, huma.Error500InternalServerError("Cannot load shared walk coverage")
		}
		state.mu.RLock()
		defer state.mu.RUnlock()
		combined := combinedCoverage(state.Coverage, shared)
		features := make([]neighborhoodFeature, 0, len(city.Neighborhoods))
		for i := range city.Neighborhoods {
			area := &city.Neighborhoods[i]
			if box.intersects(area.bounds) {
				features = append(features, area.featureWithSharing(state.Coverage, combined))
			}
		}
		return &struct {
			Body featureCollection[neighborhoodFeature]
		}{Body: collection(features, city.Revisions)}, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-neighborhood", Errors: []int{http.StatusInternalServerError}, Method: http.MethodGet, Path: "/api/v1/neighborhoods/{neighborhoodId}", Summary: "Get a neighborhood boundary and progress", Tags: []string{"neighborhoods"}}), func(ctx context.Context, in *neighborhoodInput) (*struct {
		Body struct {
			Feature neighborhoodFeature `json:"feature"`
			Revisions
		}
	}, error) {
		area := cities.neighborhoods[in.NeighborhoodID]
		if area == nil {
			return nil, huma.Error404NotFound("neighborhood not found")
		}
		out := &struct {
			Body struct {
				Feature neighborhoodFeature `json:"feature"`
				Revisions
			}
		}{}
		state, err := store.forRequest(ctx)
		if err != nil {
			return nil, err
		}
		shared, err := store.sharedCoverage(ctx, sharingUser(ctx))
		if err != nil {
			return nil, huma.Error500InternalServerError("Cannot load shared walk coverage")
		}
		state.mu.RLock()
		defer state.mu.RUnlock()
		combined := combinedCoverage(state.Coverage, shared)
		out.Body.Feature = area.featureWithSharing(state.Coverage, combined)
		out.Body.Revisions = area.city.Revisions
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "list-neighborhood-roads", Errors: []int{http.StatusInternalServerError}, Method: http.MethodGet, Path: "/api/v1/neighborhoods/{neighborhoodId}/roads", Summary: "List road segments and exploration state", Description: "Bounding box coordinates must be ordered and within WGS84 bounds. Use the cursor returned for this neighborhood.", Responses: map[string]*huma.Response{"304": {Description: "Road collection unchanged."}}, Tags: []string{"roads"}}), func(ctx context.Context, in *roadsInput) (*roadsResponse, error) {
		area := cities.neighborhoods[in.NeighborhoodID]
		if area == nil {
			return nil, huma.Error404NotFound("neighborhood not found")
		}
		state, err := store.forRequest(ctx)
		if err != nil {
			return nil, err
		}
		state.mu.RLock()
		defer state.mu.RUnlock()
		body, err := area.listRoads(in, state.Coverage)
		if err != nil {
			return nil, err
		}
		etag := area.roadETag(in, state.Owner, state.Revision)
		for _, tag := range strings.Split(in.IfNoneMatch, ",") {
			tag = strings.TrimSpace(tag)
			if tag == "*" || strings.TrimPrefix(tag, "W/") == strings.TrimPrefix(etag, "W/") {
				return &roadsResponse{Status: http.StatusNotModified, ETag: etag, CacheControl: "private, no-cache"}, nil
			}
		}
		return &roadsResponse{Status: http.StatusOK, ETag: etag, CacheControl: "private, no-cache", Body: body}, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "create-activity-import", Method: http.MethodPost, Path: "/api/v1/activity-imports", Summary: "Upload a GPX activity", Tags: []string{"activity-imports"}, DefaultStatus: http.StatusAccepted, Errors: []int{http.StatusRequestEntityTooLarge, http.StatusInternalServerError}, Description: "Upload one GPX track file up to 25 MiB and 250,000 points. The file must have a track segment with at least two distinct WGS84 points. When present, times must be RFC 3339 and in recording order. Coordinates determine which city datasets are used. A valid track outside all supported cities can complete with zero matches."}), func(ctx context.Context, in *importInput) (*importResponse, error) {
		state, err := store.forRequest(ctx)
		if err != nil {
			return nil, err
		}
		file := in.RawBody.Data().File
		defer file.Close()
		if file.Size > maxGPXBytes {
			return nil, huma.Error422UnprocessableEntity("GPX file exceeds 25 MiB limit")
		}
		data, err := io.ReadAll(io.LimitReader(file, maxGPXBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxGPXBytes {
			return nil, huma.Error422UnprocessableEntity("GPX file exceeds 25 MiB limit")
		}
		track, hash, err := parseTrack(data)
		if err != nil {
			return nil, huma.Error422UnprocessableEntity(err.Error())
		}
		record, duplicate := state.beginImportWithPrivacy(hash, track, in.RawBody.Data().KeepPrivate)
		if record.ID == "" {
			return nil, huma.Error403Forbidden("This account is unenrolled")
		}
		out := &importResponse{Status: http.StatusAccepted}
		if duplicate {
			out.Status = http.StatusOK
		}
		out.Body.ID = record.ID
		out.Body.Status = record.Status
		out.Body.Duplicate = duplicate
		out.Body.CreatedAt = record.CreatedAt
		return out, nil
	})
	importOperation := api.OpenAPI().Paths["/api/v1/activity-imports"].Post
	duplicateResponse := *importOperation.Responses["202"]
	duplicateResponse.Description = "The normalized track has already been submitted."
	importOperation.Responses["200"] = &duplicateResponse
	huma.Register(api, secure(huma.Operation{OperationID: "get-activity-import", Errors: []int{http.StatusInternalServerError}, Method: http.MethodGet, Path: "/api/v1/activity-imports/{importId}", Summary: "Get GPX import status", Tags: []string{"activity-imports"}}), func(ctx context.Context, in *importStatusInput) (*importStatusResponse, error) {
		state, err := store.forRequest(ctx)
		if err != nil {
			return nil, err
		}
		record, ok := state.getImport(in.ImportID)
		if !ok {
			return nil, huma.Error404NotFound("activity import not found")
		}
		out := &importStatusResponse{}
		out.Body.ID = record.ID
		out.Body.Status = record.Status
		out.Body.CreatedAt = record.CreatedAt
		if record.Status == "failed" {
			out.Body.FailureCode = "progress_write_failed"
		}
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-activity", Errors: []int{http.StatusInternalServerError}, Method: http.MethodGet, Path: "/api/v1/activities/{activityId}", Summary: "Get activity result", Tags: []string{"activities"}}), func(ctx context.Context, in *activityInput) (*activityResponse, error) {
		state, err := store.forRequest(ctx)
		if err != nil {
			return nil, err
		}
		record, ok := state.getImport(in.ActivityID)
		if !ok {
			return nil, huma.Error404NotFound("activity not found")
		}
		out := &activityResponse{}
		out.Body.ID = record.ID
		out.Body.ImportID = record.ID
		out.Body.Status = record.Status
		out.Body.MatchedLengthM = record.MatchedLengthM
		out.Body.NewlyExploredLengthM = record.NewlyExploredM
		out.Body.AffectedNeighborhoods = append([]string{}, record.NeighborhoodIDs...)
		return out, nil
	})
	huma.Register(api, secure(huma.Operation{OperationID: "get-activity-matched-roads", Errors: []int{http.StatusInternalServerError}, Method: http.MethodGet, Path: "/api/v1/activities/{activityId}/matched-roads", Summary: "Get accepted matched road geometry", Tags: []string{"activities"}}), func(ctx context.Context, in *activityInput) (*struct {
		Body activityRoadCollection
	}, error) {
		state, err := store.forRequest(ctx)
		if err != nil {
			return nil, err
		}
		record, ok := state.getImport(in.ActivityID)
		if !ok {
			return nil, huma.Error404NotFound("activity not found")
		}
		body := activityRoadCollection{
			Type: "FeatureCollection", Features: make([]roadFeature, 0, len(record.Matches)),
			CityRevisions: make(map[string]Revisions),
		}
		for _, id := range slices.Sorted(maps.Keys(record.Matches)) {
			city := cities.roadCities[id]
			body.Features = append(body.Features, city.streets[id].feature(record.Matches[id]))
			body.CityRevisions[city.ID] = city.Revisions
		}
		return &struct{ Body activityRoadCollection }{Body: body}, nil
	})
}

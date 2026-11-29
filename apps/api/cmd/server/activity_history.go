package main

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/danielgtaylor/huma/v2"
)

type activityHistoryInput struct {
	Limit  int    `query:"limit" default:"25" minimum:"1" maximum:"100" doc:"Maximum number of activities per page"`
	Cursor string `query:"cursor" format:"uuid" minLength:"36" maxLength:"36" doc:"Continuation token returned by the previous page"`
}

type activitySummary struct {
	ID                    string    `json:"id" format:"uuid"`
	Source                string    `json:"source" enum:"gpx,garmin"`
	CreatedAt             time.Time `json:"createdAt" format:"date-time" doc:"Time the activity was submitted for import"`
	NewlyExploredLengthM  float64   `json:"newlyExploredLengthM" minimum:"0"`
	AffectedNeighborhoods []string  `json:"affectedNeighborhoodIds" nullable:"false"`
}

type activityHistoryPage struct {
	Items      []activitySummary `json:"items" nullable:"false"`
	NextCursor string            `json:"nextCursor,omitempty" format:"uuid"`
}

type activityHistoryResponse struct {
	CacheControl string `header:"Cache-Control"`
	Body         activityHistoryPage
}

func compareActivityImports(a, b importRecord) int {
	if order := b.CreatedAt.Compare(a.CreatedAt); order != 0 {
		return order
	}
	return cmp.Compare(b.ID, a.ID)
}

func (state *apiState) completedImportsAfter(cursor string) ([]importRecord, bool) {
	state.mu.RLock()
	defer state.mu.RUnlock()

	after, found := state.Imports[cursor]
	if cursor != "" && (!found || after.Status != "completed") {
		return nil, false
	}
	records := make([]importRecord, 0, len(state.Imports))
	for _, record := range state.Imports {
		if record.Status == "completed" && (cursor == "" || compareActivityImports(record, after) > 0) {
			records = append(records, record)
		}
	}
	return records, true
}

func (store *userExploration) activityHistory(ctx context.Context, in *activityHistoryInput) (*activityHistoryResponse, error) {
	state, err := store.forRequest(ctx)
	if err != nil {
		return nil, err
	}
	records, ok := state.completedImportsAfter(in.Cursor)
	if !ok {
		return nil, huma.Error422UnprocessableEntity("Use the cursor returned by the previous activity page",
			&huma.ErrorDetail{Location: "query.cursor", Message: "Cursor does not identify a saved activity for this account"})
	}
	slices.SortFunc(records, compareActivityImports)
	out := &activityHistoryResponse{CacheControl: "private, no-store"}
	if len(records) > in.Limit {
		records = records[:in.Limit]
		out.Body.NextCursor = records[len(records)-1].ID
	}
	out.Body.Items = make([]activitySummary, 0, len(records))
	for _, record := range records {
		source := "gpx"
		if strings.HasPrefix(record.Hash, "garmin:") {
			source = "garmin"
		}
		out.Body.Items = append(out.Body.Items, activitySummary{
			ID: record.ID, Source: source, CreatedAt: record.CreatedAt,
			NewlyExploredLengthM:  record.NewlyExploredM,
			AffectedNeighborhoods: append([]string{}, record.NeighborhoodIDs...),
		})
	}
	return out, nil
}

func registerActivityHistory(api huma.API, store *userExploration, secure func(huma.Operation) huma.Operation) {
	huma.Register(api, secure(huma.Operation{
		OperationID: "list-activities", Method: http.MethodGet, Path: "/api/v1/activities",
		Summary: "List completed activity imports", Tags: []string{"activities"},
		Description: "Lists the authenticated user's completed Garmin and GPX imports, newest import first. Pass nextCursor from the previous response to continue.",
		Errors:      []int{http.StatusInternalServerError, http.StatusUnprocessableEntity},
	}), store.activityHistory)
}

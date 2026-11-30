package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

const sharingAPI = "/api/v1/walk-sharing"

func sharingTestRequest(t *testing.T, server http.Handler, user, method, path, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	if user != "" {
		req.Header.Set("Authorization", "Bearer "+user)
	}
	out := httptest.NewRecorder()
	server.ServeHTTP(out, req)
	if out.Code != want {
		t.Fatalf("%s %s for %s = %d, want %d: %s", method, path, user, out.Code, want, out.Body)
	}
	return out
}

func sharingTestBody[T any](t *testing.T, response *httptest.ResponseRecorder) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(response.Body.Bytes(), &value); err != nil {
		t.Fatal(err)
	}
	return value
}

func TestWalkSharingHistoryAndAutomaticSharing(t *testing.T) {
	store := newUserExploration(nil)
	server := newServer(store, func(_ context.Context, token string) signedInIdentity {
		return signedInIdentity{User: userID(token), DisplayName: "Google " + token}
	})
	owner, err := store.forUser("owner")
	if err != nil {
		t.Fatal(err)
	}
	recipient, err := store.forUser("recipient")
	if err != nil {
		t.Fatal(err)
	}
	areaID := "018f72ee-4d7a-7000-8000-000000000053"
	area := store.cities.neighborhoods[areaID]
	road := area.roads[0].ID
	put := func(at time.Time, private bool, from, to float64) importRecord {
		record := importRecord{ID: newSharingID(), Status: "completed", CreatedAt: at, KeepPrivate: private,
			Matches: map[string][]interval{road: {{Start: from, End: to}}}}
		owner.mu.Lock()
		owner.Imports[record.ID] = record
		owner.mu.Unlock()
		return record
	}
	past := time.Now().Add(-time.Hour)
	put(past, false, 0, 5)
	put(past, true, 0, 8)
	recipient.Coverage[road] = []interval{{Start: 0, End: 2}}
	call := func(user, method, path, body string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return sharingTestRequest(t, server, user, method, sharingAPI+path, body, want)
	}
	progress := func(want float64) {
		t.Helper()
		out := sharingTestRequest(t, server, "recipient", "GET", "/api/v1/neighborhoods/"+areaID, "", 200)
		body := sharingTestBody[struct{ Feature neighborhoodFeature }](t, out)
		if p := body.Feature.Properties; p.ExploredLengthM != 2 || p.ProgressWithSharedWalks.ExploredLengthM != want {
			t.Fatalf("progress = %+v, want personal 2 and combined %g", p, want)
		}
	}

	created := sharingTestBody[inviteCreated](t, call("owner", "POST", "/invites", `{"mode":"past_and_future_walks","displayName":"Alex"}`, 201))
	token := strings.TrimPrefix(created.URL, "/#walk-invite=")
	tokenBody := fmt.Sprintf(`{"token":%q}`, token)
	claim := fmt.Sprintf(`{"token":%q,"displayName":"Jamie"}`, token)
	call("", "POST", "/invites/preview", tokenBody, 401)
	call("owner", "POST", "/invites/preview", tokenBody, 404)
	call("recipient", "POST", "/invites/preview", tokenBody, 200)
	call("recipient", "POST", "/invites/preview", tokenBody, 200)
	accepted := sharingTestBody[inviteView](t, call("recipient", "POST", "/invites/accept", claim, 200))
	if accepted.Status != "pending_confirmation" || accepted.SenderName != "Google owner" || accepted.RecipientName != "Google recipient" {
		t.Fatalf("accepted invite = %+v", accepted)
	}
	call("outsider", "POST", "/invites/accept", claim, 404)
	call("recipient", "POST", "/invites/"+created.ID+"/confirm", "", 404)
	progress(2)

	confirmed := sharingTestBody[sharingConfirmation](t, call("owner", "POST", "/invites/"+created.ID+"/confirm", "", 200))
	history := sharingTestBody[historyShare](t, call("owner", "GET", "/history-shares/"+confirmed.HistoryShareID, "", 200))
	if history.Eligible != 1 || history.Added != 1 || history.Status != "completed" || confirmed.AutoShareRuleID == "" {
		t.Fatalf("history = %+v, confirmation = %+v", history, confirmed)
	}
	call("outsider", "GET", "/history-shares/"+history.ID, "", 404)
	unrelated := sharingTestBody[sharingPage[connectionView]](t, call("outsider", "GET", "/connections", "", 200))
	if len(unrelated.Items) != 0 {
		t.Fatalf("unrelated connections = %+v", unrelated.Items)
	}
	progress(5)

	auto := put(time.Now(), false, 3, 9)
	put(time.Now(), true, 0, 10)
	progress(9)
	rule := "/connections/" + confirmed.ConnectionID + "/auto-share"
	call("owner", "PUT", rule, `{"enabled":false}`, 200)
	duringPause := put(time.Now(), false, 0, 10)
	progress(9)
	call("owner", "PUT", rule, `{"enabled":true}`, 200)
	progress(9)

	page := sharingTestBody[sharingPage[shareView]](t, call("recipient", "GET", "/shares?direction=received&limit=1", "", 200))
	if len(page.Items) != 1 || page.NextCursor == "" {
		t.Fatalf("first page = %+v", page)
	}
	page2 := sharingTestBody[sharingPage[shareView]](t, call("recipient", "GET", "/shares?direction=received&limit=1&cursor="+page.NextCursor, "", 200))
	if len(page2.Items) != 1 || page2.NextCursor != "" || page.Items[0].ID == page2.Items[0].ID {
		t.Fatalf("second page = %+v", page2)
	}
	autoID := page.Items[0].ID
	if page.Items[0].ActivityID != auto.ID {
		autoID = page2.Items[0].ID
	}
	call("outsider", "DELETE", "/shares/"+autoID, "", 404)
	call("recipient", "DELETE", "/shares/"+autoID, "", 204)
	progress(5)

	manual := fmt.Sprintf(`{"activityId":%q,"connectionId":%q}`, duringPause.ID, confirmed.ConnectionID)
	call("outsider", "POST", "/shares", manual, 404)
	first := sharingTestBody[walkShare](t, call("owner", "POST", "/shares", manual, 201))
	second := sharingTestBody[walkShare](t, call("owner", "POST", "/shares", manual, 201))
	if first.ID != second.ID {
		t.Fatal("manual sharing retry created a second share")
	}
	progress(10)
	call("owner", "DELETE", "/shares/"+first.ID, "", 204)
	historyAgain := sharingTestBody[historyShare](t, call("owner", "POST", "/history-shares", fmt.Sprintf(`{"connectionId":%q}`, confirmed.ConnectionID), 202))
	if historyAgain.Added != 0 {
		t.Fatalf("history restored removed shares: %+v", historyAgain)
	}
	progress(5)
	call("recipient", "DELETE", rule, "", 204)
	call("owner", "PUT", rule, `{"enabled":true}`, 409)
	put(time.Now(), false, 0, 10)
	progress(5)
	other := sharingTestBody[inviteCreated](t, call("owner", "POST", "/invites", `{"mode":"past_walks"}`, 201))
	otherToken := strings.TrimPrefix(other.URL, "/#walk-invite=")
	call("friend", "POST", "/invites/accept", fmt.Sprintf(`{"token":%q}`, otherToken), 200)
	call("owner", "POST", "/invites/"+other.ID+"/confirm", "", 200)
	path := "/connections/" + confirmed.ConnectionID
	call("recipient", "DELETE", path, "", 404)
	call("owner", "DELETE", path, "", 204)
	progress(2)
	call("owner", "POST", "/shares", manual, 404)
	remaining := sharingTestBody[sharingPage[connectionView]](t, call("owner", "GET", "/connections", "", 200))
	if len(remaining.Items) != 1 || remaining.Items[0].DisplayName != "Google friend" {
		t.Fatalf("remaining connections = %+v", remaining.Items)
	}
	if err := store.purgeUser(context.Background(), "owner"); err != nil {
		t.Fatal(err)
	}
	progress(2)
}

func TestWalkSharingInputValidationAndSchema(t *testing.T) {
	store := newUserExploration(nil)
	server := newServer(store, func(_ context.Context, token string) signedInIdentity {
		return signedInIdentity{User: userID(token), DisplayName: "Google " + token}
	})
	for _, row := range []struct {
		method, path, body string
		code               int
	}{
		{"POST", "/invites", `{"mode":"past_walks"}`, 201},
		{"POST", "/invites", `{"displayName":"A"}`, 422},
		{"POST", "/invites", `{"mode":"past_walks","displayName":" "}`, 422},
		{"POST", "/invites", `{"mode":"past_walks","displayName":"` + strings.Repeat("a", 80) + `"}`, 201},
		{"POST", "/invites", `{"mode":"future_walks","displayName":"` + strings.Repeat("a", 81) + `"}`, 422},
		{"POST", "/invites", `{"mode":"everyone","displayName":"A"}`, 422},
		{"POST", "/invites", `{"mode":"single_walk","displayName":"A"}`, 422},
		{"POST", "/invites", `{"mode":"single_walk","displayName":"A","activityId":"invalid"}`, 422},
		{"POST", "/invites/preview", `{}`, 422},
		{"POST", "/invites/preview", `{"token":"abc"}`, 422},
		{"POST", "/invites/preview", `{"token":"` + strings.Repeat("a", 64) + `"}`, 404},
		{"POST", "/invites/accept", `{"token":"` + strings.Repeat("a", 64) + `"}`, 404},
		{"GET", "/connections?limit=100", "", 200},
		{"GET", "/connections?limit=101", "", 422},
		{"GET", "/connections?limit=0", "", 422},
		{"GET", "/connections?cursor=invalid", "", 422},
		{"GET", "/shares", "", 422},
		{"GET", "/shares?direction=both", "", 422},
		{"POST", "/shares", `{}`, 422},
		{"POST", "/history-shares", `{}`, 422},
		{"PUT", "/connections/" + newSharingID() + "/auto-share", `{}`, 422},
		{"DELETE", "/shares/invalid", "", 422},
		{"DELETE", "/connections/invalid", "", 422},
	} {
		sharingTestRequest(t, server, "owner", row.method, sharingAPI+row.path, row.body, row.code)
	}
	spec := sharingTestRequest(t, server, "", "GET", "/openapi.json", "", 200).Body.Bytes()
	for _, marker := range []string{
		`"enum":["single_walk","past_walks","future_walks","past_and_future_walks"]`,
		`"minLength":64`, `"maxLength":64`, `"maxLength":80`, `"minimum":1`, `"maximum":100`,
		`"keepPrivate":{"description":"Skip automatic and historical sharing for this walk.","type":"boolean"}`,
		`"required":["enabled"]`, `"required":["activityId","connectionId"]`, `"progressWithSharedWalks"`, `"operationId":"stop-sharing-with-recipient"`,
	} {
		if !bytes.Contains(spec, []byte(marker)) {
			t.Errorf("OpenAPI missing %s", marker)
		}
	}
}

func TestPrivateGPXImportPreservesPrivacyOnDuplicate(t *testing.T) {
	state := newExplorationState(testUser, nil, bundledCities)
	store := testUserExploration(state)
	server := newServer(store, verifyTestBearer)
	if response := uploadGPXWithPrivacy(t, server, capitolHillTrack, "sometimes"); response.Code != 422 {
		t.Fatalf("invalid privacy = %d: %s", response.Code, response.Body)
	}
	first := uploadGPXWithPrivacy(t, server, capitolHillTrack, "true")
	if first.Code != 202 {
		t.Fatalf("private import = %d: %s", first.Code, first.Body)
	}
	result := sharingTestBody[struct{ ID string }](t, first)
	second := uploadGPXWithPrivacy(t, server, capitolHillTrack, "false")
	if second.Code != 200 {
		t.Fatalf("duplicate import = %d: %s", second.Code, second.Body)
	}
	record, ok := state.getImport(result.ID)
	if !ok || !record.KeepPrivate {
		t.Fatalf("private flag was lost: %+v", record)
	}
}

func TestWalkSharingSingleInviteCancellationAndExpiry(t *testing.T) {
	store := newUserExploration(nil)
	server := newServer(store, func(_ context.Context, token string) signedInIdentity {
		return signedInIdentity{User: userID(token), DisplayName: "Google " + token}
	})
	owner, err := store.forUser("owner")
	if err != nil {
		t.Fatal(err)
	}
	activity := importRecord{ID: newSharingID(), Status: "completed", CreatedAt: time.Now()}
	owner.Imports[activity.ID] = activity
	body := fmt.Sprintf(`{"mode":"single_walk","activityId":%q,"displayName":"Alex"}`, activity.ID)
	create := func() (string, string) {
		t.Helper()
		result := sharingTestBody[inviteCreated](t, sharingTestRequest(t, server, "owner", "POST", sharingAPI+"/invites", body, 201))
		return result.ID, strings.TrimPrefix(result.URL, "/#walk-invite=")
	}
	claim := func(token string, want int) *httptest.ResponseRecorder {
		t.Helper()
		return sharingTestRequest(t, server, "friend", "POST", sharingAPI+"/invites/accept",
			fmt.Sprintf(`{"token":%q,"displayName":"Jamie"}`, token), want)
	}
	sharingTestRequest(t, server, "friend", "POST", sharingAPI+"/invites", body, 404)
	cancelled, token := create()
	sharingTestRequest(t, server, "friend", "DELETE", sharingAPI+"/invites/"+cancelled, "", 404)
	sharingTestRequest(t, server, "owner", "DELETE", sharingAPI+"/invites/"+cancelled, "", 204)
	claim(token, 404)
	_, expiredToken := create()
	err = store.sharing.change(t.Context(), func(data *sharingData) error {
		digest := inviteDigest(expiredToken)
		invite := data.Invites[digest]
		invite.ExpiresAt = time.Now().Add(-time.Second)
		data.Invites[digest] = invite
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	claim(expiredToken, 404)
	_, usable := create()
	invite := sharingTestBody[inviteView](t, claim(usable, 200))
	if invite.Status != "accepted" {
		t.Fatalf("single-walk acceptance = %s", invite.Status)
	}
	claim(usable, 404)
	result := sharingTestBody[sharingPage[shareView]](t, sharingTestRequest(t, server, "friend", "GET", sharingAPI+"/shares?direction=received", "", 200))
	if len(result.Items) != 1 || result.Items[0].ActivityID != activity.ID {
		t.Fatalf("received walks = %+v", result)
	}
}

func TestPostgresWalkSharingSurvivesRestart(t *testing.T) {
	dsn := os.Getenv("TEST_DELETION_DATABASE_URL")
	if dsn == "" {
		t.Skip("set TEST_DELETION_DATABASE_URL to a PostgreSQL test database")
	}
	db, err := openUserDeletions(t.Context(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.db.Close()
	storage, err := openPostgresExploration(t.Context(), db.db)
	if err != nil {
		t.Fatal(err)
	}
	openStore := func() *userExploration {
		t.Helper()
		store := newUserExploration(storage)
		if err := store.sharing.open(t.Context(), db.db); err != nil {
			t.Fatal(err)
		}
		return store
	}
	owner := identityUser("walk-sharing-owner", t.TempDir())
	friend := identityUser("walk-sharing-friend", t.TempDir())
	store := openStore()
	defer func() {
		reopened := openStore()
		for _, user := range []userID{owner, friend} {
			if err := reopened.purgeUser(t.Context(), user); err != nil {
				t.Error(err)
			}
		}
	}()

	record := importRecord{ID: newSharingID(), Status: "completed", CreatedAt: time.Now().Add(-time.Minute)}
	snapshot := newExplorationState(owner, storage, store.cities).explorationSnapshot
	snapshot.Imports[record.ID] = record
	if err := storage.save(t.Context(), snapshot); err != nil {
		t.Fatal(err)
	}
	connection := sharingConnection{ID: newSharingID(), Sender: owner, Recipient: friend, Approved: true}
	connection.toggle(true, time.Now())
	var history historyShare
	if err := store.sharing.change(t.Context(), func(data *sharingData) error {
		data.Connections[connection.ID] = connection
		history = data.shareHistory(connection, snapshot.Imports, time.Now())
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	server := newServer(openStore(), func(_ context.Context, token string) signedInIdentity {
		return signedInIdentity{User: userID(token), DisplayName: "Google " + token}
	})
	result := sharingTestBody[historyShare](t, sharingTestRequest(t, server, string(owner), "GET", sharingAPI+"/history-shares/"+history.ID, "", 200))
	if result.Added != 1 || result.ConnectionID != connection.ID {
		t.Fatalf("restored history result = %+v", result)
	}
	shares := sharingTestBody[sharingPage[shareView]](t, sharingTestRequest(t, server, string(friend), "GET", sharingAPI+"/shares?direction=received", "", 200))
	if len(shares.Items) != 1 || shares.Items[0].ActivityID != record.ID {
		t.Fatalf("restored shares = %+v", shares)
	}
	path := sharingAPI + "/shares/" + shares.Items[0].ID
	sharingTestRequest(t, server, string(friend), "DELETE", path, "", 204)
	server = newServer(openStore(), func(_ context.Context, token string) signedInIdentity {
		return signedInIdentity{User: userID(token), DisplayName: "Google " + token}
	})
	shares = sharingTestBody[sharingPage[shareView]](t, sharingTestRequest(t, server, string(friend), "GET", sharingAPI+"/shares?direction=received", "", 200))
	if len(shares.Items) != 0 {
		t.Fatalf("revoked share restored: %+v", shares)
	}
}

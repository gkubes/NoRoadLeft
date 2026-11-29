package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGarminActivityWebhookContract(t *testing.T) {
	const key = "0123456789abcdefghijklmnopqrstuv"
	const callback = "https://apis.garmin.com/wellness-api/rest/activityFile?id=1&token=example"
	const body = `{"activityFiles":[{"userId":"user","activityId":1,"callbackURL":"` + callback + `","fileType":"FIT","activityType":"WALKING","summaryId":"example-file"}]}`
	store := newUserExploration(nil)
	store.garmin = &garminLinker{webhookKey: key}
	server, api := newAPI(store, nil)
	op := api.OpenAPI().Paths[garminActivityPath].Post
	query := op.Parameters[0]
	if query.Name != "key" || !query.Required || query.Schema.Pattern == "" ||
		*query.Schema.MinLength != 32 || *query.Schema.MaxLength != 128 {
		t.Fatalf("incorrect webhook key contract: %+v", query)
	}
	spec, err := json.Marshal(api.OpenAPI())
	if err != nil {
		t.Fatal(err)
	}
	for _, constraint := range []string{`"minItems":1`, `"maxItems":1000`, `"format":"uri"`, `"maxLength":4096`, `"minimum":1`, `"required":["userId","activityId","callbackURL","fileType","activityType"]`} {
		if !strings.Contains(string(spec), constraint) {
			t.Errorf("OpenAPI is missing %s", constraint)
		}
	}
	cases := []struct {
		name, key, body string
		status          int
	}{
		{"missing key", "", body, 422},
		{"short key", key[:31], body, 422},
		{"incorrect key", strings.Repeat("a", 32), body, 401},
		{"maximum length key reaches authentication", strings.Repeat("a", 128), body, 401},
		{"key above maximum", strings.Repeat("a", 129), body, 422},
		{"missing body", key, "", 400},
		{"missing files", key, `{}`, 422},
		{"empty files", key, `{"activityFiles":[]}`, 422},
		{"missing ID", key, strings.Replace(body, `"activityId":1,`, "", 1), 422},
		{"nonpositive ID", key, strings.Replace(body, `"activityId":1`, `"activityId":0`, 1), 422},
		{"non-Garmin host", key, strings.Replace(body, "apis.garmin.com", "apis.garmin.com.example", 1), 422},
		{"unexpected endpoint", key, strings.Replace(body, "/activityFile?", "/activities?", 1), 422},
		{"missing download token", key, strings.Replace(body, "&token=example", "", 1), 422},
		{"callback user information", key, strings.Replace(body, "https://", "https://example@", 1), 422},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodPost, garminActivityPath+"?key="+tc.key, strings.NewReader(tc.body))
			req.Header.Set("Content-Type", "application/json")
			out := httptest.NewRecorder()
			server.ServeHTTP(out, req)
			if out.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", out.Code, tc.status, out.Body)
			}
		})
	}
}

func garminTestPing(providerUser string, id int) string {
	return fmt.Sprintf(`{"activityFiles":[{"userId":%q,"activityId":%d,"callbackURL":"https://apis.garmin.com/wellness-api/rest/activityFile?id=%d&token=example","fileType":"FIT","activityType":"WALKING","summaryId":"example-file"}]}`, providerUser, id, id)
}

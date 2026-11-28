package main

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"

	"github.com/muktihari/fit/encoder"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/proto"
)

type garminTestTransport func(*http.Request) (*http.Response, error)

func (transport garminTestTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return transport(req)
}

func garminFIT(t *testing.T, coordinates []position) []byte {
	t.Helper()
	var fit proto.FIT
	for _, point := range coordinates {
		record := mesgdef.NewRecord(nil).SetPositionLatDegrees(point[1]).SetPositionLongDegrees(point[0])
		fit.Messages = append(fit.Messages, record.ToMesg(nil))
	}
	var data bytes.Buffer
	if err := encoder.New(&data).Encode(&fit); err != nil {
		t.Fatal(err)
	}
	return data.Bytes()
}

func TestGarminSyncRetriesAndPersistsEachWalkOnce(t *testing.T) {
	track, _, err := parseTrack([]byte(capitolHillTrack))
	if err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	archiveWriter := zip.NewWriter(&archive)
	member, err := archiveWriter.Create("walk.FIT")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := member.Write(garminFIT(t, track[0])); err != nil {
		t.Fatal(err)
	}
	if err := archiveWriter.Close(); err != nil {
		t.Fatal(err)
	}

	snapshot := filepath.Join(t.TempDir(), "exploration.json")
	state, err := loadExploration(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	tokenCalls, downloads := 0, 0
	syncer := newGarminSync("test-key")
	syncer.client.Transport = garminTestTransport(func(req *http.Request) (*http.Response, error) {
		status, body := http.StatusOK, ""
		switch req.URL.RequestURI() {
		case garminTokenPath:
			tokenCalls++
			if req.Method != http.MethodPost || req.Header.Get("Authorization") != "ApiKey test-key" {
				t.Fatalf("incorrect token exchange")
			}
			body = " test-access-token\n"
		case garminActivitiesPath:
			if req.Method != http.MethodGet || req.Header.Get("Authorization") != "Bearer test-access-token" {
				t.Fatalf("incorrect activity list request")
			}
			body = `[{"activityId":123,"activityType":{"typeKey":"walking"}},
				{"activityId":456,"activityType":{"typeKey":"cycling"}}]`
		case garminDownloadPath + "123":
			downloads++
			if downloads == 1 {
				status = http.StatusServiceUnavailable
			} else {
				body = archive.String()
			}
		default:
			t.Fatalf("unexpected Garmin request %s", req.URL.Path)
		}
		return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	if count, err := syncer.poll(t.Context(), state); count != 0 || err == nil {
		t.Fatalf("unavailable download: imported %d, error %v", count, err)
	}
	if count, err := syncer.poll(t.Context(), state); count != 1 || err != nil {
		t.Fatalf("successful retry: imported %d, error %v", count, err)
	}
	state, err = loadExploration(snapshot)
	if err != nil {
		t.Fatal(err)
	}
	record := state.Imports[state.hashes["garmin:123"]]
	if len(state.Imports) != 1 || record.Status != "completed" || record.MatchedLengthM <= 0 {
		t.Fatalf("unexpected persisted walk: %+v", record)
	}
	if count, err := syncer.poll(t.Context(), state); count != 0 || err != nil {
		t.Fatalf("repeat poll: imported %d, error %v", count, err)
	}
	if tokenCalls != 1 || downloads != 2 {
		t.Fatalf("got %d token exchanges and %d downloads", tokenCalls, downloads)
	}
}

func TestGarminFITRequiresUsableGPS(t *testing.T) {
	data := garminFIT(t, []position{{-122, 47}, {-122, 47}})
	if _, err := parseGarminTrack(t.Context(), data); !errors.Is(err, errNoGarminTrack) {
		t.Fatalf("duplicate coordinates: %v", err)
	}
	data[len(data)-1] ^= 0xff
	if _, err := parseGarminTrack(t.Context(), data); err == nil || errors.Is(err, errNoGarminTrack) {
		t.Fatalf("corrupt FIT: %v", err)
	}
}

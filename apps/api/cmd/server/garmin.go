package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"
)

const (
	garminTokenPath      = "/personalapitoken-service/personal-api/personal-api-key/token"
	garminActivitiesPath = "/activitylist-service/activities/search/activities?start=0&limit=100"
	garminDownloadPath   = "/download-service/files/activity/"
	garminPollInterval   = 15 * time.Minute
)

var errNoGarminTrack = errors.New("Garmin activity has no usable GPS track")

type garminSync struct {
	baseURL       string
	key           string
	client        *http.Client
	token         string
	tokenObtained time.Time
}

type garminActivity struct {
	ID   int64 `json:"activityId"`
	Type struct {
		Key string `json:"typeKey"`
	} `json:"activityType"`
}

func newGarminSync(key string) *garminSync {
	return &garminSync{
		baseURL: "https://personal.connectapi.garmin.com",
		key:     key,
		client: &http.Client{
			Timeout:       30 * time.Second,
			CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
		},
	}
}

func (syncer *garminSync) request(ctx context.Context, method, endpoint, auth, accept string, limit int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, syncer.baseURL+endpoint, nil)
	if err != nil {
		return nil, errors.New("cannot construct Garmin request")
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Accept", accept)
	res, err := syncer.client.Do(req)
	if err != nil {
		return nil, errors.New("Garmin request failed")
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		syncer.token = ""
	}
	if res.StatusCode == http.StatusNoContent {
		return nil, nil
	}
	if res.StatusCode != http.StatusOK {
		return nil, garminHTTPError(res.StatusCode)
	}
	return readGarminBody(res.Body, limit)
}

type garminHTTPError int

func (status garminHTTPError) Error() string {
	return fmt.Sprintf("Garmin returned HTTP %d", status)
}

func readGarminBody(body io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(body, limit+1))
	if err != nil {
		return nil, errors.New("cannot read Garmin activity data")
	}
	if int64(len(data)) > limit {
		return nil, errors.New("Garmin response exceeds size limit")
	}
	return data, nil
}

func (syncer *garminSync) run(ctx context.Context, state *apiState, logger *slog.Logger) {
	ticker := time.NewTicker(garminPollInterval)
	defer ticker.Stop()
	logger.Info("Garmin Connect sync enabled", "interval", garminPollInterval.String())
	for {
		imported, err := syncer.poll(ctx, state)
		if imported > 0 {
			logger.Info("Garmin walks imported", "count", imported)
		}
		if err != nil && ctx.Err() == nil {
			logger.Warn("Garmin Connect sync incomplete", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (syncer *garminSync) poll(ctx context.Context, state *apiState) (int, error) {
	if syncer.token == "" || time.Since(syncer.tokenObtained) >= 23*time.Hour {
		data, err := syncer.request(ctx, http.MethodPost, garminTokenPath, "ApiKey "+syncer.key, "*/*", 16<<10)
		if err != nil {
			return 0, fmt.Errorf("exchange personal API key: %w", err)
		}
		token := strings.TrimSpace(string(data))
		if token == "" || strings.ContainsAny(token, " \t\r\n") {
			return 0, errors.New("invalid Garmin access token")
		}
		syncer.token, syncer.tokenObtained = token, time.Now()
	}
	auth := "Bearer " + syncer.token
	data, err := syncer.request(ctx, http.MethodGet, garminActivitiesPath, auth, "application/json", 4<<20)
	if err != nil {
		return 0, fmt.Errorf("list activities: %w", err)
	}
	if len(data) == 0 {
		return 0, nil
	}
	var activities []garminActivity
	if json.Unmarshal(data, &activities) != nil {
		return 0, errors.New("invalid Garmin activity list")
	}
	var firstError error
	imported := 0
	for _, activity := range activities {
		if ctx.Err() != nil {
			break
		}
		switch activity.Type.Key {
		case "walking", "hiking", "speed_walking":
		default:
			continue
		}
		if activity.ID <= 0 {
			continue
		}
		id := strconv.FormatInt(activity.ID, 10)
		hash := "garmin:" + id
		state.mu.RLock()
		_, seen := state.hashes[hash]
		state.mu.RUnlock()
		if seen {
			continue
		}
		data, err := syncer.request(ctx, http.MethodGet, garminDownloadPath+id, auth, "application/zip, application/x-zip-compressed, application/octet-stream", maxGPXBytes)
		if err == nil && len(data) > 0 {
			err = importGarminTrack(ctx, state, hash, data)
			if err == nil {
				imported++
			}
		}
		if err == nil || errors.Is(err, errNoGarminTrack) {
			continue
		}
		if firstError == nil {
			firstError = fmt.Errorf("import activity: %w", err)
		}
		var status garminHTTPError
		if errors.As(err, &status) && (status == http.StatusUnauthorized || status == http.StatusForbidden || status == http.StatusTooManyRequests || status >= 500) {
			break
		}
	}
	return imported, firstError
}

func importGarminTrack(ctx context.Context, state *apiState, hash string, data []byte) error {
	track, err := parseGarminTrack(ctx, data)
	if err != nil {
		return err
	}
	record, duplicate := state.reserveImport(hash)
	if duplicate {
		return nil
	}
	state.finishImport(record, track)
	record, _ = state.getImport(record.ID)
	if record.Status != "completed" {
		return errors.New("cannot persist Garmin import")
	}
	return nil
}

func parseGarminTrack(ctx context.Context, data []byte) ([][]position, error) {
	if bytes.HasPrefix(data, []byte("PK\x03\x04")) {
		archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
		if err != nil {
			return nil, errors.New("invalid Garmin activity archive")
		}
		var trackFile *zip.File
		for _, file := range archive.File {
			switch strings.ToLower(path.Ext(file.Name)) {
			case ".fit", ".gpx":
				if file.FileInfo().IsDir() {
					continue
				}
				if trackFile != nil {
					return nil, errors.New("Garmin archive has multiple track files")
				}
				trackFile = file
			}
		}
		if trackFile == nil {
			return nil, errors.New("Garmin archive has no FIT or GPX file")
		}
		file, err := trackFile.Open()
		if err != nil {
			return nil, errors.New("cannot open Garmin track file")
		}
		defer file.Close()
		data, err = readGarminBody(file, maxGPXBytes)
		if err != nil {
			return nil, err
		}
	}
	if bytes.HasPrefix(bytes.TrimSpace(data), []byte("<")) {
		track, _, err := parseTrack(data)
		return track, err
	}
	collector := &fitTrack{}
	dec := decoder.New(bytes.NewReader(data), decoder.WithBroadcastOnly(), decoder.WithMesgListener(collector))
	if _, err := dec.DecodeWithContext(ctx); err != nil {
		return nil, errors.New("invalid Garmin FIT activity")
	}
	if collector.count > 250000 {
		return nil, errors.New("Garmin FIT activity exceeds 250,000 records")
	}
	collector.endSegment()
	if len(collector.segments) == 0 {
		return nil, errNoGarminTrack
	}
	return collector.segments, nil
}

type fitTrack struct {
	count    int
	segments [][]position
	points   []position
}

func (track *fitTrack) endSegment() {
	if len(track.points) > 1 {
		track.segments = append(track.segments, track.points)
	}
	track.points = nil
}

func (track *fitTrack) OnMesg(message proto.Message) {
	switch message.Num {
	case typedef.MesgNumEvent:
		event := mesgdef.NewEvent(&message)
		if event.Event == typedef.EventTimer {
			track.endSegment()
		}
	case typedef.MesgNumRecord:
		track.count++
		if track.count > 250000 {
			return
		}
		record := mesgdef.NewRecord(&message)
		if record.PositionLat == basetype.Sint32Invalid || record.PositionLong == basetype.Sint32Invalid {
			track.endSegment()
			return
		}
		point := position{record.PositionLongDegrees(), record.PositionLatDegrees()}
		if point[1] < -90 || point[1] > 90 {
			track.endSegment()
			return
		}
		if len(track.points) == 0 || track.points[len(track.points)-1] != point {
			track.points = append(track.points, point)
		}
	}
}

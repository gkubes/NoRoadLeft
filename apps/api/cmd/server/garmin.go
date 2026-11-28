package main

import (
	"archive/zip"
	"bytes"
	"context"
	"errors"
	"io"
	"path"
	"strings"

	"github.com/muktihari/fit/decoder"
	"github.com/muktihari/fit/profile/basetype"
	"github.com/muktihari/fit/profile/mesgdef"
	"github.com/muktihari/fit/profile/typedef"
	"github.com/muktihari/fit/proto"
)

var errNoGarminTrack = errors.New("Garmin activity has no usable GPS track")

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

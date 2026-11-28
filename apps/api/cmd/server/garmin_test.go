package main

import (
	"bytes"
	"errors"
	"net/http"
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

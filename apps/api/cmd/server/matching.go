package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"math"
	"slices"
	"strings"
	"time"
)

type interval struct{ Start, End float64 }
type gridCell [2]int

const (
	gridSize        = 80.0
	matchRadius     = 18.0
	metersPerDegree = 111200.0
)

// Use the same local metric plane for a city's grid and candidate scoring.
func (data *geography) meters(p position) position {
	return position{(p[0] - data.projectionOrigin[0]) * data.longitudeScale, (p[1] - data.projectionOrigin[1]) * metersPerDegree}
}

func cell(p position) gridCell {
	return gridCell{int(math.Floor(p[0] / gridSize)), int(math.Floor(p[1] / gridSize))}
}

func (data *geography) index(road *street) {
	first, last := cell(data.meters(position{road.bounds[0], road.bounds[1]})), cell(data.meters(position{road.bounds[2], road.bounds[3]}))
	for x := first[0]; x <= last[0]; x++ {
		for y := first[1]; y <= last[1]; y++ {
			key := gridCell{x, y}
			data.grid[key] = append(data.grid[key], road)
		}
	}
}

type gpxPoint struct {
	Lat  *float64 `xml:"lat,attr"`
	Lon  *float64 `xml:"lon,attr"`
	Time *string  `xml:"time"`
}

func parseTrack(data []byte) ([][]position, string, error) {
	var document struct {
		XMLName xml.Name `xml:"gpx"`
		Tracks  []struct {
			Segments []struct {
				Points []gpxPoint `xml:"trkpt"`
			} `xml:"trkseg"`
		} `xml:"trk"`
	}
	decoder := xml.NewDecoder(bytes.NewReader(data))
	depth, roots := 0, 0
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", errors.New("file is not valid GPX XML")
		}
		switch item := token.(type) {
		case xml.Directive:
			return nil, "", errors.New("GPX XML directives are unsupported")
		case xml.StartElement:
			if depth == 0 {
				roots++
			}
			depth++
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && strings.TrimSpace(string(item)) != "" {
				return nil, "", errors.New("GPX contains text outside the root element")
			}
		}
	}
	if roots != 1 || xml.Unmarshal(data, &document) != nil {
		return nil, "", errors.New("file is not a valid GPX track")
	}
	var track [][]position
	count := 0
	for _, item := range document.Tracks {
		for _, segment := range item.Segments {
			points := make([]position, 0, len(segment.Points))
			var previous time.Time
			for _, point := range segment.Points {
				if point.Lat == nil || point.Lon == nil || math.IsNaN(*point.Lat) || math.IsNaN(*point.Lon) ||
					math.Abs(*point.Lat) > 90 || math.Abs(*point.Lon) > 180 {
					return nil, "", errors.New("GPX contains an invalid coordinate")
				}
				if point.Time != nil {
					recorded, err := time.Parse(time.RFC3339Nano, strings.TrimSpace(*point.Time))
					if err != nil || recorded.Before(previous) {
						return nil, "", errors.New("GPX track timestamps must be valid RFC 3339 times in recording order")
					}
					previous = recorded
				}
				coordinate := position{*point.Lon + 0, *point.Lat + 0}
				if len(points) == 0 || points[len(points)-1] != coordinate {
					points = append(points, coordinate)
				}
				count++
				if count > 250000 {
					return nil, "", errors.New("GPX exceeds 250,000 track points")
				}
			}
			if len(points) > 1 {
				track = append(track, points)
			}
		}
	}
	if len(track) == 0 {
		return nil, "", errors.New("GPX must contain a track segment with at least two distinct points")
	}
	encoded, _ := json.Marshal(track)
	sum := sha256.Sum256(encoded)
	return track, hex.EncodeToString(sum[:]), nil
}

func coveredLength(intervals []interval) float64 {
	total := 0.0
	for _, item := range intervals {
		total += item.End - item.Start
	}
	return total
}

func mergeCoverage(intervals []interval) []interval {
	slices.SortFunc(intervals, func(a, b interval) int {
		if a.Start < b.Start {
			return -1
		}
		if a.Start > b.Start {
			return 1
		}
		return 0
	})
	result := make([]interval, 0, len(intervals))
	for _, item := range intervals {
		last := len(result) - 1
		if last >= 0 && item.Start <= result[last].End {
			result[last].End = max(item.End, result[last].End)
		} else {
			result = append(result, item)
		}
	}
	return result
}

func distance(a, b position) float64 { return math.Hypot(a[0]-b[0], a[1]-b[1]) }

func project(p, a, b position, length float64) (float64, float64) {
	dx, dy := b[0]-a[0], b[1]-a[1]
	fraction := min(1, max(0, ((p[0]-a[0])*dx+(p[1]-a[1])*dy)/(length*length)))
	return fraction, distance(p, position{a[0] + dx*fraction, a[1] + dy*fraction})
}

type projection struct{ along, away float64 }

func (data *geography) projectPair(road *street, a, b position) (projection, projection) {
	left, right := projection{0, math.Inf(1)}, projection{0, math.Inf(1)}
	along := 0.0
	for index := 1; index < len(road.Coordinates); index++ {
		start, end := data.meters(road.Coordinates[index-1]), data.meters(road.Coordinates[index])
		length := distance(start, end)
		if length == 0 {
			continue
		}
		fraction, away := project(a, start, end, length)
		if away < left.away {
			left = projection{along + length*fraction, away}
		}
		fraction, away = project(b, start, end, length)
		if away < right.away {
			right = projection{along + length*fraction, away}
		}
		along += length
	}
	if along > 0 {
		left.along *= road.LengthM / along
		right.along *= road.LengthM / along
	}
	return left, right
}

func (data *geography) matchPair(start, end position) (*street, interval, float64) {
	a, b := data.meters(start), data.meters(end)
	step := distance(a, b)
	if step < 3 || step > 75 {
		return nil, interval{}, math.Inf(1)
	}
	center := cell(a)
	seen := make(map[*street]bool)
	var best *street
	var coverage interval
	bestScore, runnerUp := math.Inf(1), math.Inf(1)
	for x := center[0] - 1; x <= center[0]+1; x++ {
		for y := center[1] - 1; y <= center[1]+1; y++ {
			for _, road := range data.grid[gridCell{x, y}] {
				if seen[road] {
					continue
				}
				seen[road] = true
				left, right := data.projectPair(road, a, b)
				span := math.Abs(left.along - right.along)
				if left.away > matchRadius || right.away > matchRadius || span < .65*step || span > 1.35*step {
					continue
				}
				score := left.away + right.away + math.Abs(span-step)
				if score < bestScore {
					runnerUp, bestScore, best = bestScore, score, road
					coverage = interval{min(left.along, right.along), max(left.along, right.along)}
				} else {
					runnerUp = min(runnerUp, score)
				}
			}
		}
	}
	if runnerUp-bestScore < 5 {
		return nil, interval{}, math.Inf(1)
	}
	return best, coverage, bestScore
}

func (catalog *cityCatalog) match(track [][]position) map[string][]interval {
	matched := map[string][]interval{}
	for _, segment := range track {
		for index := 1; index < len(segment); index++ {
			start, end := segment[index-1], segment[index]
			var best *street
			var coverage interval
			bestScore := math.Inf(1)
			for _, city := range catalog.cities {
				// A viable match must start within the scoring radius of a road.
				longitudeMargin := matchRadius / city.longitudeScale
				latitudeMargin := matchRadius / metersPerDegree
				if start[0] < city.roadBounds[0]-longitudeMargin || start[0] > city.roadBounds[2]+longitudeMargin ||
					start[1] < city.roadBounds[1]-latitudeMargin || start[1] > city.roadBounds[3]+latitudeMargin {
					continue
				}
				if road, span, score := city.matchPair(start, end); score < bestScore {
					best, coverage, bestScore = road, span, score
				}
			}
			if best != nil {
				matched[best.ID] = append(matched[best.ID], coverage)
			}
		}
	}
	for id, intervals := range matched {
		matched[id] = mergeCoverage(intervals)
	}
	return matched
}

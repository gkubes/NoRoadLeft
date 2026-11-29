package main

import (
	"compress/gzip"
	"crypto/sha256"
	"embed"
	"encoding/json"
	"fmt"
	"io/fs"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/danielgtaylor/huma/v2"
)

//go:embed assets/cities.json assets/*.json.gz
var geographyAssets embed.FS

type position [2]float64
type bounds [4]float64

type area struct {
	ID, Name    string
	Coordinates [][][]position
	bounds      bounds
	city        *geography
	roads       []*street
	totalM      float64
}

type street struct {
	ID, Name, Class       string
	Coordinates           []position
	LengthM               float64
	NeighborhoodIDs       []string
	HasSidewalk           bool
	CoverageSinceRevision int
	bounds                bounds
}

type geography struct {
	City
	boundarySource   string
	projectionOrigin position
	longitudeScale   float64
	roadBounds       bounds
	Revisions
	AncestorRoadDataRevisions []string
	bounds                    bounds
	Neighborhoods             []area
	Roads                     []street
	areas                     map[string]*area
	streets                   map[string]*street
	grid                      map[gridCell][]*street
}

func loadGeography(file fs.FS, config cityDataset) (*geography, error) {
	snapshot, err := file.Open("assets/" + config.Snapshot)
	if err != nil {
		return nil, err
	}
	defer snapshot.Close()
	reader, err := gzip.NewReader(snapshot)
	if err != nil {
		return nil, err
	}
	defer reader.Close()
	var data geography
	if err := json.NewDecoder(reader).Decode(&data); err != nil {
		return nil, err
	}
	if len(data.Neighborhoods) == 0 || len(data.Roads) == 0 || data.RoadDataRevision == "" || data.BoundaryDataRevision == "" {
		return nil, fmt.Errorf("snapshot must contain neighborhoods, roads and data revisions")
	}
	data.City = config.City
	data.NeighborhoodCount = len(data.Neighborhoods)
	data.boundarySource = config.BoundarySource
	data.bounds = emptyBounds()
	data.roadBounds = emptyBounds()
	data.areas = make(map[string]*area, len(data.Neighborhoods))
	data.streets = make(map[string]*street, len(data.Roads))
	data.grid = make(map[gridCell][]*street)
	for i := range data.Neighborhoods {
		area := &data.Neighborhoods[i]
		area.city = &data
		area.bounds = emptyBounds()
		for _, polygon := range area.Coordinates {
			for _, ring := range polygon {
				for _, point := range ring {
					area.bounds.add(point)
				}
			}
		}
		data.bounds.add(position{area.bounds[0], area.bounds[1]})
		data.bounds.add(position{area.bounds[2], area.bounds[3]})
		if area.ID == "" || data.areas[area.ID] != nil || area.bounds == emptyBounds() {
			return nil, fmt.Errorf("invalid or duplicate neighborhood %q", area.ID)
		}
		data.areas[area.ID] = area
	}
	data.projectionOrigin = position{(data.bounds[0] + data.bounds[2]) / 2, (data.bounds[1] + data.bounds[3]) / 2}
	data.longitudeScale = metersPerDegree * math.Cos(data.projectionOrigin[1]*math.Pi/180)
	for i := range data.Roads {
		road := &data.Roads[i]
		if road.ID == "" || data.streets[road.ID] != nil || len(road.Coordinates) < 2 || road.LengthM <= 0 {
			return nil, fmt.Errorf("invalid or duplicate road %q", road.ID)
		}
		data.streets[road.ID] = road
		road.bounds = emptyBounds()
		for _, point := range road.Coordinates {
			road.bounds.add(point)
			data.roadBounds.add(point)
		}
		for _, id := range road.NeighborhoodIDs {
			area := data.areas[id]
			if area == nil {
				return nil, fmt.Errorf("road %q references unknown neighborhood %q", road.ID, id)
			}
			area.roads = append(area.roads, road)
			area.totalM += road.LengthM
		}
		data.index(road)
	}
	for _, area := range data.Neighborhoods {
		slices.SortFunc(area.roads, func(a, b *street) int { return strings.Compare(a.ID, b.ID) })
	}
	return &data, nil
}

func emptyBounds() bounds { return bounds{180, 90, -180, -90} }

func (b *bounds) add(point position) {
	b[0] = min(b[0], point[0])
	b[1] = min(b[1], point[1])
	b[2] = max(b[2], point[0])
	b[3] = max(b[3], point[1])
}

func (b bounds) intersects(other bounds) bool {
	return b[0] <= other[2] && b[2] >= other[0] && b[1] <= other[3] && b[3] >= other[1]
}

func parseBounds(value string) (bounds, error) {
	if value == "" {
		return bounds{-180, -90, 180, 90}, nil
	}
	var box bounds
	parts := strings.Split(value, ",")
	if len(parts) != len(box) {
		return box, invalidBounds()
	}
	for index, text := range parts {
		number, err := strconv.ParseFloat(text, 64)
		maximum := 180.0
		if index%2 == 1 {
			maximum = 90
		}
		if err != nil || number < -maximum || number > maximum {
			return box, invalidBounds()
		}
		box[index] = number
	}
	if box[0] > box[2] || box[1] > box[3] {
		return box, invalidBounds()
	}
	return box, nil
}

func invalidBounds() error {
	return huma.Error422UnprocessableEntity("invalid bounding box", &huma.ErrorDetail{
		Location: "query.bbox", Message: "Use ordered longitude and latitude bounds within WGS84.",
	})
}

func collection[T any](features []T, revisions Revisions) featureCollection[T] {
	return featureCollection[T]{Type: "FeatureCollection", Features: features, Revisions: revisions}
}

func (area *area) featureWithSharing(personal, combined map[string][]interval) neighborhoodFeature {
	feature := area.feature(personal)
	feature.Properties.ProgressWithSharedWalks = area.progress(combined)
	return feature
}

func (area *area) progress(coverage map[string][]interval) Progress {
	explored := 0.0
	for _, road := range area.roads {
		explored += coveredLength(coverage[road.ID])
	}
	percent := 0.0
	if area.totalM > 0 {
		percent = min(100, 100*explored/area.totalM)
	}
	return Progress{CompletionPercent: percent, ExploredLengthM: explored, TotalEligibleLengthM: area.totalM}
}

func (area *area) feature(coverage map[string][]interval) neighborhoodFeature {
	return neighborhoodFeature{Type: "Feature", ID: area.ID, Geometry: neighborhoodGeometry{Type: "MultiPolygon", Coordinates: area.Coordinates},
		Properties: neighborhoodProperties{Name: area.Name, BoundarySource: area.city.boundarySource,
			Progress: area.progress(coverage)}}
}

func (road *street) feature(coverage []interval) roadFeature {
	length := coveredLength(coverage)
	percent := min(100, 100*length/road.LengthM)
	status := "unvisited"
	if percent >= 90 {
		status = "completed"
	} else if length > 0 {
		status = "partial"
	}
	return roadFeature{Type: "Feature", ID: road.ID, Geometry: roadGeometry{Type: "LineString", Coordinates: road.Coordinates},
		Properties: roadProperties{RoadSegmentID: road.ID, Name: road.Name, Class: road.Class, LengthM: road.LengthM, HasSidewalk: road.HasSidewalk,
			Status: status, CoveredLengthM: length, CoveragePercent: percent}}
}

func (area *area) listRoads(in *roadsInput, coverage map[string][]interval) (featureCollection[roadFeature], error) {
	box, err := parseBounds(in.BBox)
	if err != nil {
		return featureCollection[roadFeature]{}, err
	}
	features := make([]roadFeature, 0, in.Limit)
	start := 0
	if in.Cursor != "" {
		index, found := slices.BinarySearchFunc(area.roads, in.Cursor, func(road *street, cursor string) int {
			return strings.Compare(road.ID, cursor)
		})
		if !found {
			return featureCollection[roadFeature]{}, huma.Error422UnprocessableEntity("invalid road cursor",
				&huma.ErrorDetail{Location: "query.cursor", Message: "Use a cursor returned for this neighborhood."})
		}
		start = index + 1
	}
	cursor := ""
	for _, road := range area.roads[start:] {
		if !box.intersects(road.bounds) {
			continue
		}
		item := road.feature(coverage[road.ID])
		if len(in.Status) > 0 && !slices.Contains(in.Status, item.Properties.Status) {
			continue
		}
		if len(features) == in.Limit {
			cursor = features[len(features)-1].ID
			break
		}
		features = append(features, item)
	}
	result := collection(features, area.city.Revisions)
	result.NextCursor = cursor
	return result, nil
}

func (area *area) roadETag(in *roadsInput, user userID, revision uint64) string {
	key := fmt.Sprintf("%s/%s/%s/%s/%d/%s/%v/%d/%s", area.city.RoadDataRevision, area.city.BoundaryDataRevision,
		in.NeighborhoodID, user, revision, in.BBox, in.Status, in.Limit, in.Cursor)
	return fmt.Sprintf("W/\"%x\"", sha256.Sum256([]byte(key)))
}

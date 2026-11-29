package main

import (
	"crypto/sha1" // UUIDv5 uses SHA-1.
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/peterstace/simplefeatures/rtree"
	"github.com/pymaxion/geographiclib-go/geodesic"
)

type coordinate [2]float64

type neighborhood struct {
	ID          string           `json:"id"`
	SourceID    string           `json:"sourceId"`
	Name        string           `json:"name"`
	Coordinates [][][]coordinate `json:"coordinates"`
}

type roadSegment struct {
	ID                    string       `json:"id"`
	WayID                 int64        `json:"wayId"`
	WayVersion            int32        `json:"wayVersion"`
	Name                  string       `json:"name"`
	Class                 string       `json:"class"`
	Coordinates           []coordinate `json:"coordinates"`
	LengthM               float64      `json:"lengthM"`
	NeighborhoodIDs       []string     `json:"neighborhoodIds"`
	HasSidewalk           bool         `json:"hasSidewalk"`
	CoverageSinceRevision *int         `json:"coverageSinceRevision,omitempty"`
}

type dataset struct {
	RoadDataRevision          string         `json:"roadDataRevision"`
	BoundaryDataRevision      string         `json:"boundaryDataRevision"`
	AncestorRoadDataRevisions []string       `json:"ancestorRoadDataRevisions,omitempty"`
	Neighborhoods             []neighborhood `json:"neighborhoods"`
	Roads                     []*roadSegment `json:"roads"`
}

type boundary struct {
	neighborhood
	shape geom.Geometry
}

func readBoundaries(data []byte, area areaConfig) ([]boundary, error) {
	var collection struct {
		Type     string
		Features []struct {
			Properties map[string]json.RawMessage
			Geometry   json.RawMessage
		}
	}
	if err := json.Unmarshal(data, &collection); err != nil {
		return nil, err
	}
	if collection.Type != "FeatureCollection" || len(collection.Features) == 0 {
		return nil, fmt.Errorf("expected a nonempty GeoJSON FeatureCollection")
	}
	result := make([]boundary, 0, len(collection.Features))
	seen := make(map[string]bool)
	for _, feature := range collection.Features {
		sourceID, err := boundaryID(feature.Properties[area.BoundaryIDProperty])
		if err != nil {
			return nil, fmt.Errorf("%s: %w", area.BoundaryIDProperty, err)
		}
		var name string
		if err := json.Unmarshal(feature.Properties[area.BoundaryNameProperty], &name); err != nil || name == "" {
			return nil, fmt.Errorf("boundary %q has no valid %s", sourceID, area.BoundaryNameProperty)
		}
		if seen[sourceID] {
			return nil, fmt.Errorf("duplicate boundary ID %q", sourceID)
		}
		seen[sourceID] = true
		shape, err := geom.UnmarshalGeoJSON(feature.Geometry)
		if err != nil {
			return nil, fmt.Errorf("boundary %q: %w", name, err)
		}
		if polygon, ok := shape.AsPolygon(); ok {
			shape = polygon.AsMultiPolygon().AsGeometry()
		}
		multi, ok := shape.AsMultiPolygon()
		if !ok || multi.IsEmpty() {
			return nil, fmt.Errorf("boundary %q must be a nonempty Polygon or MultiPolygon", name)
		}
		id := stableID(area.datasetSlug(), "cra", sourceID)
		if area.datasetSlug() == "seattle" && name == "Capitol Hill" {
			id = "018f72ee-4d7a-7000-8000-000000000053"
		}
		var polygons [][][]coordinate
		for _, polygon := range multi.Dump() {
			var rings [][]coordinate
			for _, ring := range polygon.Coordinates() {
				rings = append(rings, sequenceCoordinates(ring))
			}
			polygons = append(polygons, rings)
		}
		result = append(result, boundary{neighborhood{id, sourceID, name, polygons}, shape})
	}
	slices.SortFunc(result, func(a, b boundary) int {
		x, xerr := strconv.ParseFloat(a.SourceID, 64)
		y, yerr := strconv.ParseFloat(b.SourceID, 64)
		switch {
		case xerr == nil && yerr != nil:
			return -1
		case xerr != nil && yerr == nil:
			return 1
		case xerr == nil && x < y:
			return -1
		case xerr == nil && x > y:
			return 1
		default:
			return strings.Compare(a.SourceID, b.SourceID)
		}
	})
	return result, nil
}

func boundaryID(raw json.RawMessage) (string, error) {
	var id string
	if json.Unmarshal(raw, &id) == nil && id != "" {
		return id, nil
	}
	numeric := string(raw)
	value, err := strconv.ParseFloat(numeric, 64)
	if err != nil || math.IsNaN(value) || math.IsInf(value, 0) {
		return "", fmt.Errorf("expected a string or numeric boundary ID")
	}
	if !strings.ContainsAny(numeric, ".eE") {
		return numeric, nil
	}
	return legacyFloat(value), nil
}

// Match the UUID namespace and coordinate number representation of the original
// dataset so previously saved coverage retains the same street identifiers.
func stableID(area, kind, key string) string {
	namespaceURL := [16]byte{0x6b, 0xa7, 0xb8, 0x11, 0x9d, 0xad, 0x11, 0xd1, 0x80, 0xb4, 0x00, 0xc0, 0x4f, 0xd4, 0x30, 0xc8}
	digest := sha1.Sum(append(namespaceURL[:], "noroadleft/"+area+"/"+kind+"/"+key...))
	digest[6] = digest[6]&0x0f | 0x50
	digest[8] = digest[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", digest[:4], digest[4:6], digest[6:8], digest[8:10], digest[10:16])
}

func legacyFloat(value float64) string {
	format := byte('f')
	if absolute := math.Abs(value); absolute != 0 && (absolute < 1e-4 || absolute >= 1e16) {
		format = 'e'
	}
	formatted := strconv.FormatFloat(value, format, -1, 64)
	if format == 'f' && !strings.Contains(formatted, ".") {
		formatted += ".0"
	}
	return formatted
}

func sequenceCoordinates(sequence geom.Sequence) []coordinate {
	coordinates := make([]coordinate, sequence.Length())
	for i := range coordinates {
		xy := sequence.GetXY(i)
		coordinates[i] = coordinate{xy.X, xy.Y}
	}
	return coordinates
}

func rounded(value, scale float64) float64 {
	return math.RoundToEven(value*scale) / scale
}

func roadKey(id, start, end int64, first, last coordinate) string {
	return fmt.Sprintf("[%d,[%d,%d],[%s,%s],[%s,%s]]", id, min(start, end), max(start, end),
		legacyFloat(first[0]), legacyFloat(first[1]), legacyFloat(last[0]), legacyFloat(last[1]))
}

func normalizeLine(coordinates []coordinate) float64 {
	for i, point := range coordinates {
		coordinates[i] = coordinate{rounded(point[0], 1e8), rounded(point[1], 1e8)}
	}
	for i, left := range coordinates[:len(coordinates)/2] {
		right := coordinates[len(coordinates)-1-i]
		if left != right {
			if left[0] > right[0] || (left[0] == right[0] && left[1] > right[1]) {
				slices.Reverse(coordinates)
			}
			break
		}
	}
	var length float64
	for i, a := range coordinates[:len(coordinates)-1] {
		b := coordinates[i+1]
		length += geodesic.WGS84.Inverse(a[1], a[0], b[1], b[0]).S12
	}
	return rounded(length, 1000)
}

func buildDataset(boundaries []boundary, network streetNetwork, slug, roadsRevision, boundariesRevision string) (dataset, error) {
	result := dataset{RoadDataRevision: roadsRevision, BoundaryDataRevision: boundariesRevision}
	items := make([]rtree.BulkItem, 0, len(boundaries))
	for i, boundary := range boundaries {
		result.Neighborhoods = append(result.Neighborhoods, boundary.neighborhood)
		box, _ := boundary.shape.Envelope().AsBox()
		items = append(items, rtree.BulkItem{Box: box, RecordID: i})
	}
	index := rtree.BulkLoad(items)
	roads := make(map[string]*roadSegment)
	for _, way := range network.ways {
		nodeUses := network.nodeUses
		if way.legacy {
			nodeUses = network.legacyNodeUses
		}
		first := 0
		for last := 1; last < len(way.nodes); last++ {
			if last < len(way.nodes)-1 && nodeUses[way.nodes[last]] < 2 {
				continue
			}
			nodeIDs := way.nodes[first : last+1]
			first = last
			xy := make([]float64, 0, 2*len(nodeIDs))
			for _, node := range nodeIDs {
				point := network.nodes[node]
				xy = append(xy, point[:]...)
			}
			line := geom.NewLineStringXY(xy...).AsGeometry()
			box, _ := line.Envelope().AsBox()
			err := index.RangeSearch(box, func(i int) error {
				boundary := boundaries[i]
				if !geom.Intersects(line, boundary.shape) {
					return nil
				}
				clipped, err := geom.Intersection(line, boundary.shape)
				if err != nil {
					return fmt.Errorf("clip OSM way %d to %s: %w", way.id, boundary.Name, err)
				}
				for _, part := range clipped.Dump() {
					line, ok := part.AsLineString()
					if !ok || line.IsEmpty() {
						continue
					}
					points := sequenceCoordinates(line.Coordinates())
					length := normalizeLine(points)
					if length <= 0 {
						continue
					}
					key := roadKey(way.id, nodeIDs[0], nodeIDs[len(nodeIDs)-1], points[0], points[len(points)-1])
					id := stableID(slug, "road", key)
					road := roads[id]
					if road == nil {
						road = &roadSegment{ID: id, WayID: way.id, WayVersion: way.version, Name: way.name,
							Class: way.class, Coordinates: points, LengthM: length, HasSidewalk: way.sidewalk}
						roads[id] = road
					}
					if !slices.Contains(road.NeighborhoodIDs, boundary.ID) {
						road.NeighborhoodIDs = append(road.NeighborhoodIDs, boundary.ID)
					}
				}
				return nil
			})
			if err != nil {
				return dataset{}, err
			}
		}
	}
	if len(roads) == 0 {
		return dataset{}, fmt.Errorf("dataset has no walking segments")
	}
	for _, road := range roads {
		slices.Sort(road.NeighborhoodIDs)
		result.Roads = append(result.Roads, road)
	}
	slices.SortFunc(result.Roads, func(a, b *roadSegment) int { return strings.Compare(a.ID, b.ID) })
	return result, nil
}

func (current *dataset) carryForwardCoverage(previous dataset) {
	current.AncestorRoadDataRevisions = append(slices.Clone(previous.AncestorRoadDataRevisions), previous.RoadDataRevision)
	previousRoads := make(map[string]*roadSegment, len(previous.Roads))
	for _, road := range previous.Roads {
		previousRoads[road.ID] = road
	}
	for _, road := range current.Roads {
		since := len(current.AncestorRoadDataRevisions)
		old := previousRoads[road.ID]
		if old != nil && old.LengthM == road.LengthM && slices.Equal(old.Coordinates, road.Coordinates) {
			since--
			if old.CoverageSinceRevision != nil {
				since = *old.CoverageSinceRevision
			}
		}
		road.CoverageSinceRevision = &since
	}
}

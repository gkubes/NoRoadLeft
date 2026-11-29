package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"slices"

	"github.com/peterstace/simplefeatures/geom"
	"github.com/qedus/osmpbf"
)

type streetWay struct {
	id               int64
	version          int32
	name, class      string
	sidewalk, legacy bool
	nodes            []int64
}

type streetNetwork struct {
	nodes                    map[int64]coordinate
	ways                     []streetWay
	nodeUses, legacyNodeUses map[int64]int
}

func readNetwork(path string, bounds geom.Envelope) (streetNetwork, error) {
	network := streetNetwork{nodes: make(map[int64]coordinate), nodeUses: make(map[int64]int), legacyNodeUses: make(map[int64]int)}
	file, err := os.Open(path)
	if err != nil {
		return streetNetwork{}, err
	}
	defer file.Close()
	decoder := osmpbf.NewDecoder(file)
	if err := decoder.Start(2); err != nil {
		return streetNetwork{}, err
	}
	// Collect eligible ways before resolving nodes to accept extracts whose
	// elements are not ordered by type.
	var ways []*osmpbf.Way
	for {
		element, err := decoder.Decode()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return streetNetwork{}, fmt.Errorf("decode OSM PBF: %w", err)
		}
		switch element := element.(type) {
		case *osmpbf.Node:
			// OSM coordinates have seven decimal places. Remove float noise
			// from the decoder before doing exact topology operations.
			network.nodes[element.ID] = coordinate{rounded(element.Lon, 1e7), rounded(element.Lat, 1e7)}
		case *osmpbf.Way:
			if len(element.NodeIDs) >= 2 && (eligible(element.Tags) || legacyEligible(element.Tags)) {
				ways = append(ways, element)
			}
		}
	}
	for _, way := range ways {
		if !wayIntersectsBounds(way.NodeIDs, network.nodes, bounds) {
			continue
		}
		legacy := legacyEligible(way.Tags)
		if legacy {
			for _, id := range way.NodeIDs {
				network.legacyNodeUses[id]++
			}
		}
		if eligible(way.Tags) {
			class := way.Tags["highway"]
			network.ways = append(network.ways, streetWay{way.ID, way.Info.Version, way.Tags["name"], class,
				walkingRoad(class) && hasSidewalk(way.Tags), legacy, way.NodeIDs})
			for _, id := range way.NodeIDs {
				network.nodeUses[id]++
			}
		}
	}
	return network, nil
}

func wayIntersectsBounds(ids []int64, nodes map[int64]coordinate, area geom.Envelope) bool {
	var envelope geom.Envelope
	for _, id := range ids {
		point, ok := nodes[id]
		if !ok {
			return false
		}
		envelope = envelope.ExpandToIncludeXY(geom.XY{X: point[0], Y: point[1]})
	}
	return envelope.Intersects(area)
}

func walkingRoad(class string) bool {
	return slices.Contains([]string{"primary", "secondary", "tertiary", "unclassified", "residential", "living_street", "service", "track"}, class)
}

func hasSidewalk(tags map[string]string) bool {
	for _, side := range []string{"left", "right"} {
		value, ok := tags["sidewalk:"+side]
		if !ok {
			value, ok = tags["sidewalk:both"]
		}
		if !ok {
			value = tags["sidewalk"]
			if value == "both" || value == side {
				return true
			}
		}
		if value == "yes" || value == "separate" {
			return true
		}
	}
	return false
}

func accessDenied(value string) bool {
	return slices.Contains([]string{"no", "private", "customers", "delivery"}, value)
}

func footAllowed(value string) bool {
	return slices.Contains([]string{"yes", "designated", "permissive"}, value)
}

func publicService(tags map[string]string) bool {
	return tags["service"] != "parking_aisle" && tags["service"] != "driveway"
}

func legacyEligible(tags map[string]string) bool {
	if accessDenied(tags["foot"]) || (accessDenied(tags["access"]) && !footAllowed(tags["foot"])) {
		return false
	}
	class := tags["highway"]
	switch class {
	case "service":
		return tags["name"] != "" && publicService(tags)
	case "pedestrian":
		return true
	default:
		return class != "track" && walkingRoad(class)
	}
}

func eligible(tags map[string]string) bool {
	class, foot := tags["highway"], tags["foot"]
	if tags["motorroad"] == "yes" || tags["area"] == "yes" || tags["footway"] == "sidewalk" || accessDenied(foot) {
		return false
	}
	if foot == "use_sidepath" {
		return walkingRoad(class) && hasSidewalk(tags)
	}
	if accessDenied(tags["access"]) && !footAllowed(foot) {
		return false
	}
	switch class {
	case "cycleway", "bridleway":
		return footAllowed(foot)
	case "footway", "path", "pedestrian", "steps":
		return true
	case "service":
		return publicService(tags)
	default:
		return walkingRoad(class)
	}
}

// Command geo-refresh checks geographic sources and stages updated map snapshots.
package main

import (
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"time"

	"github.com/peterstace/simplefeatures/geom"
)

// Increment this when map-building behavior changes so unchanged inputs rebuild.
const builderRevision = "go-v1"

type areaConfig struct {
	Slug                 string `json:"slug"`
	BoundaryURL          string `json:"boundaryURL"`
	RoadURL              string `json:"roadURL"`
	BoundaryIDProperty   string `json:"boundaryIdProperty"`
	BoundaryNameProperty string `json:"boundaryNameProperty"`
}

var (
	slugPattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	sourceHTTP  = &http.Client{Timeout: 2 * time.Minute}
)

func main() {
	log.SetFlags(0)
	flag.Usage = func() {
		fmt.Fprintln(flag.CommandLine.Output(), "Usage: geo-refresh CONFIG OUTPUT_DIR BASELINE_DIR")
		fmt.Fprintln(flag.CommandLine.Output(), "       geo-refresh map-context SNAPSHOT OUTPUT_JSON")
	}
	flag.Parse()
	if flag.NArg() == 3 {
		args := flag.Args()
		var err error
		if args[0] == "map-context" {
			err = writeMapContext(args[1], args[2])
		} else {
			err = refreshAreas(args[0], args[1], args[2])
		}
		if err != nil {
			log.Fatal(err)
		}
		return
	}
	flag.Usage()
	os.Exit(2)
}

func refreshAreas(configPath, output, baselines string) error {
	config, err := os.ReadFile(configPath)
	if err != nil {
		return err
	}
	var areas []areaConfig
	if err := json.Unmarshal(config, &areas); err != nil {
		return fmt.Errorf("read area configuration: %w", err)
	}
	if len(areas) == 0 {
		return fmt.Errorf("configure at least one area")
	}
	seen := make(map[string]bool)
	for _, area := range areas {
		if !slugPattern.MatchString(area.Slug) || seen[area.Slug] {
			return fmt.Errorf("area slug must be valid and unique: %q", area.Slug)
		}
		if area.BoundaryURL == "" || area.RoadURL == "" || area.BoundaryIDProperty == "" || area.BoundaryNameProperty == "" {
			return fmt.Errorf("%s: both source URLs and boundary property names are required", area.Slug)
		}
		seen[area.Slug] = true
	}
	if err := os.MkdirAll(output, 0755); err != nil {
		return err
	}
	var failures []error
	for _, area := range areas {
		if err := refresh(area, output, baselines); err != nil {
			failures = append(failures, fmt.Errorf("%s: %w", area.Slug, err))
		}
	}
	return errors.Join(failures...)
}

func refresh(area areaConfig, output, baselines string) error {
	name := area.Slug + ".json.gz"
	candidate := filepath.Join(output, name)
	baseline, err := readOptionalSnapshot(filepath.Join(baselines, name))
	if err != nil {
		return fmt.Errorf("read baseline: %w", err)
	}

	work, err := os.MkdirTemp(output, "."+area.Slug+"-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(work)
	boundaryPath := filepath.Join(work, "boundaries.geojson")
	roadsPath := filepath.Join(work, "roads.osm.pbf")
	boundaryHash, err := download(area.BoundaryURL, boundaryPath)
	if err != nil {
		return fmt.Errorf("download boundaries: %w", err)
	}
	roadHash, err := download(area.RoadURL, roadsPath)
	if err != nil {
		return fmt.Errorf("download roads: %w", err)
	}
	boundaryKey, err := json.Marshal([3]string{boundaryHash, area.BoundaryIDProperty, area.BoundaryNameProperty})
	if err != nil {
		return err
	}
	boundaryRevision := revision(area.Slug, string(boundaryKey))
	roadRevision := revision(area.Slug, roadHash+"/"+boundaryRevision+"/"+builderRevision)
	existing, err := readOptionalSnapshot(candidate)
	if err != nil {
		return fmt.Errorf("read candidate: %w", err)
	}
	var existingBaseline string
	if ancestors := existing.AncestorRoadDataRevisions; len(ancestors) > 0 {
		existingBaseline = ancestors[len(ancestors)-1]
	}
	if baseline.RoadDataRevision == roadRevision ||
		(existing.RoadDataRevision == roadRevision && existingBaseline == baseline.RoadDataRevision) {
		log.Printf("%s: sources unchanged", area.Slug)
		return nil
	}

	raw, err := os.ReadFile(boundaryPath)
	if err != nil {
		return err
	}
	boundaries, err := readBoundaries(raw, area)
	if err != nil {
		return err
	}
	var bounds geom.Envelope
	for _, boundary := range boundaries {
		bounds = bounds.ExpandToIncludeEnvelope(boundary.shape.Envelope())
	}
	network, err := readNetwork(roadsPath, bounds)
	if err != nil {
		return err
	}
	data, err := buildDataset(boundaries, network, area.Slug, roadRevision, boundaryRevision)
	if err != nil {
		return err
	}
	if baseline.RoadDataRevision != "" {
		data.carryForwardCoverage(baseline)
	}
	if err := writeAtomic(candidate, func(w io.Writer) error {
		archive := gzip.NewWriter(w)
		return errors.Join(json.NewEncoder(archive).Encode(data), archive.Close())
	}); err != nil {
		return err
	}
	log.Printf("%s: published %s with %d segments", area.Slug, roadRevision, len(data.Roads))
	return nil
}

func revision(slug, value string) string {
	hash := sha256.Sum256([]byte(value))
	return fmt.Sprintf("%s-%x", slug, hash[:8])
}

func download(source, destination string) (string, error) {
	input, err := openSource(source)
	if err != nil {
		return "", err
	}
	defer input.Close()
	output, err := os.Create(destination)
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	_, copyErr := io.Copy(io.MultiWriter(output, hash), input)
	if err := errors.Join(copyErr, output.Close()); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func openSource(source string) (io.ReadCloser, error) {
	u, err := url.Parse(source)
	if err != nil {
		return nil, err
	}
	switch u.Scheme {
	case "file":
		if u.Host != "" || !filepath.IsAbs(u.Path) {
			return nil, fmt.Errorf("local source must be an absolute file URL")
		}
		return os.Open(u.Path)
	case "http", "https":
		response, err := sourceHTTP.Get(source)
		if err != nil {
			return nil, err
		}
		if response.StatusCode != http.StatusOK {
			response.Body.Close()
			return nil, fmt.Errorf("HTTP %s", response.Status)
		}
		return response.Body, nil
	default:
		return nil, fmt.Errorf("unsupported source URL scheme %q", u.Scheme)
	}
}

func readOptionalSnapshot(path string) (dataset, error) {
	data, err := readSnapshot(path)
	if errors.Is(err, os.ErrNotExist) {
		return dataset{}, nil
	}
	return data, err
}

func readSnapshot(path string) (dataset, error) {
	file, err := os.Open(path)
	if err != nil {
		return dataset{}, err
	}
	defer file.Close()
	archive, err := gzip.NewReader(file)
	if err != nil {
		return dataset{}, err
	}
	defer archive.Close()
	var data dataset
	if err := json.NewDecoder(archive).Decode(&data); err != nil {
		return dataset{}, err
	}
	if _, err := io.Copy(io.Discard, archive); err != nil {
		return dataset{}, err
	}
	if data.RoadDataRevision == "" {
		return dataset{}, fmt.Errorf("snapshot has no road revision")
	}
	return data, nil
}

func writeAtomic(path string, write func(io.Writer) error) error {
	temporary, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+"-")
	if err != nil {
		return err
	}
	defer os.Remove(temporary.Name())
	if err := errors.Join(write(temporary), temporary.Chmod(0644), temporary.Close()); err != nil {
		return err
	}
	return os.Rename(temporary.Name(), path)
}

func writeMapContext(snapshot, output string) error {
	data, err := readSnapshot(snapshot)
	if err != nil {
		return err
	}
	context := struct {
		Type        string         `json:"type"`
		Coordinates [][]coordinate `json:"coordinates"`
	}{Type: "MultiLineString", Coordinates: [][]coordinate{}}
	for _, road := range data.Roads {
		if !slices.Contains([]string{"primary", "secondary", "tertiary"}, road.Class) {
			continue
		}
		line := make([]coordinate, len(road.Coordinates))
		for i, point := range road.Coordinates {
			line[i] = coordinate{contextCoordinate(point[0]), contextCoordinate(point[1])}
		}
		context.Coordinates = append(context.Coordinates, line)
	}
	return writeAtomic(output, func(w io.Writer) error { return json.NewEncoder(w).Encode(context) })
}

// Format before parsing to round the original binary value at half increments,
// preserving the numeric output of the previous basemap builder.
func contextCoordinate(value float64) float64 {
	rounded, _ := strconv.ParseFloat(strconv.FormatFloat(value, 'f', 5, 64), 64)
	return rounded
}

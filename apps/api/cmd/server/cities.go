package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
)

type cityDataset struct {
	City
	BoundarySource string `json:"boundarySource"`
	Snapshot       string `json:"snapshot"`
}

type cityCatalog struct {
	cities        []*geography
	byID          map[string]*geography
	neighborhoods map[string]*area
	roadCities    map[string]*geography
}

func loadCities(assets fs.FS) (*cityCatalog, error) {
	manifest, err := fs.ReadFile(assets, "assets/cities.json")
	if err != nil {
		return nil, err
	}
	var configs []cityDataset
	if err := json.Unmarshal(manifest, &configs); err != nil {
		return nil, err
	}
	if len(configs) == 0 {
		return nil, fmt.Errorf("city catalog is empty")
	}
	catalog := &cityCatalog{
		byID: make(map[string]*geography), neighborhoods: make(map[string]*area),
		roadCities: make(map[string]*geography),
	}
	ids := make(map[string]bool)
	slugs := make(map[string]bool)
	snapshots := make(map[string]bool)
	for _, config := range configs {
		if config.ID == "" || ids[config.ID] || config.Slug == "" || slugs[config.Slug] ||
			config.Name == "" || len(config.CountryCode) != 2 || config.BoundarySource == "" ||
			path.Base(config.Snapshot) != config.Snapshot || !strings.HasSuffix(config.Snapshot, ".json.gz") || snapshots[config.Snapshot] {
			return nil, fmt.Errorf("invalid or duplicate city entry %q", config.Slug)
		}
		ids[config.ID] = true
		slugs[config.Slug] = true
		snapshots[config.Snapshot] = true
		city, err := loadGeography(assets, config)
		if errors.Is(err, fs.ErrNotExist) {
			// A newly configured city can be refreshed before a snapshot is bundled.
			continue
		}
		if err != nil {
			return nil, fmt.Errorf("load city %q: %w", config.Slug, err)
		}
		for id, area := range city.areas {
			if catalog.neighborhoods[id] != nil {
				return nil, fmt.Errorf("duplicate neighborhood ID %q in city %q", id, city.Slug)
			}
			catalog.neighborhoods[id] = area
		}
		for id := range city.streets {
			if catalog.roadCities[id] != nil {
				return nil, fmt.Errorf("duplicate road ID %q in city %q", id, city.Slug)
			}
			catalog.roadCities[id] = city
		}
		catalog.byID[city.ID] = city
		catalog.cities = append(catalog.cities, city)
	}
	if len(catalog.cities) == 0 {
		return nil, fmt.Errorf("city catalog contains no bundled snapshots")
	}
	return catalog, nil
}

var bundledCities = func() *cityCatalog {
	catalog, err := loadCities(geographyAssets)
	if err != nil {
		panic(err)
	}
	return catalog
}()

func (catalog *cityCatalog) roadRevisions() map[string]string {
	revisions := make(map[string]string, len(catalog.cities))
	for _, city := range catalog.cities {
		revisions[city.ID] = city.RoadDataRevision
	}
	return revisions
}

func (catalog *cityCatalog) upgradeCoverage(snapshot *explorationSnapshot) error {
	current := catalog.roadRevisions()
	if maps.Equal(snapshot.RoadDataRevisions, current) {
		return nil
	}
	ancestors := make(map[string]int, len(catalog.cities))
	for _, city := range catalog.cities {
		previous := snapshot.RoadDataRevisions[city.ID]
		if snapshot.RoadDataRevisions == nil && city.ID == seattleID {
			previous = snapshot.LegacySeattleRevision
		}
		if previous == "" || previous == city.RoadDataRevision {
			continue
		}
		revision := slices.Index(city.AncestorRoadDataRevisions, previous)
		if revision < 0 {
			return fmt.Errorf("unsupported exploration road-data revision %q for city %q", previous, city.Slug)
		}
		ancestors[city.ID] = revision
	}
	removeChanged := func(id string, _ []interval) bool {
		city := catalog.roadCities[id]
		if city == nil {
			return true
		}
		revision, changed := ancestors[city.ID]
		return changed && city.streets[id].CoverageSinceRevision > revision
	}
	maps.DeleteFunc(snapshot.Coverage, removeChanged)
	for _, record := range snapshot.Imports {
		maps.DeleteFunc(record.Matches, removeChanged)
	}
	snapshot.RoadDataRevisions = current
	snapshot.LegacySeattleRevision = ""
	return nil
}

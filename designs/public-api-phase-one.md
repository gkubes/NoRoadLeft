# Phase One Public API

## Scope

Phase one provides the backend contract needed to:

1. list Seattle neighborhoods and their boundaries;
2. expose walkable OpenStreetMap road segments;
3. import a GPX activity and map its track to those segments; and
4. return explored roads and length-weighted neighborhood completion.

The API does not include recording, routing, Garmin integration, achievements, social features, or map-tile hosting. It is an app-facing API, not an unauthenticated public data service. Progress and imports belong to the authenticated user, even if the first deployment temporarily supplies one configured local user.

## Geographic Decisions

### Neighborhoods

Use the City of Seattle's 53 Community Reporting Areas (CRAs) as phase-one neighborhoods. CRAs are non-overlapping reporting areas constructed from census geography. Seattle explicitly notes that neighborhood definitions vary and may not match local usage, so the API calls these resources `neighborhoods` while also returning `boundarySource: "seattle_cra"` and a source version.

The neighborhood dataset is imported and versioned separately from OSM. Store its original source identifier, name, source revision, geometry, and import timestamp. Reproject source data to WGS 84 (`EPSG:4326`) at ingestion for API output and retain an appropriate projected PostGIS geometry for distance calculations.

References:

- [Seattle neighborhood geography](https://www.seattle.gov/planning-and-community-development/population-and-demographics/about-seattle)
- [Seattle Community Reporting Areas](https://seattle.gov/planning-and-community-development/population-and-demographics/neighborhood-snapshots)

### Roads

OSM ways are source records, not public road-segment identifiers. During ingestion, split eligible ways at graph intersections and neighborhood boundaries. Every resulting `RoadSegment` receives an internal immutable UUID. Most segments belong to one neighborhood; a street that lies on a shared boundary may belong to both adjacent neighborhoods so completing that boundary street counts toward both objectives. Citywide totals deduplicate shared segments. Retain OSM way ID, OSM version, tags, and import revision as provenance.

The initial eligibility policy is “publicly walkable street centerlines”:

- include ordinary street classes such as `primary`, `secondary`, `tertiary`, `unclassified`, `residential`, `living_street`, and `pedestrian` when foot access is allowed;
- include named `service` roads when foot access is allowed, but exclude parking aisles, driveways, and private access;
- exclude `motorway`, `motorway_link`, construction, proposed roads, and ways with denied/private foot access;
- do not count separately mapped sidewalks alongside an already counted street centerline;
- defer trails, park paths, stairs, and crossings to a later explicit “paths” objective.

Keep this policy versioned. A road-data revision records both the OSM snapshot and eligibility-policy version so a future policy change can trigger a controlled recomputation.

OSM data is loaded in a background administrative process from an extract and refreshed as a dataset. User-facing requests never proxy the OSM editing API, Overpass, or public tile servers. OSM requires attribution, and its core editing API is not intended for bulk read-only application use.

References:

- [OSM highway classification](https://wiki.openstreetmap.org/wiki/Key%3Ahighway)
- [OSM API usage policy](https://operations.osmfoundation.org/policies/api/)
- [OSM tile usage policy](https://operations.osmfoundation.org/policies/tiles/)

## Progress Semantics

Progress is length-weighted rather than segment-count-weighted so short graph fragments do not distort neighborhood completion.

```text
completionPercent = 100 * exploredEligibleLengthM / totalEligibleLengthM
```

Map matching produces covered intervals along each road segment. Intervals accumulate across activities and are unioned per user and segment. This preserves partial progress and prevents overlapping or duplicate walks from increasing progress twice.

A segment has one of three display states:

- `unvisited`: no accepted matched coverage;
- `partial`: accepted coverage exists but is less than 90% of segment length; or
- `completed`: accepted coverage is at least 90% of segment length.

The 90% threshold absorbs ordinary GPS loss near intersections. Store the threshold as a policy version rather than hard-coding it into persisted results. Neighborhood `completionPercent` uses actual unioned coverage, not the binary segment state.

## API Conventions

- Base path: `/api/v1`
- Media type: JSON, except GPX upload uses `multipart/form-data`
- Geographic output: GeoJSON in WGS 84, longitude before latitude
- Identifiers: opaque UUID strings; names and OSM IDs are never identifiers
- Distances: meters, with fields suffixed by `M`
- Timestamps: RFC 3339 UTC
- Long collections: cursor pagination with `limit` and `cursor`
- Errors: Huma's standard structured error response
- Authentication: bearer authentication; user-scoped resources derive identity from the token and never accept another user's ID
- Idempotency: GPX content hash prevents duplicate activity credit; clients may additionally send `Idempotency-Key`
- Data revision: geographic responses include `roadDataRevision` and `boundaryDataRevision`

## Resources and Endpoints

### Cities

#### `GET /api/v1/cities`

Lists supported cities. Phase one returns Seattle only.

```json
{
  "items": [
    {
      "id": "01J...",
      "slug": "seattle-wa",
      "name": "Seattle",
      "region": "WA",
      "countryCode": "US",
      "neighborhoodCount": 53
    }
  ]
}
```

#### `GET /api/v1/cities/{cityId}`

Returns city metadata, its bounding box, and current geographic data revisions.

### Neighborhoods

#### `GET /api/v1/cities/{cityId}/neighborhoods`

Returns a GeoJSON `FeatureCollection` of neighborhood boundaries with the current user's progress summary. Support an optional `bbox=minLon,minLat,maxLon,maxLat` filter for map viewports.

Each feature contains:

```json
{
  "type": "Feature",
  "id": "01J...",
  "geometry": { "type": "MultiPolygon", "coordinates": [] },
  "properties": {
    "name": "Capitol Hill",
    "boundarySource": "seattle_cra",
    "completionPercent": 12.34,
    "exploredLengthM": 5021.8,
    "totalEligibleLengthM": 40695.2
  }
}
```

#### `GET /api/v1/neighborhoods/{neighborhoodId}`

Returns one neighborhood's metadata, boundary, and current-user progress. This is the canonical detailed completion response.

### Roads and map display

#### `GET /api/v1/neighborhoods/{neighborhoodId}/roads`

Returns road segments as a GeoJSON `FeatureCollection`. This endpoint supplies the explored/unexplored overlay, not the basemap.

Query parameters:

- `bbox`: optional viewport filter;
- `status`: repeatable `unvisited`, `partial`, or `completed` filter;
- `limit`: defaults to 2,000 and is capped at 5,000; and
- `cursor`: continuation token.

Each feature includes `roadSegmentId`, `name`, `class`, `lengthM`, `status`, `coveredLengthM`, and `coveragePercent`. It does not expose all raw OSM tags.

Use `ETag` and `If-None-Match`. The ETag changes when the road-data revision or user's exploration revision changes.

### GPX imports and activities

#### `POST /api/v1/activity-imports`

Accepts one GPX file as multipart field `file`. The server validates XML structure, size, point count, timestamps, and geographic bounds before persisting an import. Return `202 Accepted` because map matching is asynchronous.

```json
{
  "id": "01J...",
  "status": "queued",
  "duplicate": false,
  "createdAt": "2026-08-22T18:00:00Z"
}
```

If the normalized track hash has already been successfully imported by the same user, return `200 OK` with the existing import ID and `duplicate: true`. Duplicate imports never award progress twice.

Initial safety limits:

- maximum upload size: 25 MiB;
- maximum track points: 250,000;
- reject XML external entities and unsupported archive formats; and
- retain the original GPX only long enough for recovery/debugging according to a documented retention setting.

#### `GET /api/v1/activity-imports/{importId}`

Returns processing state: `queued`, `processing`, `completed`, or `failed`.

A completed response contains the resulting `activityId`, accepted/rejected point counts, matched length, newly explored length, affected neighborhood summaries, and warnings. A failed response contains a stable machine-readable failure code and safe message.

#### `GET /api/v1/activities/{activityId}`

Returns activity metadata and the map-matching summary. It does not return the raw GPS track by default. Include affected neighborhoods and matched/newly explored lengths so the client can present an import result.

#### `GET /api/v1/activities/{activityId}/matched-roads`

Returns the activity's accepted matched road geometry as GeoJSON for debugging and an eventual activity-detail map. This is distinct from cumulative progress.

## Import and Read Flow

```text
GPX upload
  -> validate and normalize
  -> hash for duplicate detection
  -> persist immutable activity track
  -> enqueue map matching
  -> match points to eligible road graph
  -> reject low-confidence matches
  -> merge covered segment intervals
  -> update user exploration revision
  -> recompute affected neighborhood summaries
  -> mark import completed
```

Progress writes and the final `completed` import status must commit atomically. A worker retry must be idempotent. Reads continue returning the last completed exploration revision while an import is processing.

## Core Persistence Model

- `cities`: supported city metadata and bounds
- `boundary_data_revisions`: source and import provenance
- `neighborhoods`: versioned boundary geometry and source identity
- `road_data_revisions`: OSM snapshot and eligibility-policy version
- `road_segments`: internal ID, source provenance, graph endpoints, geometry, class, and length
- `neighborhood_road_segments`: neighborhood membership, including shared boundary streets
- `users`: progress owner
- `activities`: normalized immutable track metadata and content hash
- `activity_imports`: upload and processing state
- `activity_segment_matches`: activity-to-segment covered intervals and confidence
- `user_segment_coverage`: unioned intervals and covered length per user and segment
- `user_neighborhood_progress`: cached summary keyed by user, neighborhood, and exploration revision

Place raw or detailed track geometry in a table with a stricter retention policy than derived progress. Never log GPX content or precise coordinates.

## Map-Matching Rules for Phase One

The matcher must use a deterministic road-data revision for an entire activity. Candidate selection considers distance, GPS accuracy when present, heading, continuity, and legal connectivity. Do not mark ambiguous or low-confidence samples explored merely because they are nearby.

Persist enough evidence to reproduce a result: matcher version, road-data revision, per-segment confidence, covered interval, and rejection warnings. Initial tests must cover parallel roads, divided roads, switchbacks, GPS drift, sparse samples, stopped points, out-and-back tracks, neighborhood-boundary crossings, and repeated imports.

Thresholds for candidate radius, confidence, and sampling gaps require validation against representative Seattle tracks before they become API guarantees.

## OpenAPI Organization

Register every application endpoint through Huma and use these tags:

- `cities`
- `neighborhoods`
- `roads`
- `activity-imports`
- `activities`

Transport structs remain separate from PostGIS/sqlc models. GeoJSON shapes should have named reusable schemas. Every operation needs a unique `operationId`, examples, documented error responses, and explicit response status.

The generated contract remains available at `/openapi.json`, `/openapi.yaml`, and `/docs`. The deterministic committed artifact described in the application stack is added when these operations are implemented.

## Explicit Phase-One Non-Goals

- map raster or vector tile hosting;
- live phone GPS recording endpoints;
- deleting or manually editing matched progress;
- route generation and GPX export;
- Garmin OAuth or synchronization;
- achievements, goals beyond neighborhood completion, or social comparison;
- historical progress charts; and
- arbitrary cities or user-defined neighborhood boundaries.

## Delivery Order

1. Add PostGIS, migrations, and Seattle CRA import.
2. Add the versioned OSM extract pipeline and deterministic road segmentation.
3. Implement city, neighborhood, and road read endpoints against an empty user-progress state.
4. Implement GPX validation, normalization, duplicate detection, and asynchronous import state.
5. Implement map matching and interval-based exploration persistence.
6. Add activity result and cumulative progress reads.
7. Export and commit OpenAPI, then add contract-drift validation in CI.

## Phase-One Acceptance Criteria

- All 53 Seattle CRAs are returned as non-overlapping neighborhood objectives with versioned source metadata.
- Every eligible road segment has one internal stable ID and belongs to at least one neighborhood; boundary membership is deterministic.
- Road results are viewport-filterable GeoJSON and expose cumulative user state.
- Uploading a valid Seattle GPX returns `202` and eventually reaches `completed` or a diagnosable `failed` state.
- Re-uploading the same activity does not change progress.
- One activity crossing several neighborhoods updates all of them.
- Neighborhood percentages are reproducible from stored segment coverage and never exceed 100%.
- Low-confidence GPS matches do not award progress.
- Geographic responses carry data revisions and support cache validation.
- The implemented Huma operations generate a complete OpenAPI 3.1 contract.

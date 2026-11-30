# Public API Registry

This document is the living inventory and change log for NoRoadLeft's app-facing public API. Update it in the same pull request whenever an endpoint, request or response schema, status code, authentication rule, or public behavior changes.

Detailed phase-one design decisions remain in [public-api-phase-one.md](public-api-phase-one.md). The generated OpenAPI document is the authoritative machine-readable contract once an endpoint is implemented; this file records intent, implementation status, and contract history.

## Contract Locations

When the service is running:

- interactive documentation: `GET /docs`
- OpenAPI 3.1 JSON: `GET /openapi.json`
- OpenAPI 3.1 YAML: `GET /openapi.yaml`

Application endpoints use the `/api/v1` base path. `/docs`, `/openapi.*`, `/schemas/*`, and `/metrics` are service-support routes rather than versioned application endpoints.

## Status Definitions

- `Implemented`: registered through Huma, included in generated OpenAPI, and covered by an automated test.
- `Planned`: accepted for the current phase but not yet implemented.
- `Proposed`: under discussion and not part of the committed contract.
- `Deprecated`: still available temporarily with a documented replacement and removal target.
- `Removed`: no longer available; retained only in the change log.

## Implemented Endpoints

| Method | Path | Operation ID | Authentication | Purpose |
| --- | --- | --- | --- | --- |
| `GET` | `/api/v1/cities` | `list-cities` | Bearer | List supported cities. |
| `GET` | `/api/v1/cities/{cityId}` | `get-city` | Bearer | Return city metadata, bounds, and data revisions. |
| `GET` | `/api/v1/cities/{cityId}/neighborhoods` | `list-city-neighborhoods` | Bearer | Return neighborhood GeoJSON and user progress. |
| `GET` | `/api/v1/neighborhoods/{neighborhoodId}` | `get-neighborhood` | Bearer | Return one neighborhood boundary and progress summary. |
| `GET` | `/api/v1/neighborhoods/{neighborhoodId}/roads` | `list-neighborhood-roads` | Bearer | Return viewport-filterable road GeoJSON with exploration state. |
| `POST` | `/api/v1/activity-imports` | `create-activity-import` | Bearer | Upload a GPX file and enqueue map matching. |
| `GET` | `/api/v1/activity-imports/{importId}` | `get-activity-import` | Bearer | Poll GPX validation and map-matching status. |
| `GET` | `/api/v1/activities/{activityId}` | `get-activity` | Bearer | Return an imported activity and progress summary. |
| `GET` | `/api/v1/activities/{activityId}/matched-roads` | `get-activity-matched-roads` | Bearer | Return accepted matched road geometry as GeoJSON. |
| `POST` | `/api/v1/walk-sharing/invites` | `create-walk-sharing-invite` | Bearer or session | Create a private, expiring invite for one walk, past walks, future walks, or both. |
| `POST` | `/api/v1/walk-sharing/invites/preview` | `preview-walk-sharing-invite` | Bearer or session | Preview an invite without claiming it. |
| `POST` | `/api/v1/walk-sharing/invites/accept` | `accept-walk-sharing-invite` | Bearer or session | Claim a private invite for the signed-in account. |
| `GET` | `/api/v1/walk-sharing/invites` | `list-walk-sharing-invites` | Bearer or session | List your outgoing invites. |
| `POST` | `/api/v1/walk-sharing/invites/{inviteId}/confirm` | `confirm-walk-sharing-invite` | Bearer or session | Confirm the person who accepted a history or future-walk invite. |
| `DELETE` | `/api/v1/walk-sharing/invites/{inviteId}` | `cancel-walk-sharing-invite` | Bearer or session | Cancel an open invite or pending claim. |
| `GET` | `/api/v1/walk-sharing/connections` | `list-walk-sharing-connections` | Bearer or session | List your own sharing connections. |
| `DELETE` | `/api/v1/walk-sharing/connections/{connectionId}` | `stop-sharing-with-recipient` | Bearer or session | Revoke one outgoing connection and its past and future walk sharing. |
| `POST` | `/api/v1/walk-sharing/shares` | `create-walk-share` | Bearer or session | Give a connected recipient credit for one completed walk. |
| `GET` | `/api/v1/walk-sharing/shares` | `list-walk-shares` | Bearer or session | List walks you shared or received. |
| `DELETE` | `/api/v1/walk-sharing/shares/{shareId}` | `delete-walk-share` | Bearer or session | Remove a walk from shared progress. |
| `PUT` | `/api/v1/walk-sharing/connections/{connectionId}/auto-share` | `set-walk-auto-sharing` | Bearer or session | Pause or resume an approved outgoing rule. |
| `DELETE` | `/api/v1/walk-sharing/connections/{connectionId}/auto-share` | `withdraw-walk-auto-sharing` | Bearer or session | Withdraw approval for incoming automatic shares. |
| `GET` | `/api/v1/walk-sharing/history-shares/preview` | `preview-walk-history-share` | Bearer or session | Count your eligible historical walks. |
| `POST` | `/api/v1/walk-sharing/history-shares` | `create-walk-history-share` | Bearer or session | Share your eligible history with a connected recipient. |
| `GET` | `/api/v1/walk-sharing/history-shares/{historyShareId}` | `get-walk-history-share` | Bearer or session | Read the outcome of a history share. |

## City datasets and activity matching

The city catalog lists the datasets the API serves. Neighborhood collections use
the selected city's revisions, and neighborhood and road IDs are unique across
the catalog. The city parameter is required only on city-scoped reads.

GPX imports and Garmin activities use track coordinates for matching. A track can
credit streets in multiple cities, and a valid track outside coverage can
complete with zero matched roads. Where city datasets overlap, each sample pair
credits at most one road, using the lowest accepted match score. The matched-roads
response includes a `cityRevisions` object keyed by city ID for the datasets
represented in its features. A track with no matches returns empty features and
an empty revision object.

## Planned Phase-One Endpoints

All currently defined phase-one endpoints are implemented. Future additions will be listed here before implementation.

## Public Contract Conventions

- JSON is the default representation; GPX uploads use `multipart/form-data`.
- Geographic responses use GeoJSON in WGS 84 with longitude before latitude.
- Public identifiers are opaque strings. Names and OSM IDs are not resource identifiers.
- Distances use meters and fields ending in `M`.
- Timestamps use RFC 3339 UTC.
- User-scoped resources derive the user from bearer authentication and never accept another user's ID in the path or body.
- Long collections use cursor pagination with `limit` and `cursor`.
- Huma's structured error response is used consistently.
- Geographic reads expose road and boundary data revisions.
- GPX imports are asynchronous and content-hash idempotent.

## Change Policy

Changes within `/api/v1` must remain backward-compatible. Additive response fields and new optional query parameters are allowed. Removing or renaming fields, changing their meaning or type, making optional input required, or changing successful status codes requires a new API version unless a field was explicitly experimental.

For every public API change:

1. update or add the Huma operation and transport structs;
2. update behavioral tests;
3. regenerate and review the OpenAPI contract;
4. update the endpoint inventory above; and
5. append a dated entry below.

Do not rewrite old change-log entries. Corrections should be recorded as a new entry.

## Change Log

### 2026-08-22

- Added `GET /api/v1/hello` as the initial smoke-test endpoint.
- Exposed Huma-generated documentation and contracts at `/docs`, `/openapi.json`, and `/openapi.yaml`.
- Recorded the planned phase-one city, neighborhood, road-progress, GPX-import, and activity endpoints.
- Established `/api/v1` compatibility, GeoJSON, measurement, authentication, pagination, revision, and change-log conventions.
- Established that public request constraints must use Huma validation annotations so runtime validation and the generated OpenAPI contract remain aligned.
- Implemented the v1 city, neighborhood, road, activity-import, and activity transport contracts with bearer authentication and Huma validation. The current service uses deterministic in-memory data while the PostGIS ingestion and map-matching layers are built.
- Removed the temporary `GET /api/v1/hello` smoke-test endpoint; service health is available through the standard support routes and deployment checks.

### Seattle Map View

- Replaced the geographic stubs with the versioned Seattle snapshot and exposed length-weighted progress and paginated street overlays.
- Connected asynchronous GPX imports to the v1 matcher and added atomic local-file persistence for completed imports. The normalized track hash drives duplicate detection.
- Added deterministic Huma OpenAPI export and contract drift checks.

### Google authentication

- Added optional Google OpenID Connect bearer authentication for the configured Google account on all v1 operations. The default API-token mode supports existing private installs.


### 2026-11-29

- Added private invite links, one-time and historical walk shares, and recipient-approved automatic sharing. Invite tokens expire after seven days and are stored as digests.
- Added optional multipart `keepPrivate` to GPX imports. Historical sharing skips those walks. Automatic sharing follows the time an activity is imported, including Garmin activities recorded earlier.
- Added `progressWithSharedWalks` to neighborhood properties. Combined progress merges matched intervals from personal and shared walks so overlaps count once. Existing progress fields preserve personal coverage.
- Apply history shares atomically and report the completed result. Imports already matching at the history cutoff contribute once their matching succeeds.

- Use Google display names for new walk invites and acceptance. Existing sessions can refresh their names by signing in again. Older clients can still send the deprecated name field, which the server ignores.
- Let senders revoke all past and future shares for a named recipient.

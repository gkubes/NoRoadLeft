# NoRoadLeft

NoRoadLeft is a mobile walking exploration app that turns a neighborhood into a completion game. Instead of finding the shortest route, it encourages people to walk streets they have not explored before.

The map distinguishes visited and unvisited road segments. Walk data can come from live phone GPS recording or an activity recorded on a Garmin watch. NoRoadLeft matches each track to nearby streets, and progress accumulates over time so users can fill in neighborhoods and measure how much they have explored.

The intended walking experience requires minimal interaction: start a walk, put the phone away, explore, and review the updated map afterward.

## MVP Scope

- Display nearby streets using OpenStreetMap data.
- Record walks using the phone's GPS.
- Import walks recorded on a Garmin watch.
- Match recorded tracks to street segments.
- Persist which segments have been explored.
- Visually distinguish explored and unexplored roads.
- Report neighborhood completion and unique miles walked.
- Suggest exploration-weighted routes for a requested distance.
- Export suggested routes as Garmin-compatible GPX files with navigation cues.

## Routing Concept

Streets can be represented as a graph whose edges correspond to walkable road segments. Unexplored edges receive a greater reward than previously visited edges. A future route planner can search this graph for a loop near a requested distance while balancing:

- unexplored distance;
- return distance to the starting point;
- total route length;
- sidewalk and walkability constraints;
- repeated segments.

For example, a user could request a three-mile loop and receive a route that spends as much of that distance as practical on new streets. The resulting route can be exported as GPX, imported onto a Garmin watch, and used for turn guidance while walking.

## Activity Sources and Route Export

Phone and Garmin recordings should feed the same normalized track-processing pipeline. Source-specific adapters are responsible for parsing timestamps, coordinates, elevation, and accuracy metadata before map matching. Duplicate imports must not count the same walk twice.

GPX exports should contain an ordered route geometry plus the route points or course metadata needed for compatible Garmin devices to provide navigation prompts. The exact Garmin import or synchronization method will be selected during implementation; the domain model should not depend on one vendor API.

## Future Ideas

- Neighborhood completion percentages
- Fog-of-war map visualization
- Streaks, challenges, and monthly statistics
- Goals such as walking every road in a neighborhood

## Development Status

The project is in its initial planning stage. A mobile framework, storage model, mapping stack, and test tooling have not yet been selected.

## Backend service

The backend is a Go service built with Echo v5 and Huma. It exposes a dummy API, generated OpenAPI 3.1 JSON, and Prometheus metrics.

Prerequisite: Go 1.23 or newer.

```sh
cd apps/api
go mod download
go build -o bin/noroadleft-server ./cmd/server
./bin/noroadleft-server
```

For development, run `go run ./cmd/server` from `apps/api`; it builds and starts the server in one step. The server listens on `http://localhost:8080` (override with `HTTP_ADDR`). Try:

```sh
curl -H 'Authorization: Bearer local-token' http://localhost:8080/api/v1/cities
curl http://localhost:8080/openapi.json
curl http://localhost:8080/metrics
```

Run tests from `apps/api` with `go test ./...`.

### API authentication

The v1 routes require a bearer token. Set `API_TOKEN` to a private value when making the API reachable from another device. The default `local-token` is for loopback development.

To enable Google authentication, set both `GOOGLE_OAUTH_CLIENT_ID` to the Google OAuth web client ID used by the sign-in client and `GOOGLE_ALLOWED_SUBJECT` to the account owner's Google ID token `sub` claim. The API requires both settings at startup if either is supplied. With Google authentication enabled, send the Google OpenID Connect ID token as `Authorization: Bearer <id_token>` over HTTPS. The API verifies the signature against Google's signing keys and checks the issuer, audience, expiry, and allowed subject. Only the configured Google account can access the server's exploration data. API-token authentication is available when both Google settings are unset.

### Build and run with Docker

Build the API image from the repository root:

```sh
docker build -t noroadleft:local apps/api
```

Start the container and publish the service on localhost:

```sh
docker run --rm -p 8080:8080 noroadleft:local
```

The service is now available at `http://localhost:8080`. In another terminal, try:

```sh
curl -H 'Authorization: Bearer local-token' http://localhost:8080/api/v1/cities
curl http://localhost:8080/docs
curl http://localhost:8080/openapi.json
curl http://localhost:8080/metrics
```

To use a different host port, change the left side of the mapping, for example `-p 9000:8080`.

### Deploy with Helm

The repository includes a Helm chart for the API and a single-instance CloudNativePG PostgreSQL cluster intended for a single-host K3s deployment. See the generated [chart values reference](charts/noroadleft/README.md).

For a Helmfile-managed development deployment, including Gateway API CRDs and an HTTPS Gateway, see [helmfile/README.md](helmfile/README.md).

## Repository layout

- `apps/api/`: Go API service and its Docker build context.
- `apps/mobile/`: reserved for the React Native mobile client.
- `apps/web/`: reserved for an optional browser UI.
- `charts/`: Kubernetes Helm charts.

The chart README is generated from `charts/noroadleft/values.yaml` with [helm-docs](https://github.com/norwoodj/helm-docs); its JSON Schema is generated with the [helm-values-schema-json](https://github.com/losisin/helm-values-schema-json) plugin from the same file. Install the repository hook once with `git config core.hooksPath .githooks`; it blocks commits with stale chart metadata. With both tools installed locally, regenerate both files with:

```sh
./scripts/generate_helm_chart_metadata.sh
```

## Design Documents

- [Application stack](designs/application-stack.md)
- [Public API registry and change log](designs/apis.md)
- [Hosting and private access options](designs/hosting-access-options.md)
- [Phase one public API](designs/public-api-phase-one.md)

## License

NoRoadLeft is available under the [MIT License](LICENSE).

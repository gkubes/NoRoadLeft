# NoRoadLeft

NoRoadLeft is a browser-based walking exploration app that turns a neighborhood into a completion game. Instead of finding the shortest route, it encourages people to walk streets they have not explored before.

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

- Fog-of-war map visualization
- Streaks, challenges, and monthly statistics
- Goals such as walking every road in a neighborhood

## Run v1 locally

Start the Go API using the backend instructions below. In another terminal, from the repository root, run the React frontend with Node.js 22.12 or later:

```sh
cd apps/web
npm ci
npm run dev
```

Open [http://localhost:5173](http://localhost:5173). Export the same `GOOGLE_OAUTH_CLIENT_ID` in both terminals. The Vite dev server proxies API requests to `http://127.0.0.1:8080`. Set `API_ORIGIN` in the frontend terminal if your API uses a different address.

The signed-in application includes Map, Activities, Progress, Plan, and Settings workspaces. Map covers all 53 Seattle Community Reporting Areas: choose a neighborhood or tap **My location** to see eligible street coverage, inspect completed/partial/unvisited roads, and import a GPX walk. Activities lists GPX imports made during the current browser session, while Progress summarizes the latest neighborhood data from the API. Plan captures route preferences and shows an illustrative preview; route generation remains disabled until a routing endpoint is available. Settings links to privacy controls and can request account deletion.

The browser holds credentials in memory for the open session. For Google sign-in, add the frontend URL’s origin to the Google OAuth web client’s authorized JavaScript origins. Browser location requires HTTPS or localhost. [Google Sign-In setup](https://developers.google.com/identity/gsi/web/guides/get-google-api-clientid)

For a local K3s installation, forward the frontend service and open `http://localhost:8080`:

```sh
k3s kubectl --kubeconfig ~/.kube/config -n noroadleft \
  port-forward svc/noroadleft-noroadleft-web 8080:8080
```

Run `npm run build` from `apps/web` to type-check and build the frontend.
Run `npx playwright install chromium` once, then `npm test` to exercise the browser flows.

### Backend

Use Go 1.26 or later. Set and export `GOOGLE_OAUTH_CLIENT_ID` before starting the server. From the repository root, start the Echo and Huma service with persistent progress:

```sh
cd apps/api
EXPLORATION_FILE=exploration.json go run ./cmd/server
```

The service binds to `127.0.0.1:8080` by default and uses a bundled Seattle road and boundary snapshot. Set `EXPLORATION_FILE` to a path on writable persistent storage. New Google accounts save completed imports and street coverage in separate files under `<EXPLORATION_FILE>.users`. With no path set, progress lasts for the lifetime of the process.

The server requires PostgreSQL and `GOOGLE_OAUTH_CLIENT_ID`. Set it to the OAuth web client ID used by the sign-in client. Send the Google OpenID Connect ID token as `Authorization: Bearer <id_token>` over HTTPS. The API verifies the token and identifies the account by its verified issuer and subject. Each enrolled Google account has its own exploration data.

The browser exchanges the Google ID token once at `POST /api/v1/session`. The API issues the opaque, host-only `__Host-nrl_session` cookie with `Secure`, `HttpOnly`, and `SameSite=Lax`. Sessions expire after eight hours and are revoked on sign-out. The app uses HTTPS and sends `X-NoRoadLeft-Request: browser` on cookie-authenticated writes. API clients can keep using the Google bearer token directly.

Set `DATABASE_URL` to the PostgreSQL connection URL before starting the API. The API also accepts the Helm chart’s `DATABASE_HOST`, `DATABASE_PORT`, `DATABASE_NAME`, `DATABASE_USER`, and `DATABASE_PASSWORD` settings when `DATABASE_URL` is unset. PostgreSQL must be reachable at startup and the configured role must be able to create the `pending_user_deletes` table. For a local PostgreSQL instance without TLS, a sample URL is `postgres://localhost/noroadleft?sslmode=disable`.

Back up the `<EXPLORATION_FILE>.users` directory to retain per-user progress. Run one API process per exploration path.

To build a standalone API binary:

```sh
cd apps/api
go mod download
go build -o bin/noroadleft-server ./cmd/server
EXPLORATION_FILE=exploration.json ./bin/noroadleft-server
```

The service exposes the Huma OpenAPI specification and Prometheus metrics. Try:

```sh
curl -H "Authorization: Bearer ${GOOGLE_ID_TOKEN}" http://localhost:8080/api/v1/cities
curl http://localhost:8080/openapi.json
curl http://localhost:8080/metrics
```

From `apps/api`, run `go test -race ./...` and `go vet ./...`. Format Go code with `gofmt -w cmd/server`.

### Unenroll and delete an account

```sh
curl -X DELETE -H "Authorization: Bearer ${GOOGLE_ID_TOKEN}" \
  http://localhost:8080/api/v1/account
```

A `202 Accepted` response means that the caller is unenrolled and cleanup is queued in PostgreSQL. Subsequent application requests using that Google account return `403 Forbidden`. Repeating the deletion request returns `202`. The background worker removes saved activity imports and road coverage, stops further writes from in-flight imports, and retries failed cleanup across restarts. Cleanup also disconnects a linked Garmin account. A minimal, hashed account identifier remains in PostgreSQL to prevent a later Google sign-in from recreating the account. The endpoint covers live API storage. Browser storage, third-party accounts, and backups have their own retention.

### Garmin Connect account linking

Register NoRoadLeft in the [Garmin Connect Developer Program](https://developer.garmin.com/gc-developer-program/) with the Activity API enabled. Configure these backend environment variables or set Helm’s `garmin.existingSecret` and `garmin.redirectURI`.

| Variable | Value |
| --- | --- |
| `GARMIN_CLIENT_ID` | Garmin application's client ID |
| `GARMIN_CLIENT_SECRET` | Garmin application's client secret |
| `GARMIN_REDIRECT_URI` | Exact registered HTTPS redirect URI, for example `https://noroadleft.com/api/v1/garmin/callback` |

Sign in to NoRoadLeft, choose **Connect Garmin**, and give activity-sharing consent on Garmin Connect. The browser returns to NoRoadLeft, and resumes your signed-in session when the browser allows tab storage. **Disconnect Garmin** revokes the registration on Garmin Connect. Account deletion also queues Garmin disconnection. Previously imported walks stay in exploration storage when you disconnect.

Garmin tokens are encrypted in PostgreSQL using the application client secret. Keep the same secret across replicas and restarts. Before rotating it, disconnect existing registrations or migrate their encrypted tokens. You can also import walks with a GPX file.

### Automatic Garmin activity imports

Enable the Activity Files Ping feed and activity backfill for the Garmin application. Set `GARMIN_ACTIVITY_WEBHOOK_KEY` to a randomly generated URL-safe secret of 32 to 128 characters in the backend environment or in the existing Helm Garmin secret. In Garmin's developer portal, configure the Activity Files Ping URL as `https://noroadleft.com/api/v1/garmin/activity-files?key=<webhook-key>`. Keep the complete URL private. Without the key, Garmin account linking and manual GPX uploads remain available.

A new connection queues the most recent 30 days first. New and existing connections then request older activity files in 30-day windows, newest first, up to five years of history. The worker paces those requests and resumes from its saved position if restarted. Each connection still has a stable daily UTC time slot for recent activity. The daily job requests data since its last accepted backfill. Garmin delivers Activity File notifications for new activities as they arrive and for accepted backfills. The backend saves the download jobs in PostgreSQL, imports walking and hiking FIT or GPX tracks, and ignores repeat deliveries for an already imported Garmin activity. Raw files are processed in memory. If Garmin cannot deliver an older walk through the Activity API, you can upload its GPX file manually.

### Regenerate the OpenAPI contract

Run from the repository root after changes to Huma operations:

```sh
go -C apps/api run ./cmd/server --export-openapi > openapi/openapi.yaml
```

### Build and run with Docker

Build and run the separate API and frontend images from the repository root. Export `GOOGLE_OAUTH_CLIENT_ID` and a `DATABASE_URL` reachable from the API container first.

```sh
docker build -t noroadleft:local apps/api
docker build -t noroadleft-web:local apps/web
docker network create noroadleft
docker run --rm -d --name noroadleft-api --network noroadleft --network-alias api \
  -e GOOGLE_OAUTH_CLIENT_ID -e DATABASE_URL noroadleft:local
docker run --rm --network noroadleft -e GOOGLE_OAUTH_CLIENT_ID \
  -p 127.0.0.1:8080:8080 noroadleft-web:local
```

Open `http://localhost:8080` and add that origin to the Google OAuth web client. The Nginx frontend serves the React build and proxies `/api/v1/`, API docs, and metrics on the same origin. Set the frontend's `API_UPSTREAM` to the API hostname and port if you use a different container name or network alias. Mount a writable volume in the API container and set `EXPLORATION_FILE` to a path in it to retain progress across container restarts.

### Deploy with Helm

The repository includes a Helm chart for the frontend, API, and a single-instance CloudNativePG PostgreSQL cluster intended for a single-host K3s deployment. Set `image.repository`, `image.tag`, `web.image.repository`, and `web.image.tag` to your published images. The Gateway routes to the frontend Service, which proxies API traffic to the API Service. See the generated [chart values reference](charts/noroadleft/README.md).

For a Helmfile-managed development deployment, including Gateway API CRDs and an HTTPS Gateway, see [helmfile/README.md](helmfile/README.md).

Chart changes pushed to `main` publish to GHCR from the **Publish Helm chart** workflow. You can also run it manually on `main`. Bump `version` in `charts/noroadleft/Chart.yaml` when releasing chart changes under a new tag.

```sh
helm pull oci://ghcr.io/gkubes/charts/noroadleft --version 0.1.0
```

## API rate limits

Authenticated API requests share a per-account allowance across bearer tokens and browser sessions. Each account can burst up to 60 requests and replenishes its allowance at 5 requests per second (300 per minute). When the allowance runs out, the API returns HTTP 429 with `Retry-After: 1`.

The limiter runs in memory in each API process. The deployment runs one API replica. Adding replicas gives each replica its own allowance. The Garmin webhook, Garmin OAuth callback, and browser sign-out use separate credentials or session flows and are outside this allowance.

## Repository layout

- `apps/api/`: Go API service and its Docker build context.
- `apps/web/`: React and TypeScript frontend, Leaflet dependency (BSD-2-Clause), and Nginx container.
- `charts/`: Kubernetes Helm charts.
- `openapi/`: generated public API contract.
- `scripts/build_seattle_dataset.py`: build an API-ready Seattle map snapshot.

The chart README is generated from `charts/noroadleft/values.yaml` with [helm-docs](https://github.com/norwoodj/helm-docs); its JSON Schema is generated with the [helm-values-schema-json](https://github.com/losisin/helm-values-schema-json) plugin from the same file. Install the repository hook once with `git config core.hooksPath .githooks`; it blocks commits with stale chart metadata. With both tools installed locally, regenerate both files with:

```sh
./scripts/generate_helm_chart_metadata.sh
```

## Design Documents

- [Application stack](designs/application-stack.md)
- [Public API registry and change log](designs/apis.md)
- [Hosting and private access options](designs/hosting-access-options.md)
- [Phase one public API](designs/public-api-phase-one.md)

## Map data and v1 scope

V1 uses a conservative point-pair matcher and stores the union of covered intervals per street. A road is marked completed at 90% coverage. The neighborhood percentage uses actual coverage, including partial roads. Raw GPX coordinates are discarded after processing. Completed imports and progress are saved together when file persistence is enabled. If the service stops while an import is pending, upload the GPX again.

On-phone walk recording, route suggestions, GPX route export, and PostGIS storage are later work. See the [phase-one design](designs/public-api-phase-one.md) for the intended production approach and the [Seattle dataset notes](apps/api/cmd/server/assets/README.md) for source revisions, licensing, and regeneration.

## License

NoRoadLeft is available under the [MIT License](LICENSE).

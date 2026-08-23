# Application Stack

## Decision

NoRoadLeft will use a Go backend and a React Native mobile client. The backend will be a modular monolith packaged as a multi-architecture OCI image so the same application can run on an ARM64 Raspberry Pi under K3s and later on a cloud Kubernetes service.

## Backend and API Contract

Use Echo v5 with Huma:

- `github.com/labstack/echo/v5` provides the HTTP server, middleware, and lifecycle.
- Huma's `humago` adapter is mounted behind Echo v5 until Huma's `humaecho` adapter supports Echo v5. The currently released `humaecho` adapter depends on Echo v4.
- Huma operations and Go request/response structs are the source of truth for the public API.
- Huma generates the OpenAPI 3.1 specification and performs request validation.

Initialize the API as follows:

```go
server := echo.New()
config := huma.DefaultConfig("NoRoadLeft API", "0.1.0")
apiMux := http.NewServeMux()
api := humago.New(apiMux, config)
server.Any("/*", echo.WrapHandler(apiMux))
```

Register application endpoints with `huma.Register`. Avoid direct Echo routes for normal API behavior because they bypass Huma validation and OpenAPI generation. Keep API transport structs separate from domain and database types so persistence changes do not accidentally alter the public contract.

## Generated TypeScript Client

Export a deterministic specification to `openapi/openapi.yaml` and commit it. Use Orval to generate TypeScript models, Fetch request functions, and TanStack Query hooks under `apps/mobile/src/api/generated/`. Never edit generated files manually.

The contract pipeline is:

```text
Go API structs → Huma operations → OpenAPI 3.1 → Orval → TypeScript client
```

CI must regenerate the OpenAPI document and TypeScript client, then fail if either produces an uncommitted diff. This makes API changes visible during review and prevents drift between the server and mobile client.

## Data and Geospatial Services

Use PostgreSQL with PostGIS for users, activities, GPS tracks, street geometry, and exploration state. Access it through `pgx` and `sqlc`. Implement exploration-weighted routing as a Go domain package backed by PostGIS queries rather than as an independent service for the MVP.

## Mobile and Deployment

Use React Native with TypeScript, MapLibre React Native, TanStack Query, and the generated Orval client. Deploy the backend and PostgreSQL to single-node K3s on an SSD-backed Raspberry Pi. Keep the API stateless, back up PostgreSQL off-device, and publish ARM64 and AMD64 images. Initial private access uses Tailscale Serve as described in [hosting-access-options.md](hosting-access-options.md).

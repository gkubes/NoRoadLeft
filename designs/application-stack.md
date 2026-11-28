# Application Stack

## Decision

NoRoadLeft will use a Go backend and an embedded browser client. The backend will be a modular monolith packaged as a multi-architecture OCI image so the same application can run on an ARM64 Raspberry Pi under K3s and later on a cloud Kubernetes service.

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

## OpenAPI Contract

Huma exports a deterministic specification to `openapi/openapi.yaml`. CI regenerates the specification and checks for drift. The browser calls the API with Fetch on the same origin.

## Data and Geospatial Services

Use PostgreSQL with PostGIS for users, activities, GPS tracks, street geometry, and exploration state. Access it through `pgx` and `sqlc`. Implement exploration-weighted routing as a Go domain package backed by PostGIS queries rather than as an independent service for the MVP.

## Browser and Deployment

The Go service embeds the browser app and serves its Leaflet map at the root URL. Deploy the backend and PostgreSQL to single-node K3s on an SSD-backed Raspberry Pi. Keep the API stateless, back up PostgreSQL off-device, and publish ARM64 and AMD64 images. Initial private access uses Tailscale Serve as described in [hosting-access-options.md](hosting-access-options.md).

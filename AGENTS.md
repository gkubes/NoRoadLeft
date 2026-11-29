# Repository Guidelines

## Product & Architecture

NoRoadLeft is a browser-based walking app that turns street exploration into a completion game. The MVP displays OpenStreetMap roads; ingests tracks from phone GPS or Garmin-recorded activities; matches tracks to road segments; persists exploration state; reports progress; suggests exploration-weighted loops; and exports Garmin-compatible GPX routes with navigation cues. Design for low interaction while walking. Model streets as graph edges with stable identifiers so matching, statistics, and routing share one representation. Prioritize correctness, battery efficiency, and recoverable recording over gamification.

## Project Structure & Module Organization

The Go API lives in `apps/api/`. The React and TypeScript browser app and its Nginx container are in `apps/web/`. The API’s geographic assets live in `apps/api/cmd/server/assets/`. Use `scripts/` for repository scripts and `designs/` for design notes. Organize new code by domain and update `README.md` when the layout changes.

## Build, Test, and Development Commands

Use Go 1.25+. See the README for API connection settings.

From `apps/api`, run `EXPLORATION_FILE=exploration.json go run ./cmd/server`. Build with `go build -o bin/noroadleft-server ./cmd/server`, test with `go test -race ./...`, lint with `go vet ./...`, and format with `gofmt -w cmd/server`.

After changing a Huma operation, regenerate the OpenAPI document with the command in the README. Before committing, run the configured checks and `git status --short`.

### Test local UI changes with Telepresence

Before committing UI changes, run `npm run build` and `npm test` from `apps/web`, then use Telepresence to test the local frontend against the deployed API. Confirm the Kubernetes context with `kubectl config current-context` and use an isolated development deployment. A frontend replacement redirects all traffic to that workload, including any Gateway or Cloudflare tunnel pointed at it.

In one terminal, start Vite from `apps/web`. Set `GOOGLE_OAUTH_CLIENT_ID` to the development OAuth client ID if testing sign-in, and use an authorized browser origin.

```sh
npm ci
API_ORIGIN=http://noroadleft-noroadleft.noroadleft.svc.cluster.local:8080 npm run dev -- --host 127.0.0.1 --port 15174
```

If the development Gateway hostname is not localhost, set `__VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS` to that exact hostname before starting Vite. For a development Gateway reached at `noroadleft.com`, run `export __VITE_ADDITIONAL_SERVER_ALLOWED_HOSTS=noroadleft.com` in the Vite terminal.

In a second terminal, connect to the development Traffic Manager and replace the frontend container. These workload and namespace names are for the repository's dev release.

```sh
telepresence connect --namespace noroadleft --manager-namespace ambassador
telepresence replace noroadleft-frontend --container web --port 15174:http --mount=false
telepresence list --replacements
```

Open the development Gateway URL configured for the deployment. Verify that it serves the local frontend, check that API requests still reach the deployed backend, and exercise the changed UI at a phone-sized viewport. For example, the Vite module at `/src/Application.tsx` distinguishes the local dev server from the deployed frontend image. When finished, run `telepresence detach noroadleft-frontend`, verify that the Gateway serves the deployed frontend again, and run `telepresence quit` if you started the session for this check.

If the privileged Telepresence daemon cannot start, use `kubectl -n noroadleft port-forward svc/noroadleft-noroadleft 18080:8080` and point Vite at `API_ORIGIN=http://127.0.0.1:18080`. Open `http://localhost:15174` for that local check and record that the Gateway replacement could not be verified.

## Coding Style & Naming Conventions

Use the chosen language's standard formatter and linter; commit their configuration with the first source files. Prefer descriptive domain names such as `StreetSegment`, `WalkTrack`, and `ExplorationProgress`. Follow ecosystem conventions for filename and identifier casing. Keep GPS, map-matching, storage, and UI concerns separated.

## Public API Contract and Validation

Register every public application endpoint through Huma. Define path, query, header, form, and body inputs as dedicated Go transport structs; do not bind public requests directly to domain or persistence models.

All public request fields must include the Huma annotations needed to express their contract in the generated OpenAPI specification and enforce it at runtime. Mark required query, header, form, and optional-pointer body inputs explicitly; path parameters are inherently required. Add every applicable constraint, including `minimum`, `maximum`, `minLength`, `maxLength`, `pattern`, `enum`, `format`, `minItems`, and `maxItems`. Add `doc` and `example` annotations where they make the generated contract clearer. Do not rely only on handler-level checks for constraints that Huma can represent in OpenAPI.

Use custom validation only for cross-field or domain rules that cannot be expressed with Huma annotations. Document those rules in the operation and return Huma-compatible structured validation errors. Every new or changed public input requires tests for valid values, missing required values, boundary values, and representative invalid values. Tests must also verify that material constraints appear in the generated OpenAPI schema.

## Testing Guidelines

Every behavioral change should include tests once a framework exists. Mirror `src/` under `tests/` and name tests after observable behavior. Cover noisy GPS, duplicate Garmin imports, interrupted walks, persistence recovery, and GPX round trips. Validate exported routes against GPX schemas and representative Garmin import behavior. Routing tests should use deterministic graphs. Bug fixes require regression tests.

## Commit & Pull Request Guidelines

Use Conventional Commit subjects such as `feat(gps): add track persistence`. The subject format is `type(scope): description`, with an optional scope and an optional `!` before the colon for breaking changes. CI checks each non-merge commit introduced by a pull request. Keep commits focused. Pull requests must explain the problem and solution, list verification, and link issues. Include screenshots or recordings for map and UI changes; call out new dependencies, permissions, migrations, and follow-up work.

## Security & Configuration

Never commit secrets, Garmin credentials, precise user tracks, or machine-specific settings. Provide sanitized configuration examples. Minimize location retention, request only necessary permissions, and document map-data attribution and third-party licensing.

# Repository Guidelines

## Product & Architecture

NoRoadLeft is a mobile walking app that turns street exploration into a completion game. The MVP displays OpenStreetMap roads; ingests tracks from phone GPS or Garmin-recorded activities; matches tracks to road segments; persists exploration state; reports progress; suggests exploration-weighted loops; and exports Garmin-compatible GPX routes with navigation cues. Design for low interaction while walking. Model streets as graph edges with stable identifiers so matching, statistics, and routing share one representation. Prioritize correctness, battery efficiency, and recoverable recording over gamification.

## Project Structure & Module Organization

The repository currently contains documentation only. As implementation is added, keep production code in `src/`, tests in `tests/`, static resources in `assets/`, scripts in `scripts/`, and design notes in `docs/`. Organize modules by domain, such as `tracking`, `map-matching`, `exploration`, and `routing`. Update `README.md` whenever the layout changes.

## Build, Test, and Development Commands

No build system or test runner is configured. Do not assume commands such as `npm test` work. When selecting the mobile stack:

- provide clear run, build, test, lint, and format commands;
- commit dependency manifests and lockfiles;
- document platform prerequisites and exact commands here and in `README.md`.

Before committing, run the configured checks and `git status --short`.

## Coding Style & Naming Conventions

Use the chosen language's standard formatter and linter; commit their configuration with the first source files. Prefer descriptive domain names such as `StreetSegment`, `WalkTrack`, and `ExplorationProgress`. Follow ecosystem conventions for filename and identifier casing. Keep GPS, map-matching, storage, and UI concerns separated.

## Public API Contract and Validation

Register every public application endpoint through Huma. Define path, query, header, form, and body inputs as dedicated Go transport structs; do not bind public requests directly to domain or persistence models.

All public request fields must include the Huma annotations needed to express their contract in the generated OpenAPI specification and enforce it at runtime. Mark required query, header, form, and optional-pointer body inputs explicitly; path parameters are inherently required. Add every applicable constraint, including `minimum`, `maximum`, `minLength`, `maxLength`, `pattern`, `enum`, `format`, `minItems`, and `maxItems`. Add `doc` and `example` annotations where they make the generated contract clearer. Do not rely only on handler-level checks for constraints that Huma can represent in OpenAPI.

Use custom validation only for cross-field or domain rules that cannot be expressed with Huma annotations. Document those rules in the operation and return Huma-compatible structured validation errors. Every new or changed public input requires tests for valid values, missing required values, boundary values, and representative invalid values. Tests must also verify that material constraints appear in the generated OpenAPI schema.

## Testing Guidelines

Every behavioral change should include tests once a framework exists. Mirror `src/` under `tests/` and name tests after observable behavior. Cover noisy GPS, duplicate Garmin imports, interrupted walks, persistence recovery, and GPX round trips. Validate exported routes against GPX schemas and representative Garmin import behavior. Routing tests should use deterministic graphs. Bug fixes require regression tests.

## Commit & Pull Request Guidelines

History contains only `Initial commit`, so use short imperative subjects such as `Add GPS track persistence`. Keep commits focused. Pull requests must explain the problem and solution, list verification, and link issues. Include screenshots or recordings for map and UI changes; call out new dependencies, permissions, migrations, and follow-up work.

## Security & Configuration

Never commit secrets, Garmin credentials, precise user tracks, or machine-specific settings. Provide sanitized configuration examples. Minimize location retention, request only necessary permissions, and document map-data attribution and third-party licensing.

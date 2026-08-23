#!/usr/bin/env sh
set -eu

if ! command -v helm-docs >/dev/null 2>&1; then
  echo "helm-docs is required; install norwoodj/helm-docs v1.14.2" >&2
  exit 1
fi
if ! helm schema --help >/dev/null 2>&1; then
  echo "helm-values-schema-json is required; run: helm plugin install https://github.com/losisin/helm-values-schema-json.git --version v2.5.0" >&2
  exit 1
fi

(
  cd charts/noroadleft
  helm schema --values values.yaml --output values.schema.json --draft 7 --indent 2 --use-helm-docs
)
helm-docs --chart-search-root charts --chart-to-generate charts/noroadleft --skip-version-footer

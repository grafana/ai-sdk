#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
cache=node_modules/.cache/grafana-app-sdk
if [[ -e "$cache" || -L "$cache" ]]; then
  printf 'manifest verification requires an empty generator cache: %s\n' "$cache" >&2
  exit 1
fi
unset GRAFANA_APP_SDK_BIN

runtime=$(go list -mod=readonly -m -f '{{if not .Replace}}{{.Version}}{{end}}' github.com/grafana/grafana-app-sdk)
pnpm run generate:kinds

shopt -s nullglob
generators=("$cache"/*/grafana-app-sdk)
if [[ ${#generators[@]} -ne 1 || ! -x "${generators[0]}" ]]; then
  printf 'manifest verification expected one newly downloaded generator\n' >&2
  exit 1
fi
version=$("${generators[0]}" version)
if [[ -z "$version" || "$runtime" != "v${version#v}" ]]; then
  printf 'manifest generator version %s does not match App SDK runtime %s\n' "$version" "$runtime" >&2
  exit 1
fi

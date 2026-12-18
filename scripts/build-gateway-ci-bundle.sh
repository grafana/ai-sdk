#!/usr/bin/env bash
set -euo pipefail

: "${RUNNER_TEMP:?}" "${GITHUB_OUTPUT:?}" "${GITHUB_SHA:?}" "${GITHUB_RUN_ATTEMPT:?}"
test "$(git rev-parse HEAD)" = "$GITHUB_SHA"
test -z "$(git status --porcelain --untracked-files=all)"

bundle="$RUNNER_TEMP/gateway-ci-payload"
archive="$RUNNER_TEMP/gateway-ci-build.tar"
pnpm --filter @ai-sdk/conformance-tools exec tsx gateway-ci-build.mts "$bundle" &
helpers=$!
mise run build-ai-gateway-plugin &
package=$!

if ! wait "$helpers"; then
  echo 'Gateway test helper preparation did not complete.' >&2
  rm -f "$bundle/binaries/build.json"
fi
wait "$package"

mkdir -p "$bundle"
mv ai-gateway/dist "$bundle/plugin"
tar -C "$bundle" -cf "$archive" .
sha256=$(sha256sum "$archive")
{
  printf 'artifact-name=gateway-ci-build-%s-%s\n' "$GITHUB_SHA" "$GITHUB_RUN_ATTEMPT"
  printf 'sha256=%s\n' "${sha256%% *}"
  for kind in replay command client; do
    ready=false
    if jq -e --arg key "${kind}Ready" '.[$key] == true' "$bundle/binaries/build.json" >/dev/null 2>&1; then
      ready=true
    fi
    printf '%s-ready=%s\n' "$kind" "$ready"
  done
} >> "$GITHUB_OUTPUT"

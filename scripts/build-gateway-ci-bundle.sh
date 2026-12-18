#!/usr/bin/env bash
set -euo pipefail

: "${RUNNER_TEMP:?}" "${GITHUB_OUTPUT:?}" "${GITHUB_SHA:?}" "${GITHUB_RUN_ATTEMPT:?}"
test "$(git rev-parse HEAD)" = "$GITHUB_SHA"
test -z "$(git status --porcelain --untracked-files=all)"

bundle="$RUNNER_TEMP/gateway-ci-payload"
case "${1:?select package or test}" in
  package)
    stem=gateway-ci-build
    mise run build-ai-gateway-plugin
    mkdir "$bundle"
    mv ai-gateway/dist "$bundle/plugin"
    ;;
  test)
    stem=gateway-ci-test
    pnpm --filter @ai-sdk/conformance-tools exec tsx gateway-ci-build.mts "$bundle"
    for kind in replay command client; do
      ready=$(jq -c --arg key "${kind}Ready" 'if (.[$key] | type) == "boolean" then .[$key] else error("missing build readiness") end' "$bundle/binaries/build.json")
      printf '%s-ready=%s\n' "$kind" "$ready" >> "$GITHUB_OUTPUT"
    done
    ;;
  *) exit 2 ;;
esac

archive="$RUNNER_TEMP/$stem.tar"
tar -C "$bundle" -cf "$archive" .
sha256=$(sha256sum "$archive")
{
  printf 'artifact-name=%s-%s-%s\n' "$stem" "$GITHUB_SHA" "$GITHUB_RUN_ATTEMPT"
  printf 'sha256=%s\n' "${sha256%% *}"
} >> "$GITHUB_OUTPUT"

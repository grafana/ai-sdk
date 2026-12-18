#!/usr/bin/env bash
set -euo pipefail
set -m

logs=$(mktemp -d "${RUNNER_TEMP:?}/gateway-conformance-phases-XXXXXX")
evidence=$(mktemp -d "$RUNNER_TEMP/recorded-inbound-XXXXXX")
binaries=$(mktemp -d "$RUNNER_TEMP/gateway-inbound-build-XXXXXX")
: "${GITHUB_OUTPUT:?}" "${GITHUB_STEP_SUMMARY:?}"
pids=()
trap 'rm -rf "$logs" "$binaries"' EXIT

cancel() {
  trap '' INT TERM
  for pid in "${pids[@]}"; do kill -TERM -- "-$pid" 2>/dev/null || true; done
  local deadline=$((SECONDS + 6))
  report_phases || true
  while ((SECONDS < deadline)); do
    local running=false
    for pid in "${pids[@]}"; do
      if kill -0 -- "-$pid" 2>/dev/null; then running=true; fi
    done
    if ! $running; then break; fi
    sleep 0.2
  done
  for pid in "${pids[@]}"; do kill -KILL -- "-$pid" 2>/dev/null || true; done
  wait || true
  exit 130
}

phase() {
  local name=$1 started=$SECONDS status=0
  shift
  "$@" > "$logs/$name.log" 2>&1 || status=$?
  printf '%s\t%s\t%s\n' "$name" "$((SECONDS - started))" "$status" > "$logs/$name.time"
  return "$status"
}

packaged() {
  unset SCENARIO CLIENT
  AI_GATEWAY_PLUGIN_DIR="$PWD/ai-gateway/dist" phase packaged-replay mise run test-conformance-gateway
}

freshness() {
  for profile in openai-chat anthropic-messages; do
    CONFORMANCE_PROFILE="$profile" CONFORMANCE_CHECK=1 pnpm --filter @ai-sdk/conformance-tools generate || return
  done
}

replay_inbound() {
  GATEWAY_INBOUND_BINARIES="$binaries" mise run gateway-conformance -- --lane inbound --output "$evidence" || return
  local reports=("$evidence"/conformance-*/report.json)
  if [[ "${#reports[@]}" != 1 || ! -s "${reports[0]}" ]]; then
    echo 'Recorded inbound replay did not produce exactly one nonempty report.' >&2
    return 1
  fi
}

inbound() {
  unset SCENARIO ANTHROPIC_API_KEY ANTHROPIC_AUTH_TOKEN OPENAI_API_KEY OPENAI_COMPATIBLE_API_KEY
  phase inbound-freshness freshness || return
  printf 'evidence=%s\n' "$evidence" >> "$GITHUB_OUTPUT"
  phase inbound-replay replay_inbound
}

report_phases() {
  local phases=(packaged-build inbound-build vertex harness packaged-replay inbound-freshness inbound-replay)
  local name seconds result
  {
    printf '### Gateway conformance phases\n\n| Phase | Seconds | Exit status |\n| --- | ---: | ---: |\n'
    for name in "${phases[@]}"; do
      if [[ -f "$logs/$name.time" ]]; then
        IFS=$'\t' read -r _ seconds result < "$logs/$name.time"
        printf '| %s | %s | %s |\n' "$name" "$seconds" "$result"
      elif [[ -f "$logs/$name.log" ]]; then
        printf '| %s | — | interrupted |\n' "$name"
      else
        printf '| %s | — | not run |\n' "$name"
      fi
    done
  } | tee -a "$GITHUB_STEP_SUMMARY"
  for name in "${phases[@]}"; do
    if [[ -f "$logs/$name.log" ]]; then
      printf '::group::%s\n' "$name"
      cat "$logs/$name.log"
      printf '::endgroup::\n'
    fi
  done
}

status=0
keep_failure() { ((status != 0)) || status=$1; }

trap cancel INT TERM
GOMAXPROCS=2 phase packaged-build mise run build-ai-gateway-conformance-plugin & packaged_pid=$!; pids+=("$packaged_pid")
GOMAXPROCS=2 phase inbound-build pnpm --filter @ai-sdk/conformance-tools exec tsx gateway-inbound.mts "$binaries" & inbound_pid=$!; pids+=("$inbound_pid")
packaged_ready=true
inbound_ready=true
wait "$packaged_pid" || { keep_failure "$?"; packaged_ready=false; }
wait "$inbound_pid" || { keep_failure "$?"; inbound_ready=false; }

phase vertex mise run test-conformance-gateway-vertex & pids=("$!")
wait "${pids[0]}" || keep_failure "$?"

phase harness pnpm --filter @ai-sdk/conformance-tools test:gateway & pids=("$!")
wait "${pids[0]}" || keep_failure "$?"

pids=()
if $packaged_ready; then packaged & pids+=("$!"); fi
if $inbound_ready; then inbound & pids+=("$!"); fi
for pid in "${pids[@]}"; do wait "$pid" || keep_failure "$?"; done
report_phases
exit "$status"

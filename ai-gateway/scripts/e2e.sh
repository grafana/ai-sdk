#!/usr/bin/env bash
# Runs the Playwright tests against the built plugin package in the
# create-plugin Grafana environment, with the end-to-end overrides, their fake
# provider and a proxy for the native provider endpoints, then stops the
# environment. The proxy's certificate is generated for each run and removed
# with the environment; the fake provider also presents it on its TLS
# listener, the custom endpoint that the e2e-only custom endpoint list holds.
set -euo pipefail

gateway=$(git rev-parse --show-toplevel)/ai-gateway
grafana_url=http://localhost:3000
startup_attempts=90
catalog_key_sentinel=e2e-catalog-sentinel-key
middleware_config_sentinel=e2e-middleware-sentinel-value
dump_lines=200

fail() { echo "$*" >&2; exit 1; }

[[ -f "$gateway/dist/plugin.json" ]] || fail "build the plugin package first: mise run build-ai-gateway-plugin"
cd "$gateway"
compose=(docker compose -f docker-compose.yaml -f docker-compose.e2e.yaml)

E2E_NATIVE_PROXY_CERTIFICATES=$(mktemp -d)
export E2E_NATIVE_PROXY_CERTIFICATES

# dump_failure prints, for the whole run, the plugin's log lines and Grafana's
# lines about catalog storage and admission, each bounded, then Grafana's last
# lines.
dump_failure() {
  local log
  log=$("${compose[@]}" logs --no-color grafana 2>&1 | grep -vF -e "$catalog_key_sentinel" -e "$middleware_config_sentinel") || true
  echo "--- plugin log (logger=plugin.grafana-aigateway-app, first $dump_lines lines)"
  grep 'logger=plugin.grafana-aigateway-app' <<<"$log" | head -n "$dump_lines" || true
  echo "--- catalog storage and admission (first $dump_lines lines)"
  grep -v 'logger=plugin.grafana-aigateway-app' <<<"$log" | grep -i -E 'modelcatalog|admission|securevalue|inline secure|apistore' | head -n "$dump_lines" || true
  echo "--- Grafana log (last $dump_lines lines)"
  tail -n "$dump_lines" <<<"$log"
}

stop() {
  local status=$?
  if [[ $status -ne 0 ]]; then
    dump_failure
    "${compose[@]}" logs --no-color native-proxy | tail -n "$dump_lines" || true
  fi
  "${compose[@]}" down --volumes || true
  rm -rf "$E2E_NATIVE_PROXY_CERTIFICATES"
  exit "$status"
}
trap stop EXIT

openssl req -x509 -newkey ec -pkeyopt ec_paramgen_curve:prime256v1 -nodes -days 1 \
  -subj "/CN=AI Gateway end-to-end native provider" \
  -addext "subjectAltName=DNS:api.anthropic.com,DNS:api.openai.com,DNS:fake-anthropic,DNS:bedrock.us-east-2.amazonaws.com,DNS:bedrock-runtime.us-east-2.amazonaws.com,DNS:oauth2.googleapis.com,DNS:aiplatform.googleapis.com" \
  -addext "basicConstraints=critical,CA:TRUE" \
  -addext "keyUsage=critical,digitalSignature,keyCertSign" \
  -addext "extendedKeyUsage=serverAuth" \
  -keyout "$E2E_NATIVE_PROXY_CERTIFICATES/key.pem" -out "$E2E_NATIVE_PROXY_CERTIFICATES/cert.pem" 2>/dev/null ||
  fail "generating the native proxy certificate needs openssl"
chmod 755 "$E2E_NATIVE_PROXY_CERTIFICATES"
chmod 644 "$E2E_NATIVE_PROXY_CERTIFICATES/key.pem" "$E2E_NATIVE_PROXY_CERTIFICATES/cert.pem"

"${compose[@]}" up --detach --build
for ((attempt = 0; attempt < startup_attempts; attempt++)); do
  curl -fsS "$grafana_url/api/health" >/dev/null 2>&1 && break
  sleep 2
done
curl -fsS "$grafana_url/api/health" >/dev/null || fail "Grafana did not become healthy"

pnpm exec playwright install chromium
pnpm e2e "$@"
grafana_logs=$("${compose[@]}" logs grafana)
plugin_logs=$(grep 'logger=plugin.grafana-aigateway-app' <<<"$grafana_logs" || true)
# The sentinel checks below inspect these lines, so they must not be empty:
# the Gateway logs once whether Grafana gave the plugin API access, which it
# needs to read Middleware resources.
api_access=$(grep 'gateway plugin API access' <<<"$plugin_logs" || true)
[[ -n "$api_access" ]] || fail "the plugin log has no API access record"
echo "plugin API access: $api_access"
grep -q 'available=true' <<<"$api_access" || fail "Grafana gave the plugin no API access: $api_access"
if grep -F -- "$catalog_key_sentinel" >/dev/null <<<"$grafana_logs"; then
  fail "Grafana or the plugin logged a catalog credential"
fi
if grep -Eq 'e2e-saved-vertex-(first|rotated|picker|picker-refused)@example\.invalid|synthetic-e2e-vertex-' <<<"$plugin_logs"; then
  fail "the plugin logged a Vertex credential marker"
fi
vertex_fixture_logs=$("${compose[@]}" logs fake-vertex)
if grep -Fq 'unexpected model request by the Vertex picker test' <<<"$vertex_fixture_logs"; then
  fail "the Vertex picker attempted a model request"
fi
if grep -F -- "$middleware_config_sentinel" >/dev/null <<<"$plugin_logs"; then
  fail "the plugin logged a Middleware config value"
fi

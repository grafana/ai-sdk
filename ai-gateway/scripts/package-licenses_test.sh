#!/usr/bin/env bash
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
frontend="$work/frontend workspace"
dist="$work/built plugin"
package=@example/dependency
store=node_modules/.pnpm/@example+dependency@1.2.3/node_modules/$package
mkdir -p "$work/command" "$dist" "$frontend/ai-gateway/src" "$frontend/$store" "$frontend/node_modules/$package"

printf '%s\n' '{"executable":"example-backend"}' >"$dist/plugin.json"
touch "$dist/module.js" "$dist/10.js"
printf '%s\n' '{"sources":["webpack://fixture/./module.ts","webpack://fixture/./node_modules/grafana-public-path.js","webpack://fixture/webpack/runtime/compat"]}' >"$dist/module.js.map"
mkdir -p "$frontend/ai-gateway/node_modules/webpack"
printf '%s\n' '{"name":"webpack","version":"5.0.0"}' >"$frontend/ai-gateway/node_modules/webpack/package.json"
printf '%s\n' 'License for webpack runtime' >"$frontend/ai-gateway/node_modules/webpack/LICENSE"
printf '{"sources":["webpack://fixture/../../%s/index.js"]}\n' "$store" >"$dist/10.js.map"
printf '{"name":"%s","version":"1.2.3"}\n' "$package" >"$frontend/$store/package.json"
printf '{"name":"%s","version":"2.0.0"}\n' "$package" >"$frontend/node_modules/$package/package.json"
printf '%s\n' 'License for bundled version' >"$frontend/$store/LICENSE"
printf '%s\n' 'Notice for bundled version' >"$frontend/$store/NOTICE"
printf '%s\n' 'License for unbundled version' >"$frontend/node_modules/$package/LICENSE"

cd "$work/command"
export GOWORK="$work/go.work" GOFLAGS=''
go mod init example.com/gateway-distribution
go mod edit -require=github.com/google/uuid@v1.6.0
grep '^github.com/google/uuid v1\.6\.0[ /]' "$repo/ai-gateway/go.sum" >go.sum
go work init . "$repo"
printf '%s\n' 'package main' 'import _ "github.com/grafana/ai-sdk/provider"' 'func main() {}' >main.go
printf '%s\n' 'package main' 'import _ "github.com/google/uuid"' >extra_amd64.go
for arch in amd64 arm64; do
  CGO_ENABLED=0 GOOS=linux GOARCH=$arch go build -mod=readonly -trimpath -buildvcs=false -o "$dist/example-backend_linux_$arch" .
done

upstream_revision=1111111111111111111111111111111111111111
distribution_revision=2222222222222222222222222222222222222222
printf '%s\n' "$distribution_revision" >"$dist/SOURCE_REVISION"
package_licenses() {
  bash "$repo/ai-gateway/scripts/package-licenses.sh" \
    --dist "$dist" --frontend-root "$frontend" --upstream-revision "$upstream_revision"
}
package_licenses
licenses=$dist/licenses
sdk=github.com/grafana/ai-sdk
uuid=github.com/google/uuid
amd64=$licenses/backend-linux_amd64
arm64=$licenses/backend-linux_arm64
printf '%s\t%s\t-\n' "$sdk" "$upstream_revision" >"$work/expected-arm64"
{
  printf '%s\t%s\t-\n' "$sdk" "$upstream_revision"
  awk '$2 == "v1.6.0" {print $1 "\t" $2 "\t" $3}' go.sum
} | LC_ALL=C sort >"$work/expected-amd64"
diff -u "$work/expected-amd64" "$amd64/THIRD_PARTY_MODULES.txt"
diff -u "$work/expected-arm64" "$arm64/THIRD_PARTY_MODULES.txt"
cmp "$repo/LICENSE" "$amd64/modules/$sdk@$upstream_revision/LICENSE"
cmp "$repo/NOTICE" "$arm64/modules/$sdk@$upstream_revision/NOTICE"
test -s "$amd64/modules/$uuid@v1.6.0/LICENSE"
for file in LICENSE NOTICE; do
  cmp "$repo/ai-gateway/$file" "$licenses/grafana-ai-gateway/$file"
  cmp "$repo/$file" "$licenses/grafana-ai-sdk/$file"
  cmp "$frontend/$store/$file" "$licenses/frontend/modules/$package@1.2.3/$file"
done
printf '%s\t%s\n' "$package" '1.2.3' webpack '5.0.0' >"$work/expected-frontend"
diff -u "$work/expected-frontend" "$licenses/frontend/THIRD_PARTY_MODULES.txt"
test "$(<"$dist/SOURCE_REVISION")" = "$distribution_revision"

cp "$dist/example-backend_linux_amd64" "$dist/example-backend_linux_arm64"
if package_licenses >"$work/error" 2>&1; then
  echo 'packager accepted an amd64 binary in the arm64 slot' >&2
  exit 1
fi
grep -Fq 'expected a Go linux/arm64 backend' "$work/error"
diff -u "$work/expected-arm64" "$arm64/THIRD_PARTY_MODULES.txt"

oss=$work/oss
gateway=$oss/ai-gateway
mkdir -p "$gateway/"{scripts,src,dist}
cp "$repo/"{LICENSE,NOTICE} "$oss/"
cp "$repo/ai-gateway/"{LICENSE,NOTICE} "$gateway/"
cp "$repo/ai-gateway/scripts/package-licenses.sh" "$gateway/scripts/"
cp "$dist/"{plugin.json,module.js} "$gateway/dist/"
printf '%s\n' '{"sources":["webpack://fixture/./module.ts"]}' >"$gateway/dist/module.js.map"
printf '%s\n' 'module example.com/gateway' >"$gateway/go.mod"

go() {
  if [[ "$1" == version ]]; then
    jq -cn --arg arch "${4##*_}" '{
      Main: {Path: "example.com/gateway", Version: "v0.0.0-20261130170000-123456789abc"},
      Settings: [{Key: "GOOS", Value: "linux"}, {Key: "GOARCH", Value: $arch}]
    }'
  else
    command go "$@"
  fi
}
export -f go
GOWORK=off GITHUB_ACTIONS=false bash "$gateway/scripts/package-licenses.sh"
for arch in amd64 arm64; do
  output=$gateway/dist/licenses/backend-linux_$arch
  grep -Fxq $'example.com/gateway\tlocal-unverified\t-' "$output/THIRD_PARTY_MODULES.txt"
  cmp "$gateway/NOTICE" "$output/modules/example.com/gateway@local-unverified/NOTICE"
done

git -C "$oss" init -q
git -C "$oss" -c user.name=Test -c user.email=test@example.test -c commit.gpgsign=false commit -q --allow-empty -m fixture
selected=$(git -C "$oss" rev-parse HEAD)
dispatch=2222222222222222222222222222222222222222

package_actions() {
  jq --arg version "$1" '.info.version = $version' "$repo/ai-gateway/src/plugin.json" >"$gateway/dist/plugin.json"
  GOWORK=off GITHUB_ACTIONS=true GITHUB_EVENT_NAME="$2" GITHUB_SHA="$3" bash "$gateway/scripts/package-licenses.sh"
}

package_actions "0.1.0+$selected" push "$selected"
test "$(<"$gateway/dist/SOURCE_REVISION")" = "$selected"
package_actions "0.1.0+$selected" workflow_dispatch "$dispatch"
test "$(<"$gateway/dist/SOURCE_REVISION")" = "$selected"
grep -Fxq "$(printf 'example.com/gateway\t%s\t-' "$selected")" "$gateway/dist/licenses/backend-linux_amd64/THIRD_PARTY_MODULES.txt"

if package_actions "0.1.0+$dispatch" workflow_dispatch "$dispatch" >"$work/error" 2>&1; then
  echo 'packager accepted a version suffixed with the dispatch SHA instead of checkout HEAD' >&2
  exit 1
fi
grep -Fq 'plugin version source revision does not match checkout HEAD' "$work/error"

if package_actions "0.1.0+$(printf '%040d' 0 | tr 0 A)" push "$selected" >"$work/error" 2>&1; then
  echo 'packager accepted a noncanonical uppercase SHA suffix' >&2
  exit 1
fi
grep -Fq 'plugin version source revision does not match checkout HEAD' "$work/error"

package_actions '0.1.0' workflow_dispatch "$dispatch"
grep -Fq 'local-unverified:' "$gateway/dist/SOURCE_REVISION"

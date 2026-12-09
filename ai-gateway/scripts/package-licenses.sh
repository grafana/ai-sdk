#!/usr/bin/env bash
# Adds license and notice files to the built plugin package.
set -euo pipefail

fail() { echo "$*" >&2; exit 1; }

repo_root=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd -P)
gateway=$repo_root/ai-gateway
oss=true
go_dir=$gateway
frontend_root=$repo_root
dist=$gateway/dist
revision=local-unverified
source_revision='local-unverified: development build from an unverified working tree'

if (($#)); then
  oss=false
  go_dir=$PWD
  dist='' frontend_root='' revision=''
  usage="usage: $0 [--dist DIR --frontend-root DIR --upstream-revision SHA]"
  while (($#)); do
    [[ $# -ge 2 && -n "$2" ]] || fail "$usage"
    case "$1" in
      --dist) dist=$2 ;;
      --frontend-root) frontend_root=$2 ;;
      --upstream-revision) revision=$2 ;;
      *) fail "$usage" ;;
    esac
    shift 2
  done
  [[ -n "$dist" && -n "$frontend_root" && "$revision" =~ ^[0-9a-f]{40}$ ]] || fail "$usage"
fi

[[ -f "$dist/plugin.json" && -f "$dist/module.js" ]] || fail "build the plugin package before packaging licenses"
if [[ "$oss" == true && "${GITHUB_ACTIONS:-}" == true ]]; then
  head=$(git -C "$repo_root" rev-parse HEAD)
  version=$(jq -er '.info.version | strings' "$dist/plugin.json")
  if [[ "$version" =~ \+([0-9a-fA-F]{40})$ ]]; then
    [[ "${BASH_REMATCH[1]}" == "$head" ]] || fail "plugin version source revision does not match checkout HEAD"
    revision=$head
    source_revision=$head
  elif [[ "$head" == "${GITHUB_SHA:-}" ]]; then
    revision=$head
    source_revision=$head
  fi
fi
[[ -d "$frontend_root/ai-gateway/src" ]] || fail "expected a frontend workspace with ai-gateway/src"
executable=$(jq -er '.executable | select(test("^[a-zA-Z0-9_-]+$"))' "$dist/plugin.json") || fail "plugin.json must name the backend executable"
work=$(mktemp -d "$dist/.package-licenses.XXXXXX")
trap 'rm -rf "$work"' EXIT
licenses=$work/licenses
mkdir -p "$licenses/grafana-ai-gateway" "$licenses/grafana-ai-sdk"
cp "$gateway/LICENSE" "$gateway/NOTICE" "$licenses/grafana-ai-gateway/"
cp "$repo_root/LICENSE" "$repo_root/NOTICE" "$licenses/grafana-ai-sdk/"

copy_license_files() {
  local source=$1 destination=$2 file copied=false
  mkdir -p "$destination"
  for file in "$source"/LICENSE* "$source"/LICENCE* "$source"/NOTICE* "$source"/COPYING*; do
    [[ -f "$file" ]] || continue
    cp "$file" "$destination/"
    copied=true
  done
  [[ "$copied" == true ]] || fail "no license or notice files in $source"
}

for arch in amd64 arm64; do
  output=$licenses/backend-linux_$arch
  mkdir -p "$output/modules"
  binary=$dist/${executable}_linux_$arch
  linked=$(go version -m -json "$binary" | jq -ce --arg arch "$arch" --argjson oss "$oss" '
    select(.Main.Path and ([.Settings[] | {key: .Key, value: .Value}] | from_entries |
      .GOOS == "linux" and .GOARCH == $arch)) |
    (.Deps // []) + (if $oss then [.Main + {CommandModule: true}] else [] end)
  ') || fail "expected a Go linux/$arch backend: $binary"
  : >"$output/THIRD_PARTY_MODULES.txt"
  [[ "$linked" != '[]' ]] || continue
  paths=()
  while IFS= read -r module; do
    paths+=("$module")
  done <<<"$(jq -r '.[].Path' <<<"$linked")"
  modules=$(cd "$go_dir" && go list -mod=readonly -m -json "${paths[@]}" | jq -rs --argjson linked "$linked" --arg gateway "$gateway" '
    (map({key: .Path, value: .}) | from_entries) as $metadata |
    $linked[] as $module |
    ($module.Replace // $module) as $built |
    $metadata[$module.Path] as $resolved |
    ($resolved.Replace // $resolved) as $source |
    if ($source.Dir // "") == "" then error("missing source directory: " + $module.Path)
    elif (if $module.CommandModule then $resolved.Main and $source.Dir == $gateway
          else ($built.Version // "(devel)") == "(devel)" and
               ($resolved.Main or ($resolved.Replace and ($source.Version // "") == "")) end) then
      [$module.Path, "local", "-", $source.Dir]
    elif $built.Path == $source.Path and $built.Version == $source.Version and
         ($built.Sum // "") != "" and $built.Sum == $source.Sum then
      [$built.Path, $built.Version, $built.Sum, $source.Dir]
    else error("module source does not match the binary: " + $module.Path) end | @tsv
  ' | LC_ALL=C sort -u)
  while IFS=$'\t' read -r module version checksum directory; do
    if [[ "$version" == local ]]; then
      directory=$(cd "$directory" && pwd -P)
      case "$directory" in "$repo_root" | "$repo_root"/*) ;; *) fail "unexpected local module: $module" ;; esac
      version=$revision
      if [[ "$directory" != "$gateway" ]]; then
        directory=$repo_root
      fi
    fi
    printf '%s\t%s\t%s\n' "$module" "$version" "$checksum" >>"$output/THIRD_PARTY_MODULES.txt"
    copy_license_files "$directory" "$output/modules/${module}@${version}"
  done <<<"$modules"
done

frontend=$licenses/frontend
mkdir -p "$frontend"
: >"$frontend/THIRD_PARTY_MODULES.txt"
for bundle in "$dist"/*.js; do
  [[ -f "$bundle.map" ]] || fail "missing source map: $bundle.map"
done
packages=$(node - "$frontend_root/ai-gateway/src" "$dist"/*.js.map <<'NODE'
const fs = require('node:fs');
const path = require('node:path');
const [context, ...maps] = process.argv.slice(2);
const directories = new Set();
for (const map of maps) {
  const { sources } = JSON.parse(fs.readFileSync(map, 'utf8'));
  if (!Array.isArray(sources)) throw new Error(`missing sources in ${map}`);
  for (const source of sources) {
    const relative = source.replace(/^webpack:\/\/[^/]*\//, '');
    if (relative.startsWith('webpack/runtime/')) {
      directories.add(path.resolve(context, '../node_modules/webpack'));
    } else if (relative !== './node_modules/grafana-public-path.js') {
      const match = relative.match(/^((?:.*\/)?node_modules\/)((?:@[^/]+\/)?[^/]+)\/.+/);
      if (match) directories.add(path.resolve(context, match[1], match[2]));
    }
  }
}
for (const directory of directories) {
  const { name, version } = JSON.parse(fs.readFileSync(path.join(directory, 'package.json'), 'utf8'));
  if (typeof name !== 'string' || !/^(?:@[a-z0-9._-]+\/)?[a-z0-9_-][a-z0-9._-]*$/i.test(name) ||
      typeof version !== 'string' || !/^\d[\w.+-]*$/.test(version)) {
    throw new Error(`invalid package name or version in ${directory}/package.json`);
  }
  console.log(`${name}\t${version}\t${directory}`);
}
NODE
)
if [[ -n "$packages" ]]; then
  while IFS=$'\t' read -r package version directory; do
    printf '%s\t%s\n' "$package" "$version" >>"$frontend/THIRD_PARTY_MODULES.txt"
    copy_license_files "$directory" "$frontend/modules/${package}@${version}"
  done <<<"$packages"
  LC_ALL=C sort -u -o "$frontend/THIRD_PARTY_MODULES.txt" "$frontend/THIRD_PARTY_MODULES.txt"
fi

rm -rf "$dist/licenses"
mv "$licenses" "$dist/licenses"
if [[ "$oss" == true ]]; then
  printf '%s\n' "$source_revision" >"$dist/SOURCE_REVISION"
fi

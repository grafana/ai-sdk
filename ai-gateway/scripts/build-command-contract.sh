#!/usr/bin/env bash
set -euo pipefail

output=${1:?give an invocation-owned output directory}
[[ "$output" = /* && -d "$output" ]]
cd "$(dirname "${BASH_SOURCE[0]}")/.."
export GOWORK=off
case ${2:-} in
  '') tags=() ;;
  --replay-tls) tags=(-tags=gatewaytest) ;;
  *) exit 2 ;;
esac
go build -race -mod=readonly ${tags[@]+"${tags[@]}"} -o "$output/gateway" ./pkg
go build -race -mod=readonly -o "$output/plugin-host" ./test/platformhost/cmd/plugin-host

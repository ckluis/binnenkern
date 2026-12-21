#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PGHOST=127.0.0.1
prefix="bk_fleet_$(date +%s)_$$"
createdb -w "${prefix}_north"
trap 'dropdb -w "${prefix}_north"' EXIT
createdb -w "${prefix}_south"
trap 'dropdb -w "${prefix}_south"; dropdb -w "${prefix}_north"' EXIT
export BK_POOL_NORTH="postgres://127.0.0.1/${prefix}_north?sslmode=disable"
export BK_POOL_SOUTH="postgres://127.0.0.1/${prefix}_south?sslmode=disable"
if [[ "${1:-}" == --measure ]]; then
 BK_MEASURE=1 go test -count=1 -v -run '^TestFleetDatabases$' ./cmd/binnenkern
 exit
fi
go test -race -count=1 -v -run 'TestFleetDatabases|TestBoundedFleet' ./cmd/binnenkern
createdb -w "${prefix}_jobs"
trap 'dropdb -w "${prefix}_jobs"; dropdb -w "${prefix}_south"; dropdb -w "${prefix}_north"' EXIT
BK_POOL_JOBS="postgres://127.0.0.1/${prefix}_jobs?sslmode=disable" go test -race -count=1 -v -run '^TestParkedTenant$' ./framework

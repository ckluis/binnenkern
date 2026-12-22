#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db north
export BK_POOL_NORTH="postgres://127.0.0.1/$db?sslmode=disable"
scratch_db south
export BK_POOL_SOUTH="postgres://127.0.0.1/$db?sslmode=disable"
if [[ "${1:-}" == --measure ]]; then
 BK_MEASURE=1 go test -count=1 -v -run '^TestFleetDatabases$' ./cmd/binnenkern
 exit
fi
go test -race -count=1 -v -run 'TestFleetDatabases|TestBoundedFleet' ./cmd/binnenkern
scratch_db jobs
BK_POOL_JOBS="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -v -run '^TestParkedTenant$' ./framework

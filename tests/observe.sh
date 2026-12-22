#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db observe_south
export BK_OBS_SECOND="postgres://127.0.0.1/$db?sslmode=disable"
scratch_db observe
BK_OBS_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run 'TestObservation' -v ./framework

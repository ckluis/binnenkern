#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/.."
db="bk_observe_test_$(date +%s)_$$"
export PGHOST=127.0.0.1
createdb -w "$db"
trap 'dropdb -w "$db"' EXIT
second="${db}_south"
createdb -w "$second"
trap 'dropdb -w "$db"; dropdb -w "$second"' EXIT
export BK_OBS_SECOND="postgres://127.0.0.1/$second?sslmode=disable"
BK_OBS_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run 'TestObservation' -v ./framework

#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
export PGHOST=127.0.0.1
prefix="bk_hub_$(date +%s)_$$"
dbs=()
cleanup(){ for db in "${dbs[@]}";do dropdb -w "$db"; done; }
trap cleanup EXIT
for key in NORTH SOUTH HUB; do
 db="${prefix}_$(echo "$key"|tr A-Z a-z)"
 createdb -w "$db"
 dbs+=("$db")
 export "BK_$key=postgres://127.0.0.1/$db?sslmode=disable"
done
go test -race -count=1 -run '^TestFoundry$' -v ./cmd/binnenkern
go test -race -count=1 -run '^TestPublicPortfolioProjection$' -v ./framework

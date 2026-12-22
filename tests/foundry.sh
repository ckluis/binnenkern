#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
for key in NORTH SOUTH HUB; do
 scratch_db "$(echo "$key"|tr A-Z a-z)"
 export "BK_$key=postgres://127.0.0.1/$db?sslmode=disable"
done
go test -race -count=1 -run '^TestFoundry$' -v ./cmd/binnenkern
go test -race -count=1 -run '^TestPublicPortfolioProjection$' -v ./framework

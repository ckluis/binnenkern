#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
db="bk_integrity_$(date +%s)_$$"
export PGHOST=127.0.0.1
createdb -w "$db"
trap 'dropdb -w "$db"' EXIT
BK_INTEGRITY_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestIntegrity$' -v ./framework

db_guide="${db}_guide"
createdb -w "$db_guide"
trap 'dropdb -w "$db_guide"; dropdb -w "$db"' EXIT
BK_GUIDE_TEST_DATABASE="postgres://127.0.0.1/$db_guide?sslmode=disable" go test -race -count=1 -run '^TestGuidedPlan$' -v ./framework

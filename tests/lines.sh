#!/usr/bin/env bash
# Documents with lines on a disposable local PostgreSQL database.
set -euo pipefail
cd "$(dirname "$0")/.."
db="bk_lines_$(date +%s)_$$"
export PGHOST=127.0.0.1
createdb -w "$db"
trap 'dropdb -w "$db"' EXIT
BK_LINES_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestDocumentLines$' -v ./framework

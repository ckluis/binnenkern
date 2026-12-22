#!/usr/bin/env bash
# Lists that stay in PostgreSQL. The same pages come from memory and from the
# database, totals per day match the records, and the tests of documents pass with no record kept in memory.
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db long
BK_FAR_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestLongLists$' -v ./framework
drop_db
scratch_db totals
BK_TOTALS_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestStoredTotals$' -v ./framework
drop_db
BK_KEEP=0 bash tests/lines.sh

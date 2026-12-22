#!/usr/bin/env bash
# History rows, two processes and the upgrade, on a disposable local PostgreSQL database.
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db history
BK_HISTORY_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestHistoryRows$' -v ./framework

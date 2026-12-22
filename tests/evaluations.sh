#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db eval
BK_EVAL_DB="postgres://127.0.0.1/$db?sslmode=disable" go test -count=1 -race -run 'TestEvalPostgres|TestOutcomeContracts' -v ./framework
BK_MONEY_DB="postgres://127.0.0.1/$db?sslmode=disable" go test -count=1 -race -run '^TestPairedCurrency$' -v ./framework

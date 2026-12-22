#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db integrity
BK_INTEGRITY_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestIntegrity$' -v ./framework

scratch_db guide
BK_GUIDE_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestGuidedPlan$' -v ./framework

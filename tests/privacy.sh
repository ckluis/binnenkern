#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db privacy
BK_PRIVACY_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run TestPrivacy -v ./framework
scratch_db lifecycle
BK_LIFECYCLE_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run TestPrivacyMaintenance -v ./framework

#!/usr/bin/env bash
# An updated application on a database of its earlier version.
set -euo pipefail
cd "$(dirname "$0")/.."
export PGHOST=127.0.0.1
db="bk_upgrade_$(date +%s)_$$"
createdb -w "$db"
trap 'dropdb -w "$db"' EXIT
BK_UPGRADE_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestUpgradeDatabase$' -v ./framework

#!/usr/bin/env bash
# An updated application on a database of its earlier version.
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db upgrade
BK_UPGRADE_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestUpgradeDatabase$' -v ./framework
drop_db
# The same with every list left in PostgreSQL.
scratch_db upgrade_long
BK_KEEP=0 BK_UPGRADE_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run '^TestUpgradeDatabase$' -v ./framework
drop_db
# A change that is stopped at any step leaves everything as it was.
scratch_db stopped
BK_KEEP=0 BK_STOP_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -timeout 20m -run '^TestUpgradeStopped$' -v ./framework
drop_db
# What people save during such a change ends up as if they saved it before.
scratch_db meanwhile
BK_MEANWHILE_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -timeout 20m -run '^TestUpgradeMeanwhile$' -v ./framework

#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/.."
db="bk_privacy_test_$(date +%s)_$$"
export PGHOST=127.0.0.1
createdb -w "$db"
trap 'dropdb -w "$db"' EXIT
BK_PRIVACY_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run TestPrivacy -v ./framework
other="bk_lifecycle_test_$(date +%s)_$$"
createdb -w "$other"
trap 'dropdb -w "$db"; dropdb -w "$other"' EXIT
BK_LIFECYCLE_DATABASE="postgres://127.0.0.1/$other?sslmode=disable" go test -race -count=1 -run TestPrivacyMaintenance -v ./framework

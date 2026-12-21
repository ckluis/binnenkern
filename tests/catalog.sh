#!/usr/bin/env bash
cd "$(dirname "$0")/.." || exit 1
set -eu
db="bk_catalog_test_$(date +%s)_$$"
export PGHOST=127.0.0.1
createdb -w "$db"
trap 'dropdb -w "$db"' EXIT
BK_KERN_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run TestKernDatabase -v ./framework

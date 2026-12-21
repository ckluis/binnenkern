#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/.."
db="bk_product_test_$(date +%s)_$$"
export PGHOST=127.0.0.1
createdb -w "$db"
trap 'dropdb -w "$db"' EXIT
BK_PRODUCT_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run 'Test(ProductDatabase|ContractExtension)' -v ./framework

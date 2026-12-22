#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
scratch_db product
BK_PRODUCT_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -run 'Test(ProductDatabase|ContractExtension)' -v ./framework

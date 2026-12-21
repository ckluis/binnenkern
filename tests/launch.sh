#!/usr/bin/env bash
# Run in a clean checkout. The optional database stage needs a disposable
# local PostgreSQL cluster and permission to create and remove test databases.
set -euo pipefail
cd "$(dirname "$0")/.."
go mod verify
go vet ./...
go test -race -count=1 ./...
node --test tests/*.test.mjs
for app in fieldwork dispatch; do
 go run ./cmd/binnenkern evals replay -app "apps/$app" >/dev/null
done
bash tests/starter.sh
if [[ "${1:-}" == --postgres ]]; then
 for suite in evaluations foundry fleet platform product observe privacy restore lines history; do
  bash "tests/$suite.sh"
 done
fi

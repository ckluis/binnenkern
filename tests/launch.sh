#!/usr/bin/env bash
# Run in a clean checkout. The optional database stage needs a disposable
# local PostgreSQL cluster and permission to create and remove test databases.
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
go mod verify
go vet ./...
# All of them take about ten minutes on GitHub, which is where Go stops by itself.
go test -race -count=1 -timeout 40m ./...
node --test tests/*.test.mjs
# An app folder can point at a live database, so replay on copies without its
# local settings.
unset BINNENKERN_DATABASE_URL
copies="$scratch/copies"
mkdir "$copies"
for app in fieldwork dispatch; do
 rsync -a --exclude=.data "apps/$app" "$copies/"
 go run ./cmd/binnenkern evals replay -app "$copies/$app" >/dev/null
done
bash tests/starter.sh
if [[ "${1:-}" == --postgres ]]; then
 for suite in evaluations foundry fleet signup platform product observe privacy restore lines long history upgrade; do
  bash "tests/$suite.sh"
 done
fi

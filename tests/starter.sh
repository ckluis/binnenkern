#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT
go build -o "$tmp/binnenkern" ./cmd/binnenkern
cd "$tmp"
# No repository, running database, inherited credentials or server needed.
run() { env -i PATH="$PATH" HOME="$tmp" ./binnenkern "$@"; }
run new my-books
test "$(cat my-books/catalog.key)" = my_books
test ! -e my-books/.data
if run new my-books 2>/dev/null; then exit 1; fi
run test -app my-books
run doctor -app my-books
run ask "Which books am I reading?" -app my-books
run resource project_prj -app my-books > project.json
run package -app my-books -snapshot project.json > proposal.json
grep -q project_prj project.json
grep -q field:prj_name proposal.json
if run resource project_bok -app my-books 2>/dev/null; then exit 1; fi
# Prove a generated application actually enforces its Help examples.
cp my-books/examples.json original.json
sed 's/"IDs":\[\]/"IDs":[999999]/' original.json > my-books/examples.json
if run test -app my-books > failure.log 2>&1; then echo "broken Help example passed"; exit 1; fi
grep -q "No reading sessions yet" failure.log
mv original.json my-books/examples.json
run test -app my-books

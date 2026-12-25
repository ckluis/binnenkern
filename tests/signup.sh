#!/usr/bin/env bash
# Signing up without help on a disposable local PostgreSQL. Every workspace gets
# a database of its own, and its name says which run made it.
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
export BK_SIGNUP_TEST_PREFIX="bk_scratch_$$_"
for name in TestSignUp TestSignUpLimits TestSignUpInterrupted TestSignUpSettings; do
  scratch_db signup
  BK_SIGNUP_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -v -run "^$name\$" ./framework
  drop_db
done
scratch_db signup
BK_SIGNUP_TEST_DATABASE="postgres://127.0.0.1/$db?sslmode=disable" go test -race -count=1 -v -run '^TestSignUpServer$' ./cmd/binnenkern

#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
go build -o "$d/bench" ./tests/bench
for off in 1 0 0 1 1 0; do
 db="bk_observe_mix_$(date +%s)_$$_$RANDOM"
 createdb -w -h 127.0.0.1 "$db"
 trap 'dropdb -w -h 127.0.0.1 "$db";rm -rf "$d"' EXIT
 printf 'observation_off=%s ' "$off"
 BK_BENCH_MIXED=1 BK_BENCH_OFF="$off" "$d/bench" apps/fieldwork "postgres://127.0.0.1/$db?sslmode=disable"
 count="$(psql -X -w -h 127.0.0.1 -d "$db" -Atc 'SELECT count(*) FROM bk_fieldwork.obs_event')"
 echo "persisted=$count"
 [[ "$count" == "$((800*(1-off)))" ]]
 dropdb -w -h 127.0.0.1 "$db"
 trap 'rm -rf "$d"' EXIT
done

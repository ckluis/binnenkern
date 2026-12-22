#!/usr/bin/env bash
set -euo pipefail
cd "$(dirname "$0")/.."
source tests/scratch.sh
d="$scratch"
n=0
go build -o "$d/bench" ./tests/bench
for off in 1 0 0 1 1 0; do
 n=$((n+1))
 scratch_db "mix_$n"
 printf 'observation_off=%s ' "$off"
 BK_BENCH_MIXED=1 BK_BENCH_OFF="$off" "$d/bench" apps/fieldwork "postgres://127.0.0.1/$db?sslmode=disable"
 count="$(psql -X -w -h 127.0.0.1 -d "$db" -Atc 'SELECT count(*) FROM bk_fieldwork.obs_event')"
 echo "persisted=$count"
 [[ "$count" == "$((800*(1-off)))" ]]
 drop_db
done

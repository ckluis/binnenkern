#!/usr/bin/env bash
# Prepares a fresh Ubuntu machine, such as a GitHub runner, for the scripts that
# need PostgreSQL. Do not run it on your own computer: it lets every local
# program into the database. With a number it also moves the clock that many days
# ahead, to find tests that only pass today.
set -euo pipefail
[[ "${CI:-}" == true ]] || { echo "only for a throwaway machine" >&2; exit 1; }
conf=$(ls -d /etc/postgresql/*/main | sort -V | tail -1)
printf 'local all all trust\nhost all all 127.0.0.1/32 trust\n' | sudo tee "$conf/pg_hba.conf" >/dev/null
# Tests that run together need more connections. The machine is thrown away, so
# PostgreSQL does not have to wait for the disk.
printf "max_connections = 400\nfsync = off\nsynchronous_commit = off\nfull_page_writes = off\n" | sudo tee "$conf/conf.d/tests.conf" >/dev/null
sudo systemctl restart postgresql
for i in $(seq 30); do sudo -u postgres psql -Atc 'SELECT 1' >/dev/null 2>&1 && break; sleep 1; done
sudo -u postgres createuser -s "$(id -un)"
psql -X -h 127.0.0.1 -d postgres -Atc 'SHOW server_version' -c 'SHOW max_connections' -c 'SHOW fsync'
if [[ "${1:-0}" != 0 ]]; then
  sudo timedatectl set-ntp false || true
  sudo date -s "+$1 days"
fi

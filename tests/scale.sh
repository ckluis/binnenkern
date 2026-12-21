#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")/.."
d=$(mktemp -d)
trap 'rm -rf "$d"' EXIT
go build -o "$d/bench" ./tests/bench
mkdir "$d/app"
rsync -a --exclude=.data apps/fieldwork/ "$d/app/"
for n in 0 1000 10000 25000;do
python3 - "$d/app/seed.json" "$n" <<'PY'
import sys,json
s=json.load(open('apps/fieldwork/seed.json'));a=s['accounts']
a.extend(dict(a[0],name=f'Example {i}',id=50000+i) for i in range(int(sys.argv[2])))
json.dump(s,open(sys.argv[1],'w'));print('accounts',len(a),flush=True)
PY
db="bk_cto_$(date +%s)_$$_$n"
createdb -w -h 127.0.0.1 "$db"
trap 'dropdb -w -h 127.0.0.1 "$db";rm -rf "$d"' EXIT
"$d/bench" "$d/app" "postgres://127.0.0.1/$db?sslmode=disable"
dropdb -w -h 127.0.0.1 "$db"
trap 'rm -rf "$d"' EXIT
done

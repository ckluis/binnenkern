#!/usr/bin/env bash
# Only synthetic, disposable databases. No existing installations.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
export PGHOST=127.0.0.1
unset BINNENKERN_PRIVACY_KEY BINNENKERN_TENANT BINNENKERN_IDENTITIES BINNENKERN_READER_TOKEN BINNENKERN_STRICT_TEXT
export BINNENKERN_PASSWORD="synthetic-only"
root="$(mktemp -d)"
base="bk_recovery_test_$(date +%s)_$$"
createdb -w "$base"
trap 'dropdb -w "$base"' EXIT
createdb -w "${base}_restore"
trap 'if [[ -n "${pid:-}" ]]; then kill "$pid" 2>/dev/null || true; wait "$pid" || true; fi; dropdb -w "$base"; dropdb -w "${base}_restore"; rm -rf "$root"' EXIT
export BINNENKERN_KEY_DIRECTORY="$root/keys" BINNENKERN_ERASURE_DIRECTORY="$root/orders"
mkdir "$root/keys" "$root/orders"
go build -o "$root/bk" ./cmd/binnenkern
go build -o "$root/mirror" ./cmd/mirror
port="$(python3 -c 'import socket;s=socket.socket();s.bind(("127.0.0.1",0));print(s.getsockname()[1])')"
start(){
 "$root/bk" -port "$port" &
 pid=$!
 for n in {1..80}; do
  if curl -sf -u "demo:$BINNENKERN_PASSWORD" "http://127.0.0.1:$port/api/privacy" >/dev/null; then return; fi
  sleep .1
 done
 exit 1
}
stop(){ kill "$pid";wait "$pid" || true;unset pid; }
export BINNENKERN_DATABASE_URL="postgres://127.0.0.1/$base?sslmode=disable"
"$root/bk" -init-db
pg_dump -w -Fc -f "$root/pre.dump" "$base"
start
"$root/mirror" -port "$port" -out "$root/copy"
python3 - "$port" "$root" <<'PY'
import sys, json, pathlib, urllib.request as u, base64
base="http://127.0.0.1:"+sys.argv[1]+"/"
def call(path,incoming=None):
 req=u.Request(base+path,data=json.dumps(incoming).encode() if incoming else None,headers={'Authorization':'Basic '+base64.b64encode(b'demo:synthetic-only').decode(),'Content-Type':'application/json'})
 return json.load(u.urlopen(req))
assert call('api/contacts/201')['con_name']=='Elena Brooks'
# Simulate an existing copy from an earlier version that retained PII.
p=next((pathlib.Path(sys.argv[2])/'copy').glob('*.json'))
d=json.loads(p.read_bytes())
d["legacy"]="Elena Brooks"
p.write_text(json.dumps(d))
for x in [dict(operation="rotate"),dict(operation="pseudonymize",resource="contacts",id=201)]:
 path='api/privacy/cleanup'
 preview=call(path,x)
 assert call(path,dict(x,confirm=preview['confirmation'],revision=preview['revision']))['applied']
assert call('api/privacy')['lifecycle']['pending']==1
PY
"$root/mirror" -port "$port" -out "$root/copy"
if grep -q "Elena Brooks" "$root"/copy/*.json;then exit 1;fi
psql -X -w -At -d "$base" -c "select count(*) from bk_fieldwork.privacy_deliveries where acknowledged is null" |grep -qx 0
stop
pg_restore -w -e -d "${base}_restore" "$root/pre.dump"
export BINNENKERN_DATABASE_URL="postgres://127.0.0.1/${base}_restore?sslmode=disable"
if "$root/bk" -check >"$root/guard" 2>&1; then exit 1;fi
grep -q 'outstanding erasure' "$root/guard"
"$root/bk" -replay-privacy
"$root/bk" -replay-privacy
start
curl -sf -u "demo:$BINNENKERN_PASSWORD" "http://127.0.0.1:$port/api/contacts/201" |grep -q 'Removed 201'
stop
echo "Restored contact remained pseudonymized. Mirror acknowledged after rewrite."

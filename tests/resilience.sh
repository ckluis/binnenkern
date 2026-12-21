#!/usr/bin/env bash
# Two real processes, one disposable database and one intentionally offline host.
set -euo pipefail
cd "$(dirname "$0")/.."
umask 077
dir="$(mktemp -d)"
db="bk_rehearsal_$(date +%s)_$$"
export PGHOST=127.0.0.1
createdb -w "$db"
trap 'dropdb -w "$db";rm -rf "$dir"' EXIT
unset BINNENKERN_PASSWORD BINNENKERN_KEY_DIRECTORY BINNENKERN_ERASURE_DIRECTORY BINNENKERN_READER_TOKEN BINNENKERN_PRIVACY_KEY BINNENKERN_PROVIDER BINNENKERN_DESTINATIONS BK_OFFLINE
export BINNENKERN_IDENTITIES="$dir/identities.json" BINNENKERN_TENANT=alpha BINNENKERN_DATABASE_URL="postgres://127.0.0.1/$db?sslmode=disable"
echo '[{"login":"editor","role":"admin","user":1,"secret":"test-editor"},{"login":"employee","role":"rep","user":1,"secret":"test-employee"}]' > "$BINNENKERN_IDENTITIES"
go build -o "$dir/server" ./cmd/binnenkern
"$dir/server" -app apps/fieldwork -init-db
python3 - "$dir" <<'PY'
import concurrent.futures as cf, http.client as http, json,os,pathlib,socket,sys,subprocess,time
d=pathlib.Path(sys.argv[1])
hosts={k+'.test':dict(Tenant=k,Dir='apps/fieldwork',DatabaseEnv=env,IdentityFile=os.environ['BINNENKERN_IDENTITIES']) for k,env in [('alpha','BINNENKERN_DATABASE_URL'),('offline','BK_OFFLINE')]}
(d/'fleet.json').write_text(json.dumps(hosts))
ports=[]
procs=[]
def request(i,path,body=None,host='alpha.test',key=None,editor=False,lose=False):
 h={'Host':host,'Authorization':'Bearer test-'+('editor' if editor else 'employee'),'Content-Type':'application/json'}
 if key:h['Idempotency-Key']=key
 c=http.HTTPConnection('127.0.0.1',ports[i],timeout=10)
 try:
  c.request('POST' if body else 'GET',path,json.dumps(body) if body else None,h)
  res=c.getresponse()
  if lose:return
  return res.status,res.read()
 finally:c.close()
try:
 for i in range(2):
  with socket.socket() as s:
   s.bind(('127.0.0.1',0));ports.append(s.getsockname()[1])
  procs.append(subprocess.Popen([d/'server','-port',str(ports[i]),'-fleet',d/'fleet.json']))
  for n in range(150):
   try:
    code,body=request(i,'/app/')
    if code==200 and b'Route optimization' in body:break
   except OSError:pass
   time.sleep(.1)
  else:raise RuntimeError('healthy tenant failed to start')
  assert request(i,'/app/',host='offline.test')[0]==503
  assert request(i,'/app/',host='unknown.test')[0]==404
 rpc=lambda name,args:dict(jsonrpc='2.0',id=1,method='tools/call',params=dict(name=name,arguments=args))
 # Lose a successful response body, then retry through another process.
 body=rpc('act_win_deal',dict(id=100,version=1))
 request(0,'/mcp',body,key='once',lose=True)
 code,retry=request(1,'/mcp',body,key='once')
 assert code==200 and json.loads(json.loads(retry)['result']['content'][0]['text'])['replayed'],retry
 assert json.loads(request(1,'/api/opportunities/100')[1])['opp_version']==2
 assert request(0,'/api/tasks',editor=True)[1].count(b'Schedule customer onboarding')==1
 rounds=int(os.getenv("BK_ROUNDS","40"))
 assert 1<=rounds<=10000
 def worker(j):
  path,payload=[('/app/accounts',None),('/app/opportunities',None),('/mcp',rpc('help_goal',{'query':'win deal'})),('/api/reports/pipeline',None),('/mcp',rpc('capabilities',dict(resource='opportunities',id=100))),('/mcp',dict(jsonrpc='2.0',id=1,method='tools/list'))][j%6]
  samples=[]
  for n in range(rounds):
   if j>=6:
    path='/mcp';payload=rpc('update_opportunities',{'opp_id':101+j-6,'opp_version':n+1,'opp_amount':100000+n})
   start=time.monotonic()
   code,raw=request((j+n)%2,path,payload,editor=j>=6)
   samples.append((time.monotonic()-start)*1000)
   assert code==200 and b'"isError":true' not in raw and b'"error":' not in raw,(j,n,path,code,raw[:160])
  return samples
 with cf.ThreadPoolExecutor(max_workers=8) as pool: samples=list(pool.map(worker,range(8)))
 for k,v in [('mixed reads',samples[:6]),('writes',samples[6:])]:
  ts=sorted(sum(v,[]))
  print(k,len(ts),'p95 %.2f ms p99 %.2f ms'%(ts[int(len(ts)*.95)],ts[int(len(ts)*.99)]))
 for row in [101,102]:assert json.loads(request(0,'/api/opportunities/'+str(row),editor=True)[1])['opp_version']==rounds+1
finally:
 for p in procs:
  p.terminate();p.wait(timeout=5)
PY

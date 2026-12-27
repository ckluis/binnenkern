// A form marked data-offline goes on without a connection. This answers what
// the page asks of the server, as far as the device knows, and keeps what was
// finished until the server has it. The names are those of Offline in app.json.
;(()=>{
 const viewer=document.currentScript.dataset.viewer||''
 const store='bk-offline'+pageBase,prefix='bk-unsent|'+pageBase+'|',device='bk-device'+pageBase
 const net=globalThis.fetch.bind(globalThis)
 const form=()=>one('form[data-offline]')
 const path=name=>service('/api/offline/'+name)
 const list=()=>{
  const out=[]
  try{for(let i=0;i<localStorage.length;i++){const key=localStorage.key(i);if(key.startsWith(prefix))out.push([key,JSON.parse(localStorage.getItem(key))])}}catch{/* Nothing is kept here. */}
  return out.sort((a,b)=>a[1].at<b[1].at?-1:1)
 }
 let book,away=false,asking,refused=''
 const down=response=>[502,503,504].includes(response.status)
 // A connection that hangs is no connection.
 async function quick(url,options={},wait=6000){
  const limit=AbortSignal.timeout(wait)
  const response=await net(url,{...options,signal:options.signal?AbortSignal.any([options.signal,limit]):limit})
  if(down(response))throw TypeError('no server')
  return response
 }
 const reached=()=>quick(service('/api/revision'),{},4000).then(()=>true,()=>false)
 const now=()=>new Date(Date.now()+(book?.ahead||0))
 const random=()=>Array.from(crypto.getRandomValues(new Uint8Array(16)),n=>n.toString(16).padStart(2,'0')).join('')

 // What the device keeps is for the person who fetched it.
 async function remember(name){
  if(!globalThis.caches||!isSecureContext)return
  const box=await caches.open(store),response=await quick(path(name),{},20000)
  if(signedOut(response)||!response.ok){if([401,403].includes(response.status)||signedOut(response)){book=undefined;await caches.delete(store)}return}
  const data=await response.json()
  if(!data.open){book=undefined;return void await caches.delete(store)}
  book={data,viewer,ahead:Date.parse(data.now)-Date.now()}
  await box.put('/'+store+'/'+name,new Response(JSON.stringify(book)))
  await navigator.serviceWorker?.register('/offline-worker.js',{scope:'/'})
  if(remember.done)return
  // The page itself, without what is only of interest now, and all it uses.
  const own=await quick(location.pathname+'?offline=1',{headers:{Accept:'text/html'}},20000)
  if(!own.ok||signedOut(own))return
  await box.put(location.pathname,own)
  const parts=new Set(performance.getEntriesByType('resource').filter(x=>/^(script|link|css|img)$/.test(x.initiatorType)).map(x=>new URL(x.name)).filter(u=>u.origin===location.origin&&!u.pathname.includes('/api/')).map(u=>u.pathname+u.search))
  for(const part of parts)try{const x=await net(part);if(x.ok)await box.put(part,x)}catch{/* It works without. */}
  remember.done=true
 }
 async function recall(name){
  if(!globalThis.caches)return
  const kept=await (await caches.match('/'+store+'/'+name))?.json()
  if(kept&&kept.viewer!==viewer)return void await caches.delete(store)
  book=kept
 }

 // The document as the form has it, with the prices of this device.
 function read(form,body){
  const f=book.data.form,l=f.items,p=f.payments,rows={},values={},sent={asks:{},lines:[],payments:[]}
  const free=new Set([...(f.asks||[]),f.key,...Object.keys(book.data.gives)])
  if(body.get('_id')||form.dataset.record)return {problem:say('This was started with the connection, and goes on when it is back.')}
  for(const [name,value] of body){
   if(name.startsWith('_')||value.trim()==='')continue
   const m=/^(\w+)\[(\d+)\]\[(\w+)\]$/.exec(name)
   if(m)((rows[m[1]]||={})[m[2]]||={})[m[3]]=value
   else if(f.shapes[name]&&name!==f.route)continue
   else if(!free.has(name)){
    if(value==='0')continue
    const input=form.elements.namedItem(name),label=(input?.getAttribute?.('aria-label')||input?.labels?.[0]?.firstChild?.textContent||'').trim()
    return {problem:label?say('{1} needs the connection. Leave it empty for now.',label):say('This needs the connection.')}
   }else if(f.asks?.includes(name))values[name]=sent.asks[name]=isNaN(value)?value:Number(value)
  }
  const lines={[l.Resource]:[]},places=[]
  if(p)lines[p.Resource]=[]
  for(const [at,row] of Object.entries(rows[l.Resource]||{})){
   if(!row[l.Item])continue
   const item=book.data.items.find(x=>x.id===Number(row[l.Item])),many=Number(row[l.Quantity]||0),unit=Number(row[l.Unit]||0)
   const price=item?.prices.findLast(x=>x.unit===unit&&x.from<=many)
   if(!price)return {problem:say('The price of this is not on this device. Take it off, or wait for the connection.')}
   const other=Object.keys(row).find(k=>![l.Item,l.Quantity,l.Unit,...(l.Asks||[])].includes(k)&&!/_id$/.test(k))
   if(other)return {problem:say('This needs the connection.')}
   const asks={}
   for(const k of l.Asks||[]){
    if(row[k]!==undefined)asks[k]=isNaN(row[k])?row[k]:Number(row[k])
    else if(price.usual?.[k])asks[k]=price.usual[k]
   }
   lines[l.Resource].push({...price.keeps,...asks,[l.Quantity]:many})
   places.push({at:Number(at),item,unit})
   sent.lines.push({...price,title:item.title,quantity:many,asks})
  }
  for(const row of Object.values(p&&rows[p.Resource]||{})){
   if(!row[p.Way])continue
   const way=book.data.ways.find(x=>x.id===Number(row[p.Way])),amount=Number(row[p.Amount]||0)
   if(!way)return {problem:say('This way to pay needs the connection.')}
   lines[p.Resource].push({...way.keeps,[p.Amount]:amount})
   sent.payments.push({id:way.id,keeps:way.keeps,mark:way.mark,amount})
  }
  // What a line gets from the document is part of the document.
  const parent={...book.data.head.keeps,...values}
  const out=workOut(f,{values:parent,lines}),wrong=out.problem
  return {out,places,sent,total:out.values[f.total],problem:wrong?wrong.field.refusal||say('{1} cannot be {2}.',wrong.field.label,wrong.value):''}
 }
 const money=(n,unit)=>new Intl.NumberFormat(document.documentElement.lang||'en',unit?{style:'currency',currency:unit}:{maximumFractionDigits:6}).format(n)
 function shown(route,values){
  const out={}
  for(const f of book.data.form.shapes[route]){const v=values[f.name];if(typeof v==='number')out[f.name]={input:String(v),text:money(v,/^[A-Z]{3}$/.test(f.unit||'')&&f.unit)}}
  for(const [k,v] of Object.entries(values))if(typeof v==='string')out[k]={input:v,text:v}
  return out
 }
 const reply=(data,status=200,more={})=>new Response(typeof data==='string'?data:JSON.stringify(data),{status,headers:{'Content-Type':typeof data==='string'?'text/plain':'application/json',...more}})
 function calculate(form,body){
  const x=read(form,body)
  if(!x.out)return reply({problem:x.problem})
  const f=book.data.form,l=f.items,lines={}
  for(const [route,rows] of Object.entries(x.out.lines))lines[route]=rows.map((row,i)=>{
   const out=shown(route,row)
   if(route!==l.Resource)return {...out,_row:i}
   const {at,item,unit}=x.places[i]
   out._row=at
   if(l.Unit)out[l.Unit]={input:String(unit),text:item.units.find(u=>u.id===unit)?.name||'',options:item.units}
   return out
  })
  return reply({record:shown(f.route,x.out.values),lines,problem:x.problem})
 }
 function codes(form,url){
  const code=url.searchParams.get('code').trim().toLowerCase(),out=[]
  for(const item of book.data.items)for(const c of item.codes||[])if(c.code.toLowerCase()===code)out.push(c.unit?{route:form.dataset.packs,id:c.unit,title:item.units.find(u=>u.id===c.unit)?.name||c.code,of:item.id,about:item.title,ofRoute:form.dataset.from}:{route:form.dataset.from,id:item.id,title:item.title})
  return reply(out)
 }
 function search(url){
  const words=(url.searchParams.get('q')||'').toLowerCase().split(/\s+/).filter(Boolean),group=Number(url.searchParams.get('group'))
  const fits=book.data.items.filter(x=>(!group||x.group===group)&&words.every(w=>x.title.toLowerCase().includes(w)||(x.codes||[]).some(c=>c.code.toLowerCase().includes(w)))).sort((a,b)=>a.title.localeCompare(b.title))
  const doc=document.implementation.createHTMLDocument(''),box=one('[data-results]').cloneNode(false),shape=one('template[data-offline-item]'),price=book.data.form.items.Keeps[0]
  const unit=book.data.form.shapes[book.data.form.items.Resource].find(f=>f.name===price)?.unit
  for(const x of fits.slice(0,60)){
   const tile=shape.content.firstElementChild.cloneNode(true)
   tile.dataset.take=x.id;tile.dataset.title=x.title
   one('[data-name]',tile).textContent=x.title
   const cost=one('[data-price]',tile);if(cost)cost.textContent=x.prices[0]?money(x.prices[0].keeps[price],unit):''
   box.append(tile)
  }
  if(!fits.length){const p=doc.createElement('p');p.className='docempty';p.textContent=say('Nothing on this device fits.');box.append(p)}
  doc.body.append(box)
  for(const old of all('[data-groups]')){
   const next=old.cloneNode(true)
   for(const a of all('[data-group]',next))a.dataset.active=String((Number(new URL(a.href,location.href).searchParams.get('group'))||0)===group)
   doc.body.append(next)
  }
  return reply(doc.documentElement.outerHTML)
 }
 function finish(form,body){
  if(body.get('_then')!==book.data.form.action)return reply(say('This needs the connection.'),422)
  const x=read(form,body)
  if(x.problem)return reply(x.problem,422)
  if(!x.sent.lines.length||Number(one('[data-due]',form)?.dataset.value||0)>0)return reply(say('This is not finished yet.'),422)
  let key=body.get(book.data.form.key)
  // A copy of this page in another tab can have the same key for another sale.
  if(localStorage.getItem(prefix+key))key=random()
  const doc={key,at:now().toISOString(),name:book.data.name,head:book.data.head,total:x.total,...x.sent}
  try{localStorage.setItem(prefix+key,JSON.stringify(doc))}catch{return reply(say('This device has no room left. Write it down on paper.'),422)}
  tell()
  return reply(shown(book.data.form.route,x.out.values),200,{'X-Offline':'yes'})
 }
 // The answer never came, so nobody knows if it was saved. Ask first.
 async function before(form,key,total){
  const response=await quick(path(form.dataset.offline)+'?key='+encodeURIComponent(key)),was=response.ok&&await response.json()
  if(!was?.record)return
  // Somebody parked it with this key. The server says what is wrong.
  if(!was.finished)return
  const name=book.data.form.key.slice(0,4)+'id'
  if(Math.abs(was.total-total)<1e-9)return reply({[name]:was.record})
  form.elements[book.data.form.key].value=''
  return reply(say('This was saved already, but with another amount, as number {1}. Look at that one first.',was.record),422)
 }
 function job(form,url,options={}){
  const u=new URL(url,location.href),method=options.method||'GET'
  if(u.pathname===service('/query/calculate')&&options.body?.get?.('_resource')===form.dataset.calculate)return {here:()=>calculate(form,options.body)}
  if(u.pathname===service('/api/codes'))return {here:()=>codes(form,u)}
  if(method==='GET'&&u.pathname===location.pathname&&u.searchParams.has('q'))return {here:()=>search(u)}
  if(method==='POST'&&u.href===form.action&&options.body?.get){
   const input=book&&form.elements[book.data.form.key]
   if(!input||options.body.get('_then')!==book.data.form.action)return {here:()=>finish(form,options.body),wait:20000}
   const tried=input.value
   input.value||=random();options.body.set(input.name,input.value);keep(form)
   return {here:()=>finish(form,options.body),wait:20000,first:tried&&(()=>before(form,tried,Number(one('[data-total]',form)?.dataset.value||0)))}
  }
 }
 globalThis.fetch=async(url,options)=>{
  const f=form(),work=f&&typeof url==='string'&&job(f,url,options)
  if(!work)return net(url,options)
  if(!away||!book)try{
   return await work.first?.()||await quick(url,options,work.wait)
  }catch(error){
   if(options?.signal?.aborted||!book||await reached())throw error
   lost()
  }
  return work.here()
 }

 // One line on the page says how it is.
 function tell(){
  const waiting=list(),f=form()
  for(const box of all('[data-offline-unsent]')){
   const own=waiting.filter(([,x])=>!box.dataset.session||String(x.head.session)===box.dataset.session)
   box.hidden=!own.length
   const text=one('[data-text]',box)||box
   text.textContent=own.length?say('On this device {1} still wait to be sent, for {2} together.',own.length,money(own.reduce((n,[,x])=>n+x.total,0),box.dataset.unit)):''
  }
  if(!f)return
  f.toggleAttribute('data-away',away)
  for(const b of all('[data-tender]:not(form)',f)){const off=away&&book&&!book.data.ways.some(x=>String(x.id)===b.dataset.tender);if(off!==('off' in b.dataset)){b.disabled=off;off?b.dataset.off='':delete b.dataset.off}}
  const bar=one('[data-offline-bar]')
  if(!bar)return
  const old=book&&now()-Date.parse(book.data.head.made)>book.data.days*864e5
  const text=away?!book?say('No connection. Nothing can be saved until it is back.'):old?say('No connection, and the prices here are old. You can go on, and somebody checks it later.'):say('No connection. You can go on, and it is sent later.'):refused
  bar.textContent=[text,waiting.length?say('Waiting on this device: {1}.',waiting.length):''].filter(Boolean).join(' ')
  bar.hidden=!bar.textContent
  bar.toggleAttribute('data-away',away)
 }
 // The products on the page are those that can be sold now.
 const again=()=>one('form[data-offline] [data-enter]')?.dispatchEvent(new Event('input',{bubbles:true}))
 function lost(){
  if(!away){away=true;tell();again()}
  clearTimeout(asking)
  asking=setTimeout(async()=>{if(await reached())back();else lost()},5000)
 }
 async function back(){
  clearTimeout(asking);away=false;tell()
  await flush()
  const f=form()
  if(f){await remember(f.dataset.offline).catch(()=>{});tell();again();one('[name]',f)?.dispatchEvent(new Event('input',{bubbles:true}))}
 }
 // One tab sends at a time. Whatever the server has is gone from here.
 async function flush(){
  if(away||!list().length)return tell()
  const run=async()=>{
   let aside=0,sent=0
   refused=''
   for(const [key,doc] of list()){
    let response
    try{response=await quick(path(doc.name),{method:'POST',body:JSON.stringify(doc)},20000)}catch{break}
    if(signedOut(response)){refused=say('You are signed out. Sign in to send what waits here.');break}
    if(!response.ok){refused=response.status===403?say('You may not send what waits here. Somebody who may has to sign in on this device.'):await response.text();if(response.status===422)continue;break}
    const answer=await response.json()
    localStorage.removeItem(key);sent++
    if(!answer.record)aside++
   }
   tell()
   if(sent)notice(aside?say('Sent: {1}. Somebody has to look at {2} of them.',sent,aside):say('Sent: {1}.',sent))
  }
  await (navigator.locks?navigator.locks.request(store,{ifAvailable:true},lock=>lock&&run()):run())
  await report()
 }
 // Whoever closes the session sees which devices still have something.
 let told=''
 async function report(always){
  if(away||!book?.data.device)return
  const own=list().map(x=>x[1]).filter(x=>x.head.session===book.data.head.session)
  const text=JSON.stringify([book.data.head.session,own.length])
  if(!always&&text===told)return
  let key;try{key=localStorage.getItem(device);if(!key)localStorage.setItem(device,key=random())}catch{return}
  const response=await quick(path(book.data.name)+'/device',{method:'POST',body:JSON.stringify({device:key,waiting:own.length,amount:own.reduce((n,x)=>n+x.total,0)})}).catch(()=>null)
  if(response?.ok)told=text
 }
 // The document stays on this device, and the next one can start.
 globalThis.keptHere=async(form,response)=>{
  const data=await response.json()
  for(const row of all('[data-line]',form))dropLine(row)
  for(const x of all('dialog[open]',form))x.close()
  form.reset();forgetKept(form);form.sent=false
  if(form.elements[book.data.form.key])form.elements[book.data.form.key].value=''
  delete form.dataset.dirty;delete form.sendKey
  const done=one('dialog[data-offline-done]')
  if(done){for(const x of all('[data-show]',done))x.textContent=data[x.dataset.show]?.text||'';done.showModal()}
  // The submit is still going on, and stops a calculation.
  setTimeout(()=>one('[name]',form)?.dispatchEvent(new Event('input',{bubbles:true})))
 }
 window.addEventListener('online',()=>{if(away)reached().then(yes=>yes&&back());else flush()})
 window.addEventListener('offline',()=>{if(form())reached().then(yes=>yes||lost())})
 window.addEventListener('storage',e=>{if(e.key?.startsWith(prefix))tell()})
 document.addEventListener('click',e=>{if(e.target.closest?.('[data-offline-send]'))flush()})
 document.addEventListener('DOMContentLoaded',async()=>{
  const name=form()?.dataset.offline
  if(name){
   await recall(name).catch(()=>{})
   await remember(name).then(()=>report(true)).catch(async()=>{if(!await reached())lost()})
   setInterval(()=>{if(!away)remember(name).then(()=>{tell();return report(true)}).catch(()=>{})},6e5)
  }else if(globalThis.caches){
   // Somebody else signed in on this device.
   for(const key of await caches.keys().catch(()=>[]))if(key.startsWith('bk-offline'))for(const x of await (await caches.open(key)).keys())if(new URL(x.url).pathname.startsWith('/'+key)){
    const kept=await (await caches.match(x)).json().catch(()=>null)
    if(kept?.viewer!==viewer&&key===store)await caches.delete(key)
   }
  }
  tell();flush()
  setInterval(()=>{if(!away&&list().length)flush()},3e4)
 })
})()

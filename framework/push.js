// The stream of the server says what changed, so a page shows it at once. It
// holds no value of a record. Without it the page asks every few seconds.
let stream,streaming=false,told=0,heard=new Set(),asked=0,looking=false,lookAgain=false,watched='',present=new Set()
const watching=()=>[...new Set(all('[data-live]').map(x=>x.dataset.live))].filter(Boolean).slice(0,6).join(' ')
function listen(){
 if(helperIn||!window.EventSource||document.hidden||!one('main[live],main[record]'))return
 const now=watching()
 if(stream&&stream.readyState!==EventSource.CLOSED&&now===watched)return
 stream?.close();watched=now;streaming=false
 const query=new URLSearchParams(now?now.split(' ').map(x=>['about',x]):[])
 stream=new EventSource(service('/api/live')+(now?'?'+query:''))
 stream.onmessage=e=>{
  const x=JSON.parse(e.data)
  document.dispatchEvent(new CustomEvent('bk-news',{detail:x}))
  streaming=true;told=Math.max(told,x.rev)
  if(x.start){if(x.rev>revision||String(x.model)!==model){heard=null;catchUp()}return}
  if(x.more)heard=null
  else for(const list of x.lists.split(','))if(list)heard?.add(list)
  if(x.lists)catchUp(x)
 }
 stream.addEventListener('people',e=>{present=new Set(JSON.parse(e.data)?.map(String));showPeople()})
 stream.addEventListener('writing',e=>showWriting(JSON.parse(e.data)))
 stream.addEventListener('answer',e=>document.dispatchEvent(new CustomEvent('bk-answer',{detail:JSON.parse(e.data)})))
 stream.onerror=()=>{streaming=false}
}
// One look at a time. News that comes meanwhile makes it look once more.
async function catchUp(news){
 if(busy||drag||document.hidden||one('main[still]'))return
 if(looking){lookAgain=true;return}
 looking=true
 try{
  do{lookAgain=false;asked=Date.now();await(dialog?.open?refreshPanel(news):refresh(false,news));news=undefined}while(lookAgain&&!busy&&!drag)
 }catch{/* The next look finds it. */}
 finally{looking=false}
}
setInterval(()=>{
 if(streaming&&told<=(dialog?.open&&shownRevision?shownRevision:revision)&&Date.now()-asked<60000)return
 catchUp()
 if(stream?.readyState===EventSource.CLOSED&&Date.now()-asked<4000&&Math.random()<.05)listen()
},3000)
function showPeople(){
 for(const x of all('[data-person]')){
  const here=present.has(x.dataset.person)
  if(here!=='here' in x.dataset){if(here)x.dataset.here='';else delete x.dataset.here}
 }
 for(const x of all('[data-present]'))x.hidden=!present.has(x.dataset.present)
}
const writers=new Map()
function showWriting(news){
 const {about,name,done,at}=news
 if(news.spot)return document.dispatchEvent(new CustomEvent('bk-spot',{detail:news}))
 if(at||at===''&&news.done)document.dispatchEvent(new CustomEvent('bk-writer',{detail:news}))
 if(at)return
 const key=about+' '+name
 clearTimeout(writers.get(key)?.timer)
 if(done){writers.delete(key);return paintWriting()}
 writers.set(key,{about,name,timer:setTimeout(()=>{writers.delete(key);paintWriting()},6000)})
 paintWriting()
}
function paintWriting(){
 for(const x of all('[data-writing]')){
  const names=[...writers.values()].filter(w=>w.about===x.dataset.writing).map(w=>w.name)
  x.textContent=!names.length?'':names.length>2?say('Several people are writing'):names.length>1?say('{1} and {2} are writing',...names):say('{1} is writing',names[0])
 }
}
let toldWriting=0
document.addEventListener('input',e=>{
 const about=e.target.matches?.('textarea[data-mentions]')&&e.target.form?.elements.do?.value==='post'&&e.target.dataset.mentions
 if(!about||!streaming||!e.target.value.trim()||Date.now()-toldWriting<3000||!watched.split(' ').includes(about))return
 toldWriting=Date.now()
 sayWriting({about})
})
const sayWriting=body=>fetch(service('/api/live'),{method:'POST',headers:{'X-By-Itself':'1'},body:new URLSearchParams(body)}).catch(()=>{})
// Whoever sent a message is not writing any more.
document.addEventListener('submit',e=>{
 const about=toldWriting&&one('textarea[data-mentions]',e.target)?.dataset.mentions
 if(about){toldWriting=0;sayWriting({about,done:1})}
})
let leaving
document.addEventListener('visibilitychange',()=>{
 clearTimeout(leaving)
 // A browser keeps few connections to one server, so a page behind others gives
 // its own back.
 if(document.hidden)leaving=setTimeout(()=>{stream?.close();stream=undefined;streaming=false},20000)
 else{listen();catchUp()}
})
window.addEventListener('pagehide',()=>{stream?.close();stream=undefined;streaming=false})
window.addEventListener('pageshow',e=>{if(e.persisted)listen()})
document.addEventListener('bk-refresh',()=>{listen();showPeople();paintWriting()})
document.addEventListener('DOMContentLoaded',()=>{asked=Date.now();listen()})

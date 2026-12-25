// A canvas that several people draw on at once. As with a text, the page holds
// the pieces as the server last had them and as they stand here. What differs
// goes to the server a moment later, and what others did comes back.
const canvasWords=['note','text','box','oval'],canvasGrid=8
const canvasSizes={note:[200,120],text:[240,48],box:[200,96],oval:[180,112],frame:[640,420],record:[280,120],file:[320,240]}
const canvasNames={note:say('Note'),text:say('Text'),box:say('Box'),oval:say('Oval'),frame:say('Frame'),line:say('Line'),record:say('Card'),file:say('Picture or file')}
const canvasKeys={v:'choose',h:'hand',n:'note',t:'text',r:'box',o:'oval',f:'frame',l:'line',c:'record'}
const canvasIcons={choose:'M5 3l13 8-6 1.5L9 19z',hand:'M12 3v18M3 12h18M12 3l-3 3m3-3l3 3M12 21l-3-3m3 3l3-3M3 12l3-3m-3 3l3 3M21 12l-3-3m3 3l-3 3',note:'M4 4h16v11l-5 5H4zM15 20v-5h5',text:'M5 6V4h14v2M12 4v16M9 20h6',box:'M4 6h16v12H4z',oval:'M12 5c5 0 9 3 9 7s-4 7-9 7-9-3-9-7 4-7 9-7z',frame:'M7 3v18M17 3v18M3 7h18M3 17h18',line:'M5 19L19 5M19 5h-7M19 5v7',record:'M3 6h18v12H3zM7 10h6M7 14h10',file:'M4 5h16v14H4zM4 16l5-5 4 4 3-3 4 4M15.5 9.5h.01',
 out:'M5 12h14',in:'M5 12h14M12 5v14',fit:'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',undo:'M9 7L4 12l5 5M4 12h10a5 5 0 010 10h-2',redo:'M15 7l5 5-5 5M20 12H10a5 5 0 000 10h2',copy:'M9 9h11v11H9zM5 15H4V4h11v1',front:'M5 4h14M12 20V9m-5 5l5-5 5 5',back:'M5 20h14M12 4v11m-5-5l5 5 5-5',turn:'M4 12a8 8 0 0114-5l2 2M20 4v5h-5M20 12a8 8 0 01-14 5l-2-2M4 20v-5h5',remove:'M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13',edit:'M4 20l4-1L19 8l-3-3L5 16z'}
const canvasIcon=name=>{const s=document.createElementNS('http://www.w3.org/2000/svg','svg'),p=document.createElementNS('http://www.w3.org/2000/svg','path');s.setAttribute('viewBox','0 0 24 24');s.setAttribute('aria-hidden','true');p.setAttribute('d',canvasIcons[name]);s.append(p);return s}
const canvasRound=n=>Math.round(n/canvasGrid)*canvasGrid
const canvasMod=/Mac|iP/.test(globalThis.navigator?.platform||'')?'⌘':'Ctrl '
// canvasEdge is where a line from the middle of a piece leaves it.
function canvasEdge(x,to){
 const cx=x.x+x.w/2,cy=x.y+x.h/2,dx=to.x+to.w/2-cx,dy=to.y+to.h/2-cy
 if(!dx&&!dy)return [cx,cy]
 const a=x.w/2+4,b=x.h/2+4,k=x.kind==='oval'?1/Math.hypot(dx/a,dy/b):Math.min(dx?a/Math.abs(dx):Infinity,dy?b/Math.abs(dy):Infinity)
 return [cx+dx*k,cy+dy*k]
}
const canvasInside=(x,box)=>x.x>=box.x&&x.y>=box.y&&x.x+x.w<=box.x+box.w&&x.y+x.h<=box.y+box.h
function canvasAround(list){
 if(!list.length)return null
 const x=Math.min(...list.map(p=>p.x)),y=Math.min(...list.map(p=>p.y))
 return {x,y,w:Math.max(...list.map(p=>p.x+p.w))-x,h:Math.max(...list.map(p=>p.y+p.h))-y}
}
const canvasFields=['kind','x','y','w','h','color','from','to']

// CanvasPieces is what stands on a canvas, without how it looks.
class CanvasPieces{
 constructor(about){Object.assign(this,{about,base:new Map(),now:new Map(),order:[],cards:{},removed:new Map(),past:[],future:[],at:'',rev:0})}
 get(key){return this.now.get(key)}
 list(){return this.order.map(k=>this.now.get(k)).filter(Boolean)}
 set(key,change){this.now.set(key,{...this.now.get(key),...change})}
 add(x){const key=x.key||textKey();this.now.set(key,{text:'',color:this.colors?.[0]||'yellow',x:0,y:0,w:200,h:120,from:'',to:'',...x,key});this.order.push(key);this.removed.delete(key);return key}
 remove(key){
  for(const x of this.list())if(x.key===key||x.kind==='line'&&(x.from===key||x.to===key)){
   if(this.base.has(x.key))this.removed.set(x.key,this.base.get(x.key).text)
   this.now.delete(x.key)
  }
  this.order=this.order.filter(k=>this.now.has(k))
 }
 // act does something that can be taken back in one go.
 act(run,before=new Map(this.now)){
  const out=run?.(),list=[]
  for(const key of new Set([...before.keys(),...this.now.keys()]))if(before.get(key)!==this.now.get(key))list.push({key,was:before.get(key)||null,now:this.now.get(key)||null})
  if(list.length){this.past.push(list);if(this.past.length>200)this.past.shift();this.future=[]}
  return out
 }
 // undo takes back what was done here, and leaves what others did since.
 undo(from=this.past,to=this.future){
  const list=from.pop();if(!list)return null
  const before=new Map(this.now),back=[],lines=x=>(x.was||x.now).kind==='line'
  for(const y of [...list].sort((a,b)=>lines(a)-lines(b))){
   const cur=this.now.get(y.key)
   if(!y.was){if(cur)this.remove(y.key)}
   else if(!cur){if(y.was.kind!=='line'||this.now.has(y.was.from)&&this.now.has(y.was.to))this.add(y.was)}
   else{
    const next={...cur,text:y.now?merged(y.now.text,cur.text,y.was.text):cur.text}
    for(const f of canvasFields)if(y.now&&cur[f]===y.now[f])next[f]=y.was[f]
    this.now.set(y.key,next)
   }
  }
  for(const key of new Set([...before.keys(),...this.now.keys()]))if(before.get(key)!==this.now.get(key))back.push({key,was:before.get(key)||null,now:this.now.get(key)||null})
  to.push(back)
  return back.map(x=>x.key).filter(k=>this.now.has(k))
 }
 steps(){
  const out=[...this.removed].map(([key,was])=>({key,do:'remove',was})),lines=[]
  for(const x of this.list()){
   const b=this.base.get(x.key),y={}
   if(b){
    for(const f of canvasFields)if(x[f]!==b[f])y[f]=x[f]
    if(x.text!==b.text){y.text=x.text;y.was=b.text}
   }else{
    Object.assign(y,{kind:x.kind,text:x.text,color:x.color,x:x.x,y:x.y,w:x.w,h:x.h})
    if(x.kind==='line')Object.assign(y,{from:x.from,to:x.to})
    if(x.kind==='record')y.record=x.record
   }
   if(x.layer)y.layer=x.layer
   if(Object.keys(y).length)(x.kind==='line'?lines:out).push({key:x.key,...y})
  }
  // The pieces that a line joins come before it.
  return [...out,...lines].slice(0,900)
 }
 // sent remembers what a request says, so that the answer can be told apart
 // from what happens meanwhile.
 sent(steps){
  const out=new Map()
  for(const s of steps){
   if(s.do)this.removed.delete(s.key)
   else{const x=this.now.get(s.key);if(x?.layer){const {layer,...rest}=x;this.now.set(s.key,rest)}out.set(s.key,this.now.get(s.key))}
  }
  return out
 }
 take(news,sent=new Map(),held=new Set()){
  const there=new Set(news.order)
  for(const y of news.items){
   const {html,by,place,...x}=y,ref=sent.get(x.key)||this.base.get(x.key),mine=this.now.get(x.key)
   if(this.removed.has(x.key))this.removed.set(x.key,x.text)
   // Removed here while it was on its way to the server.
   else if(!mine&&sent.has(x.key))this.removed.set(x.key,x.text)
   else if(!mine)this.now.set(x.key,{...x,html,by})
   else{
    const next={...mine,html,by}
    for(const f of canvasFields)if((!ref||mine[f]===ref[f])&&!held.has(x.key))next[f]=x[f]
    next.text=ref?merged(ref.text,x.text,mine.text):x.text
    next.htmlOf=x.text
    this.now.set(x.key,next)
   }
   const n=this.now.get(x.key);if(n)n.htmlOf=x.text
   this.base.set(x.key,x)
  }
  for(const key of [...this.base.keys()])if(!there.has(key)){this.base.delete(key);this.now.delete(key);this.removed.delete(key)}
  // What the server left out, such as a line to a piece that is gone.
  for(const key of sent.keys())if(!there.has(key))this.now.delete(key)
  this.order=[...news.order.filter(k=>this.now.has(k)),...this.order.filter(k=>!there.has(k)&&this.now.has(k))]
  this.cards=news.cards;this.at=news.at||this.at;this.rev=news.rev;this.may=news.may;this.kinds=news.kinds;this.colors=news.colors;this.limit=news.limit
 }
}

class CanvasView{
 constructor(root){
  Object.assign(this,{root,about:root.dataset.canvas,data:new CanvasPieces(root.dataset.canvas),view:{x:0,y:0,z:1},chosen:new Set(),tool:'choose',els:new Map(),paths:new Map(),who:new Map(),retry:0})
  root.classList.add('bk-canvas');root.replaceChildren()
  this.top=make('div','bk-surface');this.top.tabIndex=0;this.top.setAttribute('role','group');this.top.setAttribute('aria-roledescription','canvas');this.top.setAttribute('aria-label',root.getAttribute('aria-label')||say('Canvas'))
  this.layer=make('div','bk-layer');this.svg=document.createElementNS('http://www.w3.org/2000/svg','svg');this.svg.setAttribute('class','bk-lines')
  const id='bk-arrow-'+textKey();this.arrow=id
  this.svg.innerHTML='<defs><marker id="'+id+'" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0 0L10 5L0 10z" fill="context-stroke" stroke="none"/></marker></defs>'
  this.layer.append(this.svg);this.top.append(this.layer)
  this.said=make('p','bk-sr');this.said.setAttribute('role','status')
  root.append(this.top,this.said)
  this.listen();this.sync(true)
 }
 tells(text){for(const x of all('[data-canvas-state="'+this.about+'"]'))x.textContent=stateWords[text]??text}
 tell(text){this.said.textContent=text}
 // ---- Where things are
 point(e){const r=this.top.getBoundingClientRect();return {x:(e.clientX-r.left-this.view.x)/this.view.z,y:(e.clientY-r.top-this.view.y)/this.view.z}}
 middle(){const r=this.top.getBoundingClientRect();return {x:(r.width/2-this.view.x)/this.view.z,y:(r.height/2-this.view.y)/this.view.z}}
 look(x,y,z){
  this.view={x,y,z:Math.min(3,Math.max(.1,z))}
  this.layer.style.transform='translate('+x+'px,'+y+'px) scale('+this.view.z+')'
  this.top.style.setProperty('--z',this.view.z);this.top.style.backgroundPosition=x+'px '+y+'px'
  this.top.style.backgroundSize=(this.view.z<.5?96:24)*this.view.z+'px '+(this.view.z<.5?96:24)*this.view.z+'px'
  if(this.percent)this.percent.textContent=Math.round(this.view.z*100)+'%'
  this.placeBar()
  clearTimeout(this.kept);this.kept=setTimeout(()=>{try{sessionStorage.setItem('bk-canvas-'+this.about,JSON.stringify(this.view))}catch{}},300)
 }
 zoom(z,at){
  const r=this.top.getBoundingClientRect(),px=at?at.clientX-r.left:r.width/2,py=at?at.clientY-r.top:r.height/2,old=this.view
  z=Math.min(3,Math.max(.1,z))
  this.look(px-(px-old.x)*z/old.z,py-(py-old.y)*z/old.z,z)
 }
 // begin shows everything, or on a small screen a part that can be read.
 begin(){
  this.fit();const r=this.top.getBoundingClientRect(),box=canvasAround(this.data.list().filter(x=>x.kind!=='line')),z=.6
  if(box&&this.view.z<.4)this.look(box.w*z<r.width?(r.width-box.w*z)/2-box.x*z:16-box.x*z,box.h*z<r.height?(r.height-40-box.h*z)/2-box.y*z:72-box.y*z,z)
 }
 fit(list=this.data.list().filter(x=>x.kind!=='line'),most=1){
  const box=canvasAround(list),r=this.top.getBoundingClientRect()
  if(!box||!r.width)return this.look(r.width/2,r.height/2,1)
  const room=r.width<600?24:64,z=Math.max(.1,Math.min(most,(r.width-room*2)/box.w,(r.height-room*2-40)/box.h))
  this.look((r.width-box.w*z)/2-box.x*z,(r.height-40-box.h*z)/2-box.y*z,z)
 }
 show(key){const x=this.data.get(key);if(x){const r=this.top.getBoundingClientRect();this.look(r.width/2-(x.x+x.w/2)*this.view.z,r.height/2-(x.y+x.h/2)*this.view.z,this.view.z)}}
 // ---- How it looks
 name(x){
  const card=this.data.cards[x.key]
  if(x.kind==='line'){const n=k=>{const y=this.data.get(k);return y?this.name(y):''};return say('Line from {1} to {2}',n(x.from),n(x.to))+(x.text?': '+x.text:'')}
  return canvasNames[x.kind]+(card?': '+(card.title||card.number):x.text&&x.kind!=='file'?': '+x.text.slice(0,120):'')
 }
 draw(){
  const seen=new Set(),list=this.data.list()
  list.forEach((x,i)=>{
   seen.add(x.key)
   if(x.kind==='line')return this.drawLine(x)
   let el=this.els.get(x.key)
   if(!el){
    el=make('div','bk-piece');el.id='k-'+x.key;el.dataset.key=x.key;el.tabIndex=-1;el.setAttribute('role','group')
    el.append(make('div','bk-words'));this.els.set(x.key,el);this.layer.append(el)
   }
   el.dataset.kind=x.kind;el.dataset.color=x.color
   el.style.left=x.x+'px';el.style.top=x.y+'px';el.style.width=x.w+'px';el.style.height=x.h+'px';el.style.zIndex=x.kind==='frame'?0:i+2
   el.setAttribute('aria-label',this.name(x)+(this.chosen.has(x.key)?', chosen':''))
   el.toggleAttribute('data-chosen',this.chosen.has(x.key))
   this.grips(el,x)
   const who=this.who.get(x.key);if(who)el.dataset.who=who.name;else delete el.dataset.who
   const face=JSON.stringify([x.kind,x.text,x.htmlOf===x.text&&x.html,this.data.cards[x.key]])
   if(el.face!==face&&this.editing?.key!==x.key){el.face=face;this.fill(el,x)}
  })
  const held=document.activeElement
  for(const [key,el] of this.els)if(!seen.has(key)){el.remove();this.els.delete(key);if(this.editing?.key===key)this.editing=null}
  for(const [key,el] of this.paths)if(!seen.has(key)){el.remove();this.paths.delete(key)}
  for(const key of [...this.chosen])if(!seen.has(key))this.chosen.delete(key)
  // Whoever had the focus on a piece that is gone keeps the keys of the canvas.
  if(held&&held!==document.body&&!held.isConnected)this.top.focus({preventScroll:true})
  this.root.toggleAttribute('data-blank',!list.length);this.root.toggleAttribute('data-may',!!this.data.may&&!this.fixed)
  if(this.back){this.back.disabled=!this.data.past.length;this.again.disabled=!this.data.future.length}
  this.showBar()
 }
 // grips are the corner that changes the size and the points that start a line.
 grips(el,x){
  const want=this.chosen.size===1&&this.chosen.has(x.key)&&this.data.may&&!this.fixed,has=one('.bk-size',el)
  if(!want){if(has)for(const y of all('.bk-size,.bk-pull',el))y.remove();return}
  if(has)return
  const size=make('span','bk-size');size.dataset.size='';el.append(size)
  if(x.kind!=='frame'&&this.data.kinds.includes('line'))for(const side of 'nesw'){const p=make('span','bk-pull');p.dataset.pull=side;el.append(p)}
 }
 fill(el,x){
  const box=one('.bk-words',el);box.replaceChildren()
  if(x.kind==='record'){
   const c=this.data.cards[x.key]
   if(!c)return box.append(make('small','',say('One moment')))
   const head=make('small','',c.number+' · '+c.noun)
   if(!c.open)return box.append(head,make('p','bk-closed',say('Your role does not open this')))
   const title=c.href?make('a','bk-title',c.title):make('strong','bk-title',c.title)
   if(c.href){title.href=service(c.href);title.dataset.open='';title.tabIndex=-1;title.draggable=false}
   const facts=make('div','bk-facts')
   for(const f of c.facts){const s=make('span','',f.value);s.dataset.kind=f.kind;s.title=f.label;facts.append(s)}
   box.append(head,title,facts)
  }else if(x.htmlOf===x.text&&x.html)box.innerHTML=x.html
  else inlineInto(box,x.text)
  for(const a of all('a',box)){a.tabIndex=-1;a.draggable=false}
  for(const i of all('img',box))i.draggable=false
 }
 drawLine(x){
  const a=this.data.get(x.from),b=this.data.get(x.to);let g=this.paths.get(x.key)
  if(!a||!b)return
  if(!g){
   g=document.createElementNS('http://www.w3.org/2000/svg','g');g.dataset.key=x.key;g.tabIndex=-1;g.setAttribute('role','group')
   g.innerHTML='<path class="bk-hit"/><path class="bk-line" marker-end="url(#'+this.arrow+')"/><text text-anchor="middle"/>'
   this.paths.set(x.key,g);this.svg.append(g)
  }
  const p=canvasEdge(a,b),q=canvasEdge(b,a),d='M'+p.map(Math.round)+'L'+q.map(Math.round)
  for(const path of g.querySelectorAll('path'))path.setAttribute('d',d)
  const t=g.querySelector('text');t.textContent=x.text;t.setAttribute('x',(p[0]+q[0])/2);t.setAttribute('y',(p[1]+q[1])/2-6)
  g.dataset.color=x.color;g.toggleAttribute('data-chosen',this.chosen.has(x.key));g.setAttribute('aria-label',this.name(x)+(this.chosen.has(x.key)?', chosen':''))
 }
 // ---- Choosing
 choose(keys,more){
  if(!more)this.chosen.clear()
  for(const k of keys)if(more&&this.chosen.has(k))this.chosen.delete(k);else this.chosen.add(k)
  this.draw()
  const one=[...this.chosen].at(-1)
  if(streaming&&this.data.may&&one!==this.toldKey){this.toldKey=one;sayWriting(one?{about:this.about,at:one}:{about:this.about,done:1})}
 }
 focus(key){(this.els.get(key)||this.paths.get(key)||this.top)?.focus({preventScroll:true})}
 picked(){return [...this.chosen].map(k=>this.data.get(k)).filter(Boolean)}
 use(tool){
  this.tool=tool;this.top.dataset.tool=tool
  for(const b of all('[data-tool]',this.root))if(b!==this.top)b.setAttribute('aria-pressed',b.dataset.tool===tool)
  if(tool==='line')this.tell(say('Drag from one piece to another'))
 }
 act(run,before){const out=this.data.act(run,before);this.draw();this.later();return out}
 undo(back){
  this.finish();const d=this.data,keys=back?d.undo(d.future,d.past):d.undo()
  if(!keys)return
  this.choose(keys);this.later();this.tell(back?say('Done again'):say('Taken back'))
 }
 // ---- Adding
 place(kind,x,y,more={}){
  const [w,h]=canvasSizes[kind]
  const key=this.act(()=>this.data.add({kind,x:canvasRound(x-w/2),y:canvasRound(y-h/2),w,h,color:kind==='note'?this.color||this.data.colors[0]:kind==='file'||kind==='record'||kind==='text'?this.data.colors[0]:this.color||this.data.colors.at(-1),...more}))
  this.choose([key]);this.focus(key)
  return key
 }
 // free finds a place in the middle of the view where nothing stands yet.
 free(kind){
  const [w,h]=canvasSizes[kind],m=this.middle(),all=this.data.list().filter(x=>x.kind!=='line'&&x.kind!=='frame')
  for(let i=0;i<40;i++){
   const at={x:m.x+(i%5)*(w+24)-w/2,y:m.y+Math.floor(i/5)*(h+24)-h/2,w,h}
   if(!all.some(x=>x.x<at.x+w&&x.x+x.w>at.x&&x.y<at.y+h&&x.y+x.h>at.y))return {x:at.x+w/2,y:at.y+h/2}
  }
  return m
 }
 start(kind,at){
  if(kind==='record')return this.find(at||this.free(kind))
  if(kind==='file')return this.askFile(at||this.free(kind))
  at||=this.free(kind)
  const key=this.place(kind,at.x,at.y)
  this.use('choose');this.edit(key)
 }
 join(from,to){
  if(from===to||this.data.list().some(x=>x.kind==='line'&&(x.from===from&&x.to===to)))return
  const key=this.act(()=>this.data.add({kind:'line',from,to,w:16,h:16,color:this.data.colors.at(-1)}));this.choose([key])
 }
 // find looks for a record to put on the canvas.
 find(at){
  this.asks?.remove()
  const form=this.asks=make('form','bk-canvas-find bk-float'),field=make('input'),list=make('div','bk-found');field.type='search';field.placeholder=say('Name or number');field.autocomplete='off';field.setAttribute('aria-label',say('Record for the card'))
  form.append(make('strong','',say('Put a record on the canvas')),field,list);this.root.append(form)
  let turn=0,first
  const close=()=>{form.remove();this.asks=null;this.use('choose');this.top.focus()}
  const pick=x=>{form.remove();this.asks=null;this.use('choose');const key=this.place('record',at.x,at.y,{record:x.resource+'/'+x.id});this.data.cards[key]={open:true,number:x.number,noun:x.noun,title:x.title,facts:[]};this.draw()}
  field.oninput=async()=>{
   const t=++turn,q=field.value.trim();if(!q){list.replaceChildren();return}
   await new Promise(done=>setTimeout(done,140));if(t!==turn)return
   try{
    const found=(await(await fetch(service('/api/commands?q=')+encodeURIComponent(q))).json()).records;if(t!==turn)return
    first=found[0]
    list.replaceChildren(...found.length?found.map(x=>{const b=make('button');b.type='button';b.append(make('span','',x.title),make('small','',x.number+' · '+x.noun));b.onclick=()=>pick(x);return b}):[make('p','',say('Nothing you can open has this name'))])
   }catch{list.replaceChildren(make('p','',say('No answer. Try again.')))}
  }
  form.onsubmit=e=>{e.preventDefault();e.stopPropagation();if(first)pick(first)}
  form.onkeydown=e=>{e.stopPropagation();if(e.key==='Escape'){e.preventDefault();close()}
   if(e.key==='ArrowDown'||e.key==='ArrowUp'){const b=[field,...all('button',list)],i=b.indexOf(document.activeElement)+(e.key==='ArrowDown'?1:-1);e.preventDefault();b[Math.max(0,Math.min(i,b.length-1))].focus()}}
  field.focus()
 }
 askFile(at){const input=make('input');input.type='file';input.multiple=true;input.onchange=()=>this.addFiles([...input.files],at);input.click();this.use('choose')}
 async addFiles(files,at){
  const limit=Number(this.root.dataset.files)||0
  if(!this.data.kinds.includes('file')||!limit)return notice(say('This canvas takes no files'))
  for(const file of files){
   if(file.size>limit){notice(say('{1} is larger than {2} MB',file.name,Math.round(limit/1048576)));continue}
   try{
    this.tells(say('Uploading {1}',file.name))
    const body=new FormData();body.append('about',this.about);body.append('file',file,file.name)
    const r=await fetch(service('/api/attachments'),{method:'POST',headers:{Accept:'application/json'},body})
    if(!r.ok)throw Error((await r.text()).trim()||say('The file could not be stored'))
    let size={}
    if(file.type.startsWith('image/')&&window.createImageBitmap)try{const b=await createImageBitmap(file),k=Math.min(1,480/b.width,480/b.height);size={w:Math.max(48,Math.round(b.width*k)),h:Math.max(48,Math.round(b.height*k))};b.close()}catch{}
    else size={w:280,h:64}
    this.place('file',at.x,at.y,{text:String((await r.json()).added[0].id),...size});at={x:at.x+32,y:at.y+32}
   }catch(e){notice(file.name+': '+e.message)}
  }
  this.tells('')
 }
 // become makes a record of a note, and puts its card where the note was.
 async become(x,make){
  const name=x.text.split('\n').map(t=>t.trim()).find(Boolean);if(!name)return notice(say('Write something in it first'))
  try{
   const r=await fetch(service('/api/'+make.route),{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({[make.field]:name.slice(0,make.limit||160),...make.with})})
   if(!r.ok)throw Error((await r.text()).trim())
   const made=await r.json(),id=made.id??Object.entries(made).find(([k])=>k.endsWith('_id'))?.[1]
   const key=this.act(()=>{
    const key=this.data.add({kind:'record',record:make.route+'/'+id,x:x.x,y:x.y,w:Math.max(x.w,canvasSizes.record[0]),h:canvasSizes.record[1],color:this.data.colors[0]})
    for(const l of this.data.list())if(l.kind==='line'){if(l.from===x.key)this.data.set(l.key,{from:key});if(l.to===x.key)this.data.set(l.key,{to:key})}
    this.data.remove(x.key);return key
   })
   this.choose([key]);notice(say('{1} made',make.label))
  }catch(e){notice(e.message)}
 }
 // ---- Writing in a piece
 edit(key,text){
  const x=this.data.get(key);if(!x||!this.data.may||this.fixed||x.kind==='record'||x.kind==='file')return
  this.finish()
  const field=make('textarea','bk-edit');field.value=x.text;field.maxLength=this.data.limit||4000;field.setAttribute('aria-label',say('Words'))
  this.editing={key,field,before:new Map(this.data.now)}
  if(x.kind==='line'){
   const g=this.paths.get(key).querySelector('text');field.rows=1;field.classList.add('bk-online');field.style.left=g.getAttribute('x')+'px';field.style.top=g.getAttribute('y')+'px';this.layer.append(field)
  }else{const el=this.els.get(key);el.dataset.editing='';one('.bk-words',el).replaceChildren(field);el.face=''}
  const grow=()=>{
   if(x.kind==='line'||x.kind==='frame')return
   const el=this.els.get(key),now=this.data.get(key);if(!el||!now)return
   field.style.height='0';const need=Math.ceil((field.scrollHeight+(x.kind==='oval'?48:24))/canvasGrid)*canvasGrid;field.style.height=''
   if(need>now.h){this.data.set(key,{h:need});el.style.height=need+'px'}
  }
  field.oninput=()=>{this.data.set(key,{text:field.value});grow();this.later()}
  field.onkeydown=e=>{
   e.stopPropagation()
   if(e.isComposing)return
   if(e.key==='Escape'||e.key==='Enter'&&(e.metaKey||e.ctrlKey||x.kind==='line'||x.kind==='frame')){e.preventDefault();this.finish();this.focus(key)}
   if(e.key==='Tab'){e.preventDefault();this.finish();this.beside(key)}
  }
  field.onblur=()=>setTimeout(()=>{if(this.editing?.field===field&&document.activeElement!==field)this.finish()},0)
  if(text!==undefined){field.value=text;field.oninput()}
  field.focus({preventScroll:true});field.setSelectionRange(field.value.length,field.value.length);this.showBar()
 }
 finish(){
  const e=this.editing;if(!e)return
  this.editing=null;const el=this.els.get(e.key);if(el){delete el.dataset.editing;el.face=''}else e.field.remove()
  const x=this.data.get(e.key),was=e.before.get(e.key)
  // An empty text can not be found again, so it goes.
  if(x&&x.kind==='text'&&!x.text.trim())this.act(()=>this.data.remove(e.key),e.before)
  else if(x!==was)this.act(null,e.before)
  else this.draw()
 }
 // beside starts the next note, joined to nothing, where there is room.
 beside(key){
  const x=this.data.get(key);if(!x||!canvasWords.includes(x.kind))return
  const next=this.act(()=>this.data.add({kind:x.kind,color:x.color,x:x.x+x.w+24,y:x.y,w:x.w,h:canvasSizes[x.kind][1]}));this.choose([next]);this.edit(next)
 }
 // ---- Changing what is chosen
 paint(color){this.color=color;this.act(()=>{for(const x of this.picked())this.data.set(x.key,{color})})}
 erase(){const n=this.chosen.size;if(!n)return;this.act(()=>{for(const k of [...this.chosen])this.data.remove(k)});this.top.focus({preventScroll:true});this.tell(n>1?say('{1} pieces removed',n):say('1 piece removed'))}
 layerTo(layer){this.act(()=>{const keys=this.data.order.filter(k=>this.chosen.has(k)),rest=this.data.order.filter(k=>!this.chosen.has(k));this.data.order=layer==='front'?[...rest,...keys]:[...keys,...rest];for(const k of layer==='front'?keys:keys.reverse())this.data.set(k,{layer})})}
 // withInside adds what stands in the chosen frames, which moves along.
 withInside(keys){
  const out=new Set(keys)
  for(const k of keys){const f=this.data.get(k);if(f?.kind==='frame')for(const x of this.data.list())if(x.kind!=='line'&&x.key!==k&&canvasInside(x,f))out.add(x.key)}
  return out
 }
 move(dx,dy){const keys=this.withInside(this.chosen);this.act(()=>{for(const k of keys){const x=this.data.get(k);if(x.kind!=='line')this.data.set(k,{x:x.x+dx,y:x.y+dy})}});const x=this.picked()[0];if(x)this.tell(say('Moved to {1}, {2}',x.x,x.y))}
 carry(keys=this.withInside(this.chosen)){const list=[...keys].map(k=>this.data.get(k)).filter(Boolean),has=new Set(list.map(x=>x.key));return [...list.filter(x=>x.kind!=='line'),...this.data.list().filter(x=>x.kind==='line'&&has.has(x.from)&&has.has(x.to))].map(({key,kind,text,x,y,w,h,color,record,from,to})=>({key,kind,text,x,y,w,h,color,record:record||this.data.cards[key]?.record,from,to}))}
 lay(list,dx,dy){
  const keys=new Map(list.map(x=>[x.key,textKey()]))
  const made=this.act(()=>{const out=[];for(const x of list){if(x.kind==='record'&&!x.record||x.kind==='file'&&x.about!==this.about&&x.about)continue;if(x.kind==='line'&&!(keys.has(x.from)&&keys.has(x.to)))continue;const {about,...y}=x;out.push(this.data.add({...y,key:keys.get(x.key),x:x.x+dx,y:x.y+dy,from:keys.get(x.from)||'',to:keys.get(x.to)||''}));if(x.kind==='record')this.data.cards[keys.get(x.key)]=this.data.cards[x.key]}return out})
  this.choose(made.filter(k=>this.data.get(k).kind!=='line'));return made
 }
 double(){const list=this.carry();if(list.length)this.lay(list,24,24)}
 // ---- The buttons
 button(name,label,run,keys){const b=make('button');b.type='button';b.title=label+(keys?' ('+keys+')':'');b.setAttribute('aria-label',label);b.append(canvasIcon(name));b.onclick=run;return b}
 tools(){
  if(this.bar)return
  const may=this.data.may&&!this.fixed,box=this.bar=make('div','bk-canvas-tools');box.setAttribute('role','toolbar');box.setAttribute('aria-label',say('Drawing'))
  if(may){
   const letter=t=>Object.keys(canvasKeys).find(k=>canvasKeys[k]===t)?.toUpperCase()
   const add=(tool,label)=>{const b=this.button(tool,label,()=>{if(tool==='file')return this.askFile(this.free('file'));if(tool==='record')return this.find(this.free('record'));this.use(this.tool===tool?'choose':tool)},letter(tool));b.dataset.tool=tool;if(tool!=='file'&&tool!=='record')b.setAttribute('aria-pressed',tool===this.tool)
    // From the keyboard there is no place to point at, so it comes in the middle.
    b.onkeydown=e=>{if((e.key==='Enter'||e.key===' ')&&canvasSizes[tool]){e.preventDefault();this.start(tool)}};box.append(b)}
   add('choose',say('Choose'));add('hand',say('Move the view'))
   for(const k of ['note','text','box','oval','frame','line','record'])if(this.data.kinds.includes(k))add(k,canvasNames[k])
   if(this.data.kinds.includes('file')&&this.root.dataset.files)add('file',say('Picture or file'))
   const back=this.back=this.button('undo',say('Undo'),()=>this.undo(),canvasMod+'Z'),again=this.again=this.button('redo',say('Redo'),()=>this.undo(true),canvasMod+'Shift Z');back.dataset.first='';box.append(back,again)
   this.root.append(box)
  }
  const zoom=make('div','bk-canvas-zoom');zoom.setAttribute('role','toolbar');zoom.setAttribute('aria-label',say('View'))
  this.percent=make('button','','100%');this.percent.type='button';this.percent.title=say('Actual size');this.percent.onclick=()=>this.zoom(1)
  zoom.append(this.button('out',say('Smaller'),()=>this.zoom(this.view.z/1.25),'-'),this.percent,this.button('in',say('Larger'),()=>this.zoom(this.view.z*1.25),'+'),this.button('fit',say('Show everything'),()=>this.fit(),'1'));this.root.append(zoom)
  if(may){const p=make('p','bk-canvas-blank',say('Press N for a note, or choose something below. Double-click writes anywhere.'));this.root.append(p)}
 }
 // showBar gives the buttons for what is chosen.
 showBar(){
  const list=this.picked(),key=JSON.stringify([list.map(x=>[x.key,x.kind,x.color]),!!this.editing])
  if(!list.length||!this.data.may||this.fixed||this.dragging){this.more?.remove();this.more=null;this.moreOf='';return}
  if(key!==this.moreOf||!this.more){
   const had=this.more?.contains(document.activeElement)&&document.activeElement.getAttribute('aria-label');this.more?.remove();this.moreOf=key
   const box=this.more=make('div','bk-canvas-more');box.setAttribute('role','toolbar');box.setAttribute('aria-label',say('What is chosen'))
   box.onpointerdown=e=>e.stopPropagation()
   if(list.some(x=>x.kind!=='record'&&x.kind!=='file'))for(const c of this.data.colors){const b=make('button','bk-color');b.type='button';b.dataset.color=c;b.title=c[0].toUpperCase()+c.slice(1);b.setAttribute('aria-label',b.title);b.setAttribute('aria-pressed',list.every(x=>x.color===c));b.onpointerdown=e=>e.preventDefault();b.onclick=()=>this.paint(c);box.append(b)}
   const x=list.length===1&&list[0]
   if(x&&x.kind==='line')box.append(this.button('turn',say('Turn around'),()=>this.act(()=>this.data.set(x.key,{from:x.to,to:x.from}))))
   if(x&&x.kind!=='record'&&x.kind!=='file')box.append(this.button('edit',say('Write'),()=>this.edit(x.key),'Enter'))
   if(x&&canvasWords.includes(x.kind)&&!this.editing){
    const kinds=canvasWords.filter(k=>k!==x.kind&&this.data.kinds.includes(k))
    let makes=[];try{makes=JSON.parse(this.root.dataset.make||'[]')}catch{}
    const pick=make('select');pick.setAttribute('aria-label',say('Turn into'));pick.append(new Option(say('Turn into'),''));kinds.forEach(k=>pick.append(new Option(canvasNames[k],k)));makes.forEach((m,i)=>pick.append(new Option(m.label,'make'+i)))
    pick.onchange=()=>{const v=pick.value;pick.value='';if(v.startsWith('make'))this.become(this.data.get(x.key),makes[v.slice(4)]);else if(v)this.act(()=>this.data.set(x.key,{kind:v}))};box.append(pick)
   }
   if(list.some(x=>x.kind!=='line'))box.append(this.button('copy',say('Make a copy'),()=>this.double(),canvasMod+'D'),this.button('front',say('To the front'),()=>this.layerTo('front'),']'),this.button('back',say('To the back'),()=>this.layerTo('back'),'['))
   box.append(this.button('remove',say('Remove'),()=>this.erase(),'Delete'));this.root.append(box)
   if(had)[...all('button',box)].find(b=>b.getAttribute('aria-label')===had)?.focus({preventScroll:true})
  }
  this.placeBar()
 }
 placeBar(){
  if(!this.more)return
  const list=this.picked().map(x=>{if(x.kind!=='line')return x;const a=this.data.get(x.from),b=this.data.get(x.to);if(!a||!b)return x;const p=canvasEdge(a,b),q=canvasEdge(b,a);return {x:(p[0]+q[0])/2,y:(p[1]+q[1])/2-12,w:0,h:24}}),box=canvasAround(list),r=this.top.getBoundingClientRect(),w=this.more.offsetWidth,h=this.more.offsetHeight;if(!box)return
  const v=this.view,mid=v.x+(box.x+box.w/2)*v.z,above=v.y+box.y*v.z-h-34,below=v.y+(box.y+box.h)*v.z+34
  this.more.style.left=Math.max(8,Math.min(mid-w/2,r.width-w-8))+'px';this.more.style.top=Math.max(8,Math.min(above>8?above:below,r.height-h-72))+'px'
 }
 // ---- Pointer and keys
 at(e){const el=e.target.closest?.('[data-key]');return el&&this.layer.contains(el)?el.dataset.key:''}
 listen(){
  const top=this.top,fingers=new Map();let pinch=null
  top.addEventListener('pointerdown',e=>{
   if(e.target.closest('textarea')||e.button===2)return
   if(e.pointerType==='touch'){fingers.set(e.pointerId,e);if(fingers.size===2){this.drop?.(true);const [a,b]=[...fingers.values()];pinch={far:Math.hypot(a.clientX-b.clientX,a.clientY-b.clientY),z:this.view.z,x:(a.clientX+b.clientX)/2,y:(a.clientY+b.clientY)/2};return}}
   if(fingers.size>1)return
   this.finish();this.down(e)
  })
  top.addEventListener('pointermove',e=>{
   if(!fingers.has(e.pointerId))return;fingers.set(e.pointerId,e);if(!pinch||fingers.size!==2)return
   const [a,b]=[...fingers.values()],far=Math.hypot(a.clientX-b.clientX,a.clientY-b.clientY),x=(a.clientX+b.clientX)/2,y=(a.clientY+b.clientY)/2
   this.look(this.view.x+x-pinch.x,this.view.y+y-pinch.y,this.view.z);pinch.x=x;pinch.y=y;this.zoom(pinch.z*far/pinch.far,{clientX:x,clientY:y})
  })
  for(const n of ['pointerup','pointercancel'])top.addEventListener(n,e=>{fingers.delete(e.pointerId);if(fingers.size<2)pinch=null})
  top.addEventListener('wheel',e=>{
   if(e.target.closest('textarea')&&!e.ctrlKey)return
   e.preventDefault();const k=e.deltaMode?20:1
   if(e.ctrlKey||e.metaKey)this.zoom(this.view.z*Math.exp(-e.deltaY*k*(Math.abs(e.deltaY)<30?.01:.002)),e)
   else this.look(this.view.x-(e.shiftKey&&!e.deltaX?e.deltaY:e.deltaX)*k,this.view.y-(e.shiftKey&&!e.deltaX?0:e.deltaY)*k,this.view.z)
  },{passive:false})
  top.addEventListener('dblclick',e=>{
   if(!this.data.may||this.fixed||e.target.closest('textarea'))return
   const key=this.at(e),x=this.data.get(key)
   if(x?.kind==='record')return one('a',this.els.get(key))?.click()
   if(key&&!(x.kind==='frame'&&!e.target.closest('.bk-words')))return this.edit(key)
   const at=this.point(e);this.start('text',{x:at.x+100,y:at.y})
  })
  top.addEventListener('keydown',e=>this.key(e))
  top.addEventListener('keyup',e=>{if(e.key===' '){this.space=false;delete top.dataset.space}})
  top.addEventListener('copy',e=>this.copy(e));top.addEventListener('cut',e=>{if(this.copy(e)&&this.data.may&&!this.fixed)this.erase()});top.addEventListener('paste',e=>this.paste(e))
  top.addEventListener('dragover',e=>{if(this.data.may&&e.dataTransfer?.types.includes('Files'))e.preventDefault()})
  top.addEventListener('drop',e=>{if(!this.data.may||this.fixed||!e.dataTransfer?.files.length)return;e.preventDefault();this.addFiles([...e.dataTransfer.files],this.point(e))})
  top.addEventListener('focusin',e=>{const key=this.at(e);if(key&&!this.chosen.has(key)&&!this.pressing)this.choose([key])})
  // A drag ends with a click on what is under it. That is not meant.
  top.addEventListener('click',e=>{if(this.dragged){this.dragged=false;e.preventDefault();e.stopPropagation()}},true)
 }
 down(e){
  const top=this.top,may=this.data.may&&!this.fixed,start=this.point(e),key=this.at(e),x=this.data.get(key),from={x:e.clientX,y:e.clientY},view={...this.view},before=new Map(this.data.now)
  const pan=e.button===1||this.space||this.tool==='hand'||!may&&!key||e.pointerType==='touch'&&!key&&this.tool==='choose'
  const side=may&&(e.target.closest('[data-pull]')||this.tool==='line'&&key&&x.kind!=='line'),size=may&&e.target.closest('[data-size]')
  if(e.button===1)e.preventDefault()
  let far=false,run=()=>{},end=()=>{},box
  this.dragged=false
  if(pan)run=m=>this.look(view.x+m.clientX-from.x,view.y+m.clientY-from.y,view.z)
  else if(size){
   run=m=>{const p=this.point(m);this.data.set(key,{w:Math.max(48,canvasRound(x.w+p.x-start.x)),h:Math.max(32,canvasRound(x.h+p.y-start.y))});this.draw()};end=()=>this.act(null,before)
  }else if(side){
   const line=document.createElementNS('http://www.w3.org/2000/svg','path');line.setAttribute('class','bk-line');line.setAttribute('marker-end','url(#'+this.arrow+')')
   run=m=>{const p=this.point(m),q=canvasEdge(x,{x:p.x,y:p.y,w:0,h:0});if(!line.isConnected)this.svg.append(line);line.setAttribute('d','M'+q+'L'+p.x+' '+p.y);const over=this.under(m,key);for(const [k,el] of this.els)el.toggleAttribute('data-over',k===over)}
   end=(m,off)=>{
    line.remove();for(const el of this.els.values())el.removeAttribute('data-over')
    if(off)return
    const over=this.under(m,key),p=this.point(m)
    if(over)this.join(key,over)
    else if(far){const [w,h]=canvasSizes[x.kind==='record'||x.kind==='file'||x.kind==='frame'?'note':x.kind],kind=canvasWords.includes(x.kind)?x.kind:'note';const made=this.act(()=>{const k=this.data.add({kind,color:canvasWords.includes(x.kind)?x.color:this.data.colors[0],x:canvasRound(p.x-w/2),y:canvasRound(p.y-h/2),w,h});this.data.add({kind:'line',from:key,to:k,w:16,h:16,color:this.data.colors.at(-1)});return k});this.choose([made]);this.edit(made)}
    this.use('choose')
   }
  }else if(may&&canvasSizes[this.tool]&&this.tool!=='choose'){
   const kind=this.tool;box=make('div','bk-choosing');const area=m=>{const p=this.point(m);return {x:Math.min(p.x,start.x),y:Math.min(p.y,start.y),w:Math.abs(p.x-start.x),h:Math.abs(p.y-start.y)}}
   run=m=>{if(!box.isConnected)this.layer.append(box);const a=area(m);Object.assign(box.style,{left:a.x+'px',top:a.y+'px',width:a.w+'px',height:a.h+'px'})}
   end=(m,off)=>{
    box.remove();if(off)return
    const a=area(m)
    if(!far||a.w<32||a.h<24)return this.start(kind,start)
    const made=this.act(()=>this.data.add({kind,color:kind==='note'?this.color||this.data.colors[0]:kind==='text'?this.data.colors[0]:this.color||this.data.colors.at(-1),x:canvasRound(a.x),y:canvasRound(a.y),w:Math.max(48,canvasRound(a.w)),h:Math.max(32,canvasRound(a.h))}));this.choose([made]);this.use('choose');this.edit(made)
   }
  }else if(key){
   this.pressing=true
   if(e.shiftKey)this.choose([key],true);else if(!this.chosen.has(key))this.choose([key])
   if(may&&x.kind!=='line'){
    const keys=[...this.withInside(this.chosen)].filter(k=>this.data.get(k)&&this.data.get(k).kind!=='line'),own=new Set(keys),box=canvasAround(keys.map(k=>before.get(k)).filter(Boolean)),others=this.data.list().filter(y=>y.kind!=='line'&&!own.has(y.key))
    run=m=>{
     this.held=own;const p=this.point(m);let dx=p.x-start.x,dy=p.y-start.y
     if(!m.altKey){const s=this.snap(box,dx,dy,others);dx=s.dx;dy=s.dy}
     for(const k of keys){const y=before.get(k);if(y&&this.data.get(k))this.data.set(k,{x:Math.round(y.x+dx),y:Math.round(y.y+dy)})}
     this.draw()
    }
    end=(m,off)=>{this.held=null;this.guides();if(off){this.data.now=before;this.draw()}else if(far)this.act(null,before);else if(!e.shiftKey&&this.chosen.size>1)this.choose([key])}
   }
  }else if(may){
   if(!e.shiftKey)this.choose([])
   const had=new Set(this.chosen);box=make('div','bk-choosing')
   run=m=>{if(!box.isConnected)this.layer.append(box);const p=this.point(m),a={x:Math.min(p.x,start.x),y:Math.min(p.y,start.y),w:Math.abs(p.x-start.x),h:Math.abs(p.y-start.y)};Object.assign(box.style,{left:a.x+'px',top:a.y+'px',width:a.w+'px',height:a.h+'px'})
    this.chosen=new Set([...had,...this.data.list().filter(y=>y.kind!=='line'&&(y.kind==='frame'?canvasInside(y,a):y.x<a.x+a.w&&y.x+y.w>a.x&&y.y<a.y+a.h&&y.y+y.h>a.y)).map(y=>y.key)]);this.draw()}
   end=()=>box.remove()
  }
  const move=m=>{
   if(m.pointerId!==e.pointerId)return
   if(!far&&Math.hypot(m.clientX-from.x,m.clientY-from.y)<(e.pointerType==='touch'?8:4))return
   if(!far){far=true;this.dragging=true;this.showBar();top.dataset.dragging='';getSelection()?.removeAllRanges()}
   run(m)
  }
  const stop=(m,off)=>{
   if(m&&m.pointerId!==e.pointerId)return
   for(const [n,f] of [['pointermove',move],['pointerup',up],['pointercancel',cancel]])window.removeEventListener(n,f)
   this.drop=null;this.dragging=false;this.pressing=false;delete top.dataset.dragging;this.dragged=far
   if(far)setTimeout(()=>{this.dragged=false},50)
   end(m||e,off||m?.type==='pointercancel')
   if(this.wants){this.wants=false;this.sync(true)}
   if(!this.editing&&!this.asks){this.showBar();if(!key||!this.els.get(key)?.contains(document.activeElement))this.focus(this.chosen.has(key)?key:'')}
  }
  const up=m=>stop(m),cancel=m=>stop(m,true)
  this.drop=off=>stop(null,off)
  for(const [n,f] of [['pointermove',move],['pointerup',up],['pointercancel',cancel]])window.addEventListener(n,f)
  if(!e.target.closest('a'))e.preventDefault()
 }
 under(e,not){for(const el of document.elementsFromPoint(e.clientX,e.clientY)){const p=el.closest?.('.bk-piece');if(p&&this.layer.contains(p)&&p.dataset.key!==not)return p.dataset.key}return ''}
 // snap brings an edge or the middle in line with other pieces, or on the grid.
 snap(box,dx,dy,others){
  const near=6/this.view.z,lines=[],best=(at,size,d,side,len)=>{
   let out=null
   for(const o of others)for(const to of [o[side],o[side]+o[len]/2,o[side]+o[len]])for(const mine of [at,at+size/2,at+size]){const gap=to-(mine+d);if(Math.abs(gap)<near&&(!out||Math.abs(gap)<Math.abs(out.gap)))out={gap,to}}
   return out
  }
  const x=best(box.x,box.w,dx,'x','w'),y=best(box.y,box.h,dy,'y','h')
  if(x){dx+=x.gap;lines.push(['x',x.to])}else dx=canvasRound(box.x+dx)-box.x
  if(y){dy+=y.gap;lines.push(['y',y.to])}else dy=canvasRound(box.y+dy)-box.y
  this.guides(lines);return {dx,dy}
 }
 guides(lines=[]){for(const x of this.lines||[])x.remove();this.lines=lines.map(([way,at])=>{const el=make('div','bk-guide');el.dataset.way=way;el.style[way==='x'?'left':'top']=at+'px';this.layer.append(el);return el})}
 // next is the piece after this one, in the order somebody reads.
 next(key,back){
  const list=this.data.list().filter(x=>x.kind!=='line').sort((a,b)=>Math.round(a.y/80)-Math.round(b.y/80)||a.x-b.x||a.y-b.y),lines=this.data.list().filter(x=>x.kind==='line'),keys=[...list,...lines].map(x=>x.key)
  return keys[key?keys.indexOf(key)+(back?-1:1):back?-1:0]
 }
 key(e){
  if(e.target.closest('textarea')||e.isComposing)return
  const mod=e.metaKey||e.ctrlKey,may=this.data.may&&!this.fixed,k=e.key.length===1?e.key.toLowerCase():e.key,far=e.shiftKey?canvasGrid*8:canvasGrid,one=this.picked().length===1&&this.picked()[0]
  const done=()=>{e.preventDefault();e.stopPropagation()}
  const way={ArrowLeft:[-1,0],ArrowRight:[1,0],ArrowUp:[0,-1],ArrowDown:[0,1]}[k]
  if(k==='Tab'){
   const next=this.next([...this.chosen].at(-1),e.shiftKey);if(!next)return
   done();this.choose([next]);this.focus(next);const x=this.data.get(next),r=this.top.getBoundingClientRect(),v=this.view
   if(x.kind!=='line'&&(v.x+x.x*v.z<0||v.y+x.y*v.z<0||v.x+(x.x+x.w)*v.z>r.width||v.y+(x.y+x.h)*v.z>r.height))this.show(next);return
  }
  if(way){done();if(may&&this.chosen.size)this.move(way[0]*far,way[1]*far);else this.look(this.view.x-way[0]*60,this.view.y-way[1]*60,this.view.z);return}
  if(k==='Escape'){if(this.tool!=='choose'){done();return this.use('choose')}if(this.drop){done();return this.drop(true)}if(this.chosen.size){done();this.choose([]);this.top.focus({preventScroll:true})}return}
  if(k===' '){done();if(!this.space){this.space=true;this.top.dataset.space=''}return}
  if(k==='Enter'&&one){done();if(one.kind==='record'){const a=this.els.get(one.key).querySelector('a');return a?.click()}if(one.kind==='file')return this.els.get(one.key).querySelector('a')?.click();return this.edit(one.key)}
  if(mod){
   if(k==='a'){done();this.choose(this.data.list().map(x=>x.key))}
   else if(may&&k==='z'){done();this.undo(e.shiftKey)}
   else if(may&&k==='y'){done();this.undo(true)}
   else if(may&&k==='d'&&this.chosen.size){done();this.double()}
   return
  }
  if(e.altKey)return
  if(k==='+'||k==='='){done();return this.zoom(this.view.z*1.25)}
  if(k==='-'){done();return this.zoom(this.view.z/1.25)}
  if(k==='0'){done();return this.zoom(1)}
  if(k==='1'){done();return this.fit()}
  if(!may)return
  if((k==='Delete'||k==='Backspace')&&this.chosen.size){done();return this.erase()}
  if(k===']'||k==='['){done();if(this.chosen.size)this.layerTo(k===']'?'front':'back');return}
  if(canvasKeys[k]&&(canvasKeys[k]==='choose'||canvasKeys[k]==='hand'||this.data.kinds.includes(canvasKeys[k]))){done();const t=canvasKeys[k];if(t==='record')return this.find(this.free('record'));this.use(t)}
 }
 copy(e){
  if(e.target.closest?.('textarea')||!this.chosen.size)return false
  const list=this.carry();if(!list.length)return false
  e.preventDefault();e.clipboardData.setData('text/plain',list.map(x=>this.data.cards[x.key]?.number||(x.kind==='file'?'':x.text)).filter(Boolean).join('\n\n'))
  e.clipboardData.setData('text/x-bk-canvas',JSON.stringify(list.map(x=>({...x,about:this.about}))));this.tell(say('{1} copied',list.length));return true
 }
 paste(e){
  if(e.target.closest?.('textarea')||!this.data.may||this.fixed)return
  const files=[...e.clipboardData.files],held=e.clipboardData.getData('text/x-bk-canvas'),text=e.clipboardData.getData('text/plain').trim(),m=this.middle();e.preventDefault()
  if(held){try{const list=JSON.parse(held),box=canvasAround(list.filter(x=>x.kind!=='line')),same=this.data.list().some(x=>x.x===box.x&&x.y===box.y);const [dx,dy]=same?[24,24]:[canvasRound(m.x-box.x-box.w/2),canvasRound(m.y-box.y-box.h/2)];return void this.lay(list,dx,dy)}catch{return}}
  if(files.length)return void this.addFiles(files,m)
  if(!text)return
  const at=this.free('note'),link=/^(?:https?:\/\/[^\s/]+)?(?:\/[a-z][\w-]*)?\/([a-z_]+)\/(\d+)(?:[?#]\S*)?$/.exec(text)
  if(link&&(!/^https?:/.test(text)||text.startsWith(location.origin)))return void this.place('record',at.x,at.y,{record:link[1]+'/'+link[2]})
  const key=this.place('note',at.x,at.y,{text:text.slice(0,this.data.limit||4000)}),el=this.els.get(key),need=Math.ceil((one('.bk-words',el).scrollHeight+8)/canvasGrid)*canvasGrid;if(need>120)this.act(()=>this.data.set(key,{h:Math.min(need,1200)}))
 }
 // ---- The server
 later(ms=300){this.tells('Saving');this.first??=Date.now();clearTimeout(this.timer);this.timer=setTimeout(()=>this.sync(),Math.max(0,Math.min(ms,this.first+1500-Date.now())))}
 async sync(look){
  if(this.running){this.more_=this.more_||look||1;return}
  if(look&&this.dragging){this.wants=true;return}
  const steps=this.data.may&&!this.fixed?this.data.steps():[]
  if(!steps.length&&!look){this.first=undefined;this.tells('');return}
  this.running=true;clearTimeout(this.timer);this.first=undefined
  const gone=new Map([...this.data.removed]),sent=this.data.sent(steps),since=this.data.at
  try{
   const url=service('/api/canvas'),r=steps.length?await fetch(url,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({about:this.about,since,steps})}):await fetch(url+'?about='+encodeURIComponent(this.about)+(since?'&since='+encodeURIComponent(since):''))
   if(!r.ok){const error=Error((await r.text()).trim());error.final=[401,403,404,422].includes(r.status);throw error}
   const news=await r.json(),first=!this.ready
   if(this.editing){const e=this.editing,was=e.field.value,pos=e.field.selectionStart;this.data.take(news,sent,this.held||undefined);const now=this.data.get(e.key)?.text;if(now!==undefined&&now!==was){e.field.value=now;const p=carry(was,now,pos);e.field.setSelectionRange(p,p)}}
   else this.data.take(news,sent,this.held||undefined)
   this.fixed=this.root.dataset.fixed!==undefined;this.retry=0;this.ready=true
   if(first)this.tools()
   this.draw()
   if(first)this.open()
   const left=this.data.steps().length;this.tells(left?'Saving':steps.length?'Saved':'');if(left&&!this.dragging)this.later()
  }catch(e){
   for(const s of steps)if(s.do&&!this.data.now.has(s.key))this.data.removed.set(s.key,gone.get(s.key)??s.was)
   else if(s.layer&&this.data.get(s.key))this.data.set(s.key,{layer:s.layer})
   if(e.final){this.tells('Not saved');if(!this.ready)this.root.append(make('p','bk-canvas-blank',e.message));else notice(e.message)}
   else{this.tells(steps.length?'Not saved yet. Trying again.':'');this.retry=Math.min(this.retry+1,6);clearTimeout(this.timer);this.timer=setTimeout(()=>this.sync(look),1000*2**(this.retry-1))}
  }finally{this.running=false}
  if(this.more_){const again=this.more_;this.more_=0;this.sync(again===true)}
 }
 open(){
  const key=/^#k-([a-z0-9]+)$/.exec(location.hash)?.[1];let kept
  try{kept=JSON.parse(sessionStorage.getItem('bk-canvas-'+this.about))}catch{}
  if(kept?.z)this.look(kept.x,kept.y,kept.z);else this.begin()
  if(key&&this.data.get(key)){this.zoom(Math.max(this.view.z,.8));this.show(key);this.choose([key])}
  this.root.dataset.ready=''
 }
 writer(news){
  for(const [k,x] of this.who)if(x.name===news.name){clearTimeout(x.timer);this.who.delete(k)}
  if(!news.done&&news.at)this.who.set(news.at,{name:news.name,timer:setTimeout(()=>{this.who.delete(news.at);this.draw()},30000)})
  this.draw()
 }
}
const canvases=new Map()
function openCanvases(){
 for(const [root,c] of canvases)if(!root.isConnected){clearTimeout(c.timer);canvases.delete(root)}
 for(const root of all('[data-canvas]'))if(!canvases.has(root))canvases.set(root,new CanvasView(root))
}
document.addEventListener('DOMContentLoaded',openCanvases);document.addEventListener('bk-refresh',openCanvases)
document.addEventListener('bk-writer',e=>{for(const c of canvases.values())if(c.about===e.detail.about)c.writer(e.detail)})
document.addEventListener('bk-news',e=>{
 const x=e.detail,lists=x.lists?.split(',')||[]
 for(const c of canvases.values()){
  if(x.start?x.rev<=c.data.rev:x.rev<=c.data.rev)continue
  if(x.start||x.more||lists.includes(c.root.dataset.list))c.sync(true)
  // The state on a card changes with its record.
  else if(Object.values(c.data.cards).some(y=>lists.includes(y?.record?.split('/')[0]))){clearTimeout(c.look_);c.look_=setTimeout(()=>c.sync(true),400)}
 }
})
setInterval(()=>{if(!document.hidden&&!streaming)for(const c of canvases.values())if(c.ready&&!c.retry)c.sync(true)},4000)
document.addEventListener('visibilitychange',()=>{for(const c of canvases.values())if(c.ready)c.sync(!document.hidden)})
window.addEventListener('beforeunload',e=>{
 for(const c of canvases.values()){
  const steps=c.ready&&c.data.may&&!c.fixed?c.data.steps():[];if(!steps.length)continue
  const body=JSON.stringify({about:c.about,steps})
  if(c.retry||body.length>60000)e.preventDefault()
  else fetch(service('/api/canvas'),{method:'POST',keepalive:true,headers:{'Content-Type':'application/json'},body}).catch(()=>{})
 }
})
window.addEventListener('resize',()=>{for(const c of canvases.values())if(c.ready)c.placeBar()})

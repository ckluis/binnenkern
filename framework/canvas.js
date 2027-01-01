// A canvas that several people draw on at once. As with a text, the page holds
// the pieces as the server last had them and as they stand here. What differs
// goes to the server a moment later, and what others did comes back.
const canvasWords=['note','text','box','oval','diamond'],canvasGrid=8
const canvasSizes={note:[200,120],text:[240,48],box:[200,96],oval:[180,112],diamond:[200,136],frame:[640,420],record:[280,120],file:[320,240]}
const canvasNames={note:say('Note'),text:say('Text'),box:say('Box'),oval:say('Oval'),diamond:say('Diamond'),pen:say('Drawing by hand'),frame:say('Frame'),line:say('Line'),record:say('Card'),file:say('Picture or file')}
const canvasKeys={v:'choose',h:'hand',n:'note',t:'text',r:'box',o:'oval',d:'diamond',p:'pen',f:'frame',l:'line',c:'record'}
const canvasColors={yellow:say('Yellow'),orange:say('Orange'),pink:say('Pink'),violet:say('Violet'),blue:say('Blue'),green:say('Green'),white:say('White')}
// The looks a piece can have, in the order in which the server keeps them.
const canvasLooks=['bent','curved','dashed','plain','both','small','large','huge','locked']
const canvasHas=(x,look)=>!!x?.look&&x.look.split(' ').includes(look)
const canvasLook=(look,group,want)=>canvasLooks.filter(w=>w===want||!group.includes(w)&&(look||'').split(' ').includes(w)).join(' ')
// Two people who change different things about how one piece looks keep both.
// pick chooses, for one thing, between what each of the three looks says.
const canvasGroups=[['bent','curved'],['dashed'],['plain','both'],['small','large','huge'],['locked']]
const canvasMix=(a,b,c,pick)=>{const out=canvasGroups.map(g=>{const has=look=>g.find(w=>(look||'').split(' ').includes(w))||'';return pick(has(a),has(b),has(c))});return canvasLooks.filter(w=>out.includes(w)).join(' ')}
const canvasInk={small:2,large:8,huge:16}
const canvasIcons={choose:'M5 3l13 8-6 1.5L9 19z',hand:'M12 3v18M3 12h18M12 3l-3 3m3-3l3 3M12 21l-3-3m3 3l3-3M3 12l3-3m-3 3l3 3M21 12l-3-3m3 3l-3 3',note:'M4 4h16v11l-5 5H4zM15 20v-5h5',text:'M5 6V4h14v2M12 4v16M9 20h6',box:'M4 6h16v12H4z',oval:'M12 5c5 0 9 3 9 7s-4 7-9 7-9-3-9-7 4-7 9-7z',diamond:'M12 4l9 8-9 8-9-8z',pen:'M3 17c3-9 6-11 7-8s-3 9 0 9 4-8 7-8 1 5 4 5',lock:'M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 017 0v3',unlock:'M6 11h12v9H6zM8.5 11V8a3.5 3.5 0 016.8-1.2',dash:'M3 12h4M10 12h4M17 12h4',remark:'M4 5h16v11H11l-4 4v-4H4z',play:'M4 5h16v11H4zM10 8l5 2.5-5 2.5zM8 20h8',before:'M15 5l-7 7 7 7',after:'M9 5l7 7-7 7',stop:'M6 6l12 12M18 6L6 18',frame:'M7 3v18M17 3v18M3 7h18M3 17h18',line:'M5 19L19 5M19 5h-7M19 5v7',record:'M3 6h18v12H3zM7 10h6M7 14h10',file:'M4 5h16v14H4zM4 16l5-5 4 4 3-3 4 4M15.5 9.5h.01',
 out:'M5 12h14',in:'M5 12h14M12 5v14',fit:'M4 9V4h5M15 4h5v5M20 15v5h-5M9 20H4v-5',undo:'M9 7L4 12l5 5M4 12h10a5 5 0 010 10h-2',redo:'M15 7l5 5-5 5M20 12H10a5 5 0 000 10h2',copy:'M9 9h11v11H9zM5 15H4V4h11v1',front:'M5 4h14M12 20V9m-5 5l5-5 5 5',back:'M5 20h14M12 4v11m-5-5l5 5 5-5',turn:'M4 12a8 8 0 0114-5l2 2M20 4v5h-5M20 12a8 8 0 01-14 5l-2-2M4 20v-5h5',remove:'M5 7h14M10 7V4h4v3M7 7l1 13h8l1-13',edit:'M4 20l4-1L19 8l-3-3L5 16z'}
const canvasIcon=name=>{const s=document.createElementNS('http://www.w3.org/2000/svg','svg'),p=document.createElementNS('http://www.w3.org/2000/svg','path');s.setAttribute('viewBox','0 0 24 24');s.setAttribute('aria-hidden','true');p.setAttribute('d',canvasIcons[name]);s.append(p);return s}
const canvasRound=n=>Math.round(n/canvasGrid)*canvasGrid
const canvasMod=/Mac|iP/.test(globalThis.navigator?.platform||'')?'⌘':'Ctrl '
// canvasEdge is where a line from the middle of a piece leaves it.
function canvasEdge(x,to){
 const cx=x.x+x.w/2,cy=x.y+x.h/2,dx=to.x+to.w/2-cx,dy=to.y+to.h/2-cy
 if(!dx&&!dy)return [cx,cy]
 const a=x.w/2+4,b=x.h/2+4,k=x.kind==='oval'?1/Math.hypot(dx/a,dy/b):x.kind==='diamond'?1/(Math.abs(dx)/a+Math.abs(dy)/b):Math.min(dx?a/Math.abs(dx):Infinity,dy?b/Math.abs(dy):Infinity)
 return [cx+dx*k,cy+dy*k]
}
// canvasRoute is the way of a line: straight, with corners or bent. Its heads are
// shapes of their own, because not every browser gives a marker the color of
// its line.
function canvasRoute(a,b,look=''){
 const x={look},n=Math.round,heads=[],at=([px,py])=>n(px)+' '+n(py)
 let p,q,u,v
 const straight=!canvasHas(x,'bent')&&!canvasHas(x,'curved')
 if(straight){p=canvasEdge(a,b);q=canvasEdge(b,a);const far=Math.hypot(q[0]-p[0],q[1]-p[1])||1;v=[(q[0]-p[0])/far,(q[1]-p[1])/far];u=[-v[0],-v[1]]}
 else{
  const cx=y=>y.x+y.w/2,cy=y=>y.y+y.h/2,right=cx(b)>=cx(a)?1:-1,down=cy(b)>=cy(a)?1:-1
  const across=Math.max(b.x-a.x-a.w,a.x-b.x-b.w)>Math.max(b.y-a.y-a.h,a.y-b.y-b.h)
  if(across){p=[cx(a)+right*(a.w/2+4),cy(a)];q=[cx(b)-right*(b.w/2+4),cy(b)];v=[right,0]}
  else{p=[cx(a),cy(a)+down*(a.h/2+4)];q=[cx(b),cy(b)-down*(b.h/2+4)];v=[0,down]}
  u=[-v[0],-v[1]]
 }
 const mid=[(p[0]+q[0])/2,(p[1]+q[1])/2]
 // The line stops inside its head, so that the tip stays sharp.
 const head=(tip,way)=>{const back=[tip[0]-way[0]*11,tip[1]-way[1]*11],side=[-way[1]*5.5,way[0]*5.5];heads.push('M'+at(tip)+'L'+at([back[0]+side[0],back[1]+side[1]])+'L'+at([back[0]-side[0],back[1]-side[1]])+'Z');return [tip[0]-way[0]*7,tip[1]-way[1]*7]}
 if(!canvasHas(x,'plain'))q=head(q,v)
 if(canvasHas(x,'both'))p=head(p,u)
 let d='M'+at(p)
 if(straight)d+='L'+at(q)
 else if(canvasHas(x,'bent'))d+=v[0]?'H'+n(mid[0])+'V'+n(q[1])+'H'+n(q[0]):'V'+n(mid[1])+'H'+n(q[0])+'V'+n(q[1])
 else d+=v[0]?'C'+at([mid[0],p[1]])+' '+at([mid[0],q[1]])+' '+at(q):'C'+at([p[0],mid[1]])+' '+at([q[0],mid[1]])+' '+at(q)
 return {d,heads:heads.join(''),mid}
}
// canvasStroke makes a piece of the points somebody drew. It leaves out points
// that change nothing one can see.
function canvasStroke(points,near=.7){
 if(points.length<2)points=[...points,[points[0][0]+1,points[0][1]+1]]
 const thin=(list,far)=>{
  const keep=new Set([0,list.length-1]),todo=[[0,list.length-1]]
  while(todo.length){
   const [i,j]=todo.pop(),[ax,ay]=list[i],dx=list[j][0]-ax,dy=list[j][1]-ay,len=Math.hypot(dx,dy);let most=far,at=0
   for(let k=i+1;k<j;k++){const px=list[k][0]-ax,py=list[k][1]-ay,gap=len?Math.abs(px*dy-py*dx)/len:Math.hypot(px,py);if(gap>most){most=gap;at=k}}
   if(at){keep.add(at);todo.push([i,at],[at,j])}
  }
  return list.filter((_,i)=>keep.has(i))
 }
 let list=thin(points,near);while(list.length>780)list=thin(points,near*=2)
 const xs=list.map(p=>p[0]),ys=list.map(p=>p[1]),x=Math.floor(Math.min(...xs)),y=Math.floor(Math.min(...ys)),w=Math.max(16,Math.ceil(Math.max(...xs)-x)),h=Math.max(16,Math.ceil(Math.max(...ys)-y))
 // A piece has a largest size, and a stroke keeps its form in it.
 const k=Math.min(1,10000/Math.max(w,h))
 return {kind:'pen',x,y,w:Math.max(16,Math.round(w*k)),h:Math.max(16,Math.round(h*k)),path:list.map(p=>Math.round((p[0]-x)/w*1000)+','+Math.round((p[1]-y)/h*1000)).join(' ')}
}
// canvasShape is the outline of a piece that no box can draw.
function canvasShape(x){
 if(x.kind==='diamond')return 'M'+x.w/2+' 1L'+(x.w-1)+' '+x.h/2+'L'+x.w/2+' '+(x.h-1)+'L1 '+x.h/2+'Z'
 const p=(x.path||'').split(' ').filter(Boolean).map(t=>t.split(',').map(Number)).map(([a,b])=>[a*x.w/1000,b*x.h/1000]),n=v=>Math.round(v*10)/10
 if(p.length<2)return ''
 let d='M'+n(p[0][0])+' '+n(p[0][1])
 // Through the middle of each two points, so that corners become round.
 for(let i=1;i<p.length-1;i++)d+='Q'+n(p[i][0])+' '+n(p[i][1])+' '+n((p[i][0]+p[i+1][0])/2)+' '+n((p[i][1]+p[i+1][1])/2)
 return d+'L'+n(p.at(-1)[0])+' '+n(p.at(-1)[1])
}
const svgPart=(name,className)=>{const el=document.createElementNS('http://www.w3.org/2000/svg',name);if(className)el.setAttribute('class',className);return el}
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
 add(x){const key=x.key||textKey();this.now.set(key,{text:'',color:this.colors?.[0]||'yellow',x:0,y:0,w:200,h:120,from:'',to:'',look:'',...x,key});this.order.push(key);this.removed.delete(key);return key}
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
    if(y.now)next.look=canvasMix(y.now.look,cur.look,y.was.look,(did,is,was)=>is===did?was:is)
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
    if(x.look!==b.look){y.look=x.look;y.saw=b.look}
    if(x.text!==b.text){y.text=x.text;y.was=b.text}
   }else{
    Object.assign(y,{kind:x.kind,text:x.text,color:x.color,x:x.x,y:x.y,w:x.w,h:x.h})
    if(x.kind==='line')Object.assign(y,{from:x.from,to:x.to})
    if(x.kind==='record')y.record=x.record
    if(x.kind==='pen')y.path=x.path
    if(x.look)y.look=x.look
   }
   if(x.layer)y.layer=x.layer
   if(Object.keys(y).length)(x.kind==='line'?lines:out).push({key:x.key,...y})
  }
  // The pieces that a line joins come before it.
  // A stroke takes room, so many of them go in parts.
  let room=400000
  const all=[...out,...lines].slice(0,900),end=all.findIndex((y,i)=>(room-=y.path?.length||0)<0&&i>0)
  return end<0?all:all.slice(0,end)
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
   const {html,by,place,...z}=y,x={...z,look:z.look||''},ref=sent.get(x.key)||this.base.get(x.key),mine=this.now.get(x.key)
   if(this.removed.has(x.key))this.removed.set(x.key,x.text)
   // Removed here while it was on its way to the server.
   else if(!mine&&sent.has(x.key))this.removed.set(x.key,x.text)
   else if(!mine)this.now.set(x.key,{...x,html,by})
   else{
    const next={...mine,html,by}
    for(const f of canvasFields)if((!ref||mine[f]===ref[f])&&!held.has(x.key))next[f]=x[f]
    next.look=ref?canvasMix(ref.look,x.look,mine.look,(was,theirs,own)=>own===was?theirs:own):x.look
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
  this.cards=news.cards;this.at=news.at||this.at;this.rev=news.rev;this.may=news.may;this.kinds=news.kinds;this.colors=news.colors;this.limit=news.limit;this.looks=!!news.looks;this.most=news.most
 }
}

class CanvasView{
 constructor(root){
  Object.assign(this,{root,about:root.dataset.canvas,data:new CanvasPieces(root.dataset.canvas),view:{x:0,y:0,z:1},chosen:new Set(),tool:'choose',els:new Map(),paths:new Map(),who:new Map(),others:new Map(),retry:0})
  root.classList.add('bk-canvas');root.replaceChildren()
  this.top=make('div','bk-surface');this.top.tabIndex=0;this.top.setAttribute('role','group');this.top.setAttribute('aria-roledescription','canvas');this.top.setAttribute('aria-description',say('Tab goes from piece to piece. X keeps one while you choose more. M goes to the buttons for what is chosen.'));this.top.setAttribute('aria-label',root.getAttribute('aria-label')||say('Canvas'))
  this.layer=make('div','bk-layer');this.svg=document.createElementNS('http://www.w3.org/2000/svg','svg');this.svg.setAttribute('class','bk-lines')
  this.layer.append(this.svg);this.top.append(this.layer)
  this.said=make('p','bk-sr');this.said.setAttribute('role','status')
  root.append(this.top,this.said)
  this.listen();this.sync(true)
 }
 tells(text){for(const x of all('[data-canvas-state="'+this.about+'"]'))x.textContent=stateWords[text]??text}
 tell(text){this.said.textContent=text}
 // Whoever shows the canvas to others does not change it meanwhile.
 get draws(){return !!this.data.may&&!this.fixed&&!this.stage}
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
  return canvasNames[x.kind]+(card?': '+(card.title||card.number):x.text&&x.kind!=='file'?': '+x.text.slice(0,120):'')+(canvasHas(x,'locked')?', '+say('locked'):'')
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
   el.dataset.kind=x.kind;el.dataset.color=x.color;el.dataset.look=x.look
   this.shape(el,x)
   el.style.left=x.x+'px';el.style.top=x.y+'px';el.style.width=x.w+'px';el.style.height=x.h+'px';el.style.zIndex=x.kind==='frame'?0:i+2
   el.setAttribute('aria-label',this.name(x)+(this.chosen.has(x.key)?', '+say('chosen'):''))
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
  this.root.toggleAttribute('data-blank',!list.length);this.root.toggleAttribute('data-may',!!this.data.may&&!this.fixed);if(this.shows)this.shows.hidden=!list.some(x=>x.kind==='frame')
  if(this.back){this.back.disabled=!this.data.past.length;this.again.disabled=!this.data.future.length}
  this.showBar();this.remarks()
 }
 // shape draws a diamond and what somebody drew by hand.
 shape(el,x){
  const has=one('.bk-shape',el);if(x.kind!=='diamond'&&x.kind!=='pen')return has?.remove()
  const svg=has||svgPart('svg','bk-shape');if(!has){svg.append(svgPart('path','bk-hit'),svgPart('path','bk-line'));svg.setAttribute('aria-hidden','true');el.prepend(svg)}
  const d=canvasShape(x);if(svg.dataset.d!==d){svg.dataset.d=d;for(const p of svg.children)p.setAttribute('d',d)}
 }
 // grips are the corner that changes the size and the points that start a line.
 grips(el,x){
  const want=this.chosen.size===1&&this.chosen.has(x.key)&&this.draws&&!canvasHas(x,'locked'),has=one('.bk-size',el)
  if(!want){if(has)for(const y of all('.bk-size,.bk-pull',el))y.remove();return}
  if(has)return
  const size=make('span','bk-size');size.dataset.size='';el.append(size)
  if(x.kind!=='frame'&&x.kind!=='pen'&&this.data.kinds.includes('line'))for(const side of 'nesw'){const p=make('span','bk-pull');p.dataset.pull=side;el.append(p)}
 }
 fill(el,x){
  const box=one('.bk-words',el);box.replaceChildren()
  if(x.kind==='frame'&&!x.text)box.dataset.name=canvasNames.frame;else delete box.dataset.name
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
   g=svgPart('g');g.dataset.key=x.key;g.tabIndex=-1;g.setAttribute('role','group')
   const words=svgPart('text');words.setAttribute('text-anchor','middle');g.append(svgPart('path','bk-hit'),svgPart('path','bk-line'),svgPart('path','bk-head'),words)
   this.paths.set(x.key,g);this.svg.append(g)
  }
  const way=canvasRoute(a,b,x.look),[hit,line,head]=g.querySelectorAll('path')
  hit.setAttribute('d',way.d);line.setAttribute('d',way.d);head.setAttribute('d',way.heads)
  const t=g.querySelector('text');t.textContent=x.text;t.setAttribute('x',way.mid[0]);t.setAttribute('y',way.mid[1]-6);g.dataset.look=x.look
  g.dataset.color=x.color;g.toggleAttribute('data-chosen',this.chosen.has(x.key));g.setAttribute('aria-label',this.name(x)+(this.chosen.has(x.key)?', '+say('chosen'):''))
 }
 // ---- Choosing
 choose(keys,more,keep){
  if(!keep)this.along=new Set()
  if(!more)this.chosen.clear()
  for(const k of keys)if(more&&this.chosen.has(k))this.chosen.delete(k);else this.chosen.add(k)
  this.draw()
  const one=[...this.chosen].at(-1)
  if(streaming&&this.data.may&&one!==this.toldKey){this.toldKey=one;sayWriting(one?{about:this.about,at:one}:{about:this.about,done:1})}
 }
 focus(key){(this.els.get(key)||this.paths.get(key)||this.top)?.focus({preventScroll:true})}
 picked(){return [...this.chosen].map(k=>this.data.get(k)).filter(Boolean)}
 use(tool){
  if(tool==='pen'&&this.chosen.size)this.choose([])
  this.tool=tool;this.top.dataset.tool=tool
  for(const b of all('[data-tool]',this.root))if(b!==this.top)b.setAttribute('aria-pressed',b.dataset.tool===tool)
  if(tool==='line')this.tell(say('Drag from one piece to another'))
  this.showInk()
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
  if(this.full())return this.use('choose')
  at||=this.free(kind)
  const key=this.place(kind,at.x,at.y)
  this.use('choose');this.edit(key)
 }
 join(from,to){
  if(this.full()||from===to||this.data.list().some(x=>x.kind==='line'&&(x.from===from&&x.to===to)))return
  const key=this.act(()=>this.data.add({kind:'line',from,to,w:16,h:16,color:this.data.colors.at(-1)}));this.choose([key])
 }
 // find looks for a record to put on the canvas.
 find(at){
  this.asks?.remove()
  const form=this.asks=make('form','bk-canvas-find bk-float'),field=make('input'),list=make('div','bk-found');field.type='search';field.placeholder=say('Name or number');field.autocomplete='off';field.setAttribute('aria-label',say('Record for the card'))
  form.append(make('strong','',say('Put a record on the canvas')),field,list);this.root.append(form)
  let turn=0,first
  const close=()=>{form.remove();this.asks=null;this.use('choose');this.top.focus()}
  const pick=x=>{form.remove();this.asks=null;this.use('choose');if(this.full())return;const key=this.place('record',at.x,at.y,{record:x.resource+'/'+x.id});this.data.cards[key]={open:true,number:x.number,noun:x.noun,title:x.title,facts:[]};this.draw()}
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
  if(this.full(files.length))return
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
  const x=this.data.get(key);if(!x||!this.data.may||this.fixed||x.kind==='record'||x.kind==='file'||x.kind==='pen'||this.stage)return
  if(canvasHas(x,'locked'))return this.tell(say('This is locked. Unlock it first.'))
  this.finish()
  const field=make('textarea','bk-edit');field.value=x.text;field.maxLength=this.data.limit||4000;field.setAttribute('aria-label',say('Words'))
  this.editing={key,field,was:x}
  if(x.kind==='line'){
   const g=this.paths.get(key)?.querySelector('text');if(!g){this.editing=null;return}field.rows=1;field.classList.add('bk-online');field.style.left=g.getAttribute('x')+'px';field.style.top=g.getAttribute('y')+'px';this.layer.append(field)
  }else{const el=this.els.get(key);el.dataset.editing='';one('.bk-words',el).replaceChildren(field);el.face=''}
  const grow=()=>{
   if(x.kind==='line'||x.kind==='frame')return
   const el=this.els.get(key),now=this.data.get(key);if(!el||!now)return
   field.style.height='0';const need=Math.ceil((field.scrollHeight+(x.kind==='oval'?48:x.kind==='diamond'?72:24))/canvasGrid)*canvasGrid;field.style.height=''
   if(need>now.h){if(this.editing)this.editing.high=need;this.data.set(key,{h:need});el.style.height=need+'px'}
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
  const x=this.data.get(e.key),was=e.was
  if(!x||!was)return this.draw()
  // Only the writing is taken back with undo, and not what others did meanwhile.
  const before=new Map(this.data.now),h=x.h===e.high?was.h:x.h
  if(x.text!==was.text||x.h!==h)before.set(e.key,{...x,text:was.text,h})
  // An empty text can not be found again, so it goes.
  if(x.kind==='text'&&!x.text.trim())this.act(()=>this.data.remove(e.key),before)
  else if(before.get(e.key)!==x)this.act(null,before)
  else this.draw()
 }
 // beside starts the next note, joined to nothing, where there is room.
 beside(key){
  const x=this.data.get(key);if(!x||!canvasWords.includes(x.kind)||this.full())return
  const next=this.act(()=>this.data.add({kind:x.kind,color:x.color,look:canvasLook(x.look,['locked']),x:x.x+x.w+24,y:x.y,w:x.w,h:canvasSizes[x.kind][1]}));this.choose([next]);this.edit(next)
 }
 // ---- Changing what is chosen
 paint(color){if(this.loose().some(x=>x.kind!=='pen'))this.color=color;this.act(()=>{for(const x of this.loose())this.data.set(x.key,{color})})}
 erase(){const free=this.loose(),n=free.length;if(!n)return this.chosen.size&&this.tell(say('This is locked. Unlock it first.'));this.act(()=>{for(const x of free)this.data.remove(x.key)});this.top.focus({preventScroll:true});this.tell(n>1?say('{1} pieces removed',n):say('1 piece removed'))}
 layerTo(layer){const free=new Set(this.loose().map(x=>x.key));if(!free.size)return this.tell(say('This is locked. Unlock it first.'));this.act(()=>{const keys=this.data.order.filter(k=>free.has(k)),rest=this.data.order.filter(k=>!free.has(k));this.data.order=layer==='front'?[...rest,...keys]:[...keys,...rest];for(const k of layer==='front'?keys:keys.reverse())this.data.set(k,{layer})})}
 // loose are the chosen pieces that are not locked.
 loose(){return this.picked().filter(x=>!canvasHas(x,'locked'))}
 styled(group,want,list=this.picked()){this.act(()=>{for(const x of list)this.data.set(x.key,{look:canvasLook(x.look,group,want)})})}
 // withInside adds what stands in the chosen frames, which moves along.
 withInside(keys){
  const out=new Set(keys)
  for(const k of keys){const f=this.data.get(k);if(f?.kind==='frame')for(const x of this.data.list())if(x.kind!=='line'&&x.key!==k&&!canvasHas(x,'locked')&&canvasInside(x,f))out.add(x.key)}
  return out
 }
 move(dx,dy){const keys=this.withInside(this.loose().map(x=>x.key));if(!keys.size)return this.chosen.size&&this.tell(say('This is locked. Unlock it first.'));this.act(()=>{for(const k of keys){const x=this.data.get(k);if(x.kind!=='line')this.data.set(k,{x:x.x+dx,y:x.y+dy})}});const x=this.picked()[0];if(x)this.tell(say('Moved to {1}, {2}',x.x,x.y))}
 // arrange brings the chosen pieces in line, or spreads them evenly. What stands
 // in a frame moves along with it.
 arrange(how){
  const list=this.loose().filter(x=>x.kind!=='line'),box=canvasAround(list),to=new Map();if(list.length<2)return
  if(how==='across'||how==='down'){
   const [at,len]=how==='across'?['x','w']:['y','h'],row=[...list].sort((a,b)=>a[at]-b[at]);let gap=(box[len]-row.reduce((n,x)=>n+x[len],0))/(row.length-1),next=box[at]
   // Pieces that lie on each other come apart.
   if(gap<0)gap=canvasGrid*3
   for(const x of row){to.set(x.key,{x:x.x,y:x.y,[at]:Math.round(next)});next+=x[len]+gap}
  }else if(how==='tidy'){
   const row=this.reading(list),n=Math.ceil(Math.sqrt(row.length)),w=Math.max(...row.map(x=>x.w))+canvasGrid*3,h=Math.max(...row.map(x=>x.h))+canvasGrid*3
   row.forEach((x,i)=>to.set(x.key,{x:box.x+i%n*w,y:box.y+Math.floor(i/n)*h}))
  }else for(const x of list)to.set(x.key,{x:how==='left'?box.x:how==='center'?Math.round(box.x+(box.w-x.w)/2):how==='right'?box.x+box.w-x.w:x.x,y:how==='top'?box.y:how==='middle'?Math.round(box.y+(box.h-x.h)/2):how==='bottom'?box.y+box.h-x.h:x.y})
  this.act(()=>{
   const moved=new Map()
   for(const x of list){const p=to.get(x.key);for(const k of this.withInside([x.key]))if(k===x.key||!to.has(k)&&!moved.has(k))moved.set(k,[p.x-x.x,p.y-x.y])}
   for(const [k,[dx,dy]] of moved){const x=this.data.get(k);if(dx||dy)this.data.set(k,{x:x.x+dx,y:x.y+dy})}
  })
 }
 // full tells that there is no room for more. Otherwise the server refuses what
 // came with it too.
 full(n=1){const most=this.data.most;if(!most||this.data.now.size+n<=most)return false;notice(say('A canvas has room for {1} pieces',most));return true}
 carry(keys=this.withInside(this.chosen)){const list=[...keys].map(k=>this.data.get(k)).filter(Boolean),has=new Set(list.map(x=>x.key));return [...list.filter(x=>x.kind!=='line'),...this.data.list().filter(x=>x.kind==='line'&&has.has(x.from)&&has.has(x.to))].map(({key,kind,text,x,y,w,h,color,record,from,to,look,path})=>({key,kind,text,x,y,w,h,color,look:canvasLook(look,['locked']),...kind==='pen'?{path}:{},record:record||this.data.cards[key]?.record,from,to}))}
 lay(list,dx,dy){
  if(this.full(list.length))return []
  const keys=new Map(list.map(x=>[x.key,textKey()]))
  const made=this.act(()=>{const out=[];for(const x of list){if(!this.data.kinds.includes(x.kind)||x.kind==='record'&&!x.record||x.kind==='pen'&&!x.path||x.kind==='file'&&x.about!==this.about&&x.about)continue;if(x.kind==='line'&&!(keys.has(x.from)&&keys.has(x.to)))continue;const {about,...y}=x;out.push(this.data.add({...y,key:keys.get(x.key),x:x.x+dx,y:x.y+dy,from:keys.get(x.from)||'',to:keys.get(x.to)||''}));if(x.kind==='record')this.data.cards[keys.get(x.key)]=this.data.cards[x.key]}return out})
  this.choose(made.filter(k=>this.data.get(k).kind!=='line'));return made
 }
 double(){const list=this.carry();if(list.length)this.lay(list,24,24)}
 // ---- The buttons
 button(name,label,run,keys){const b=make('button');b.type='button';b.title=label+(keys?' ('+keys+')':'');b.setAttribute('aria-label',label);b.append(canvasIcon(name));b.onclick=run;return b}
 tools(){
  if(this.bar)return
  const may=this.draws,box=this.bar=make('div','bk-canvas-tools');box.setAttribute('role','toolbar');box.setAttribute('aria-label',say('Drawing'))
  if(may){
   const letter=t=>Object.keys(canvasKeys).find(k=>canvasKeys[k]===t)?.toUpperCase()
   const add=(tool,label)=>{const b=this.button(tool,label,()=>{if(tool==='file')return this.askFile(this.free('file'));if(tool==='record')return this.find(this.free('record'));this.use(this.tool===tool?'choose':tool)},letter(tool));b.dataset.tool=tool;if(tool!=='file'&&tool!=='record')b.setAttribute('aria-pressed',tool===this.tool)
    // From the keyboard there is no place to point at, so it comes in the middle.
    b.onkeydown=e=>{if((e.key==='Enter'||e.key===' ')&&canvasSizes[tool]){e.preventDefault();this.start(tool)}};box.append(b)}
   add('choose',say('Choose'));add('hand',say('Move the view'))
   for(const k of ['note','text','box','oval','diamond','frame','line','pen','record'])if(this.data.kinds.includes(k))add(k,k==='pen'?say('Pen'):canvasNames[k])
   if(this.data.kinds.includes('file')&&this.root.dataset.files)add('file',say('Picture or file'))
   const back=this.back=this.button('undo',say('Undo'),()=>this.undo(),canvasMod+'Z'),again=this.again=this.button('redo',say('Redo'),()=>this.undo(true),canvasMod+'Shift Z');back.dataset.first='';box.append(back,again)
   this.root.append(box)
  }
  const zoom=make('div','bk-canvas-zoom');zoom.setAttribute('role','toolbar');zoom.setAttribute('aria-label',say('View'))
  this.percent=make('button','','100%');this.percent.type='button';this.percent.title=say('Actual size');this.percent.onclick=()=>this.zoom(1)
  zoom.append(this.button('out',say('Smaller'),()=>this.zoom(this.view.z/1.25),'-'),this.percent,this.button('in',say('Larger'),()=>this.zoom(this.view.z*1.25),'+'),this.button('fit',say('Show everything'),()=>this.fit(),'1'),this.shows=this.button('play',say('Show the frames one by one'),()=>this.show_()));this.shows.hidden=!this.data.list().some(x=>x.kind==='frame');this.root.append(zoom)
  if(may){const p=make('p','bk-canvas-blank',say('Press N for a note, or choose something below. Double-click writes anywhere.'));this.root.append(p)}
 }
 select(label,options,run,now){
  const pick=make('select');pick.setAttribute('aria-label',label);pick.title=label
  if(now===undefined)pick.append(new Option(label,''))
  for(const [value,text] of options)pick.append(new Option(text,value))
  if(now!==undefined)pick.value=now
  pick.onchange=()=>{const v=pick.value;if(now===undefined)pick.value='';if(v||now!==undefined)run(v)};return pick
 }
 colors(now,run){return this.data.colors.map(c=>{const b=make('button','bk-color');b.type='button';b.dataset.color=c;b.title=canvasColors[c]||c;b.setAttribute('aria-label',b.title);b.setAttribute('aria-pressed',now(c));b.onmousedown=e=>e.preventDefault();b.onclick=()=>run(c);return b})}
 // showInk gives the colors and widths for the pen, which stays in the hand.
 showInk(){
  this.ink?.remove();this.ink=null;if(this.tool!=='pen')return
  const box=this.ink=make('div','bk-canvas-more bk-canvas-ink'),color=this.inkColor||this.data.colors.at(-1);box.setAttribute('role','toolbar');box.setAttribute('aria-label',say('Pen'))
  box.append(...this.colors(c=>c===color,c=>{this.inkColor=c;this.showInk()}))
  if(this.data.looks)box.append(this.select(say('Width of the pen'),[['small',say('Thin')],['',say('Normal')],['large',say('Thick')],['huge',say('Very thick')]],v=>{this.nib=v},this.nib||''))
  this.root.append(box)
 }
 // showBar gives the buttons for what is chosen.
 showBar(){
  const list=this.picked(),key=JSON.stringify([list.map(x=>[x.key,x.kind,x.color,x.look]),!!this.editing]),talk=this.root.dataset.comments&&!this.fixed&&!this.stage&&list.length===1&&list[0].kind!=='line'
  if(!list.length||!this.draws&&!talk||this.dragging){this.more?.remove();this.more=null;this.moreOf='';return}
  if(key!==this.moreOf||!this.more){
   const had=this.more?.contains(document.activeElement)&&this.sameAs(document.activeElement);this.more?.remove();this.moreOf=key
   const box=this.more=make('div','bk-canvas-more');box.setAttribute('role','toolbar');box.setAttribute('aria-label',say('What is chosen'));box.onkeydown=e=>{if(e.key==='Escape'){e.preventDefault();e.stopPropagation();this.top.focus({preventScroll:true});this.focus([...this.chosen].at(-1))}}
   box.onpointerdown=e=>e.stopPropagation()
   const free=this.loose(),x=list.length===1&&list[0],lines=free.filter(x=>x.kind==='line'),worded=free.filter(x=>canvasWords.includes(x.kind)),ink=free.filter(x=>x.kind==='pen'),whole=list.filter(x=>x.kind!=='line'),same=(list,group)=>{const has=x=>group.find(l=>canvasHas(x,l))||'',first=has(list[0]);return list.every(x=>has(x)===first)?first:''}
   if(this.draws&&free.length){
    if(free.some(x=>x.kind!=='record'&&x.kind!=='file'))box.append(...this.colors(c=>free.every(x=>x.color===c),c=>this.paint(c)))
    if(lines.length&&this.data.looks&&!this.editing){
     box.append(this.select(say('Shape of the line'),[['',say('Straight')],['bent',say('Corners')],['curved',say('Curved')]],v=>this.styled(['bent','curved'],v,lines),same(lines,['bent','curved'])),this.select(say('Arrows'),[['',say('One arrow')],['both',say('Two arrows')],['plain',say('No arrow')]],v=>this.styled(['plain','both'],v,lines),same(lines,['plain','both'])))
     const dash=lines.every(x=>canvasHas(x,'dashed')),b=this.button('dash',say('Dashed'),()=>this.styled(['dashed'],dash?'':'dashed',lines));b.setAttribute('aria-pressed',dash);box.append(b)
    }
    if(x&&x.kind==='line')box.append(this.button('turn',say('Turn around'),()=>this.act(()=>this.data.set(x.key,{from:x.to,to:x.from}))))
    if((worded.length||ink.length)&&this.data.looks&&!this.editing){const which=[...worded,...ink],sizes=['small','large','huge'];box.append(this.select(worded.length?say('Size of the words'):say('Width of the pen'),worded.length?[['small',say('Small')],['',say('Normal')],['large',say('Large')],['huge',say('Very large')]]:[['small',say('Thin')],['',say('Normal')],['large',say('Thick')],['huge',say('Very thick')]],v=>this.styled(sizes,v,which),same(which,sizes)))}
    if(x&&x.kind!=='record'&&x.kind!=='file'&&x.kind!=='pen')box.append(this.button('edit',say('Write'),()=>this.edit(x.key),'Enter'))
    if(x&&canvasWords.includes(x.kind)&&!this.editing){
     let makes=[];try{makes=JSON.parse(this.root.dataset.make||'[]')}catch{}
     box.append(this.select(say('Turn into'),[...canvasWords.filter(k=>k!==x.kind&&this.data.kinds.includes(k)).map(k=>[k,canvasNames[k]]),...makes.map((m,i)=>['make'+i,m.label])],v=>{if(v.startsWith('make'))this.become(this.data.get(x.key),makes[v.slice(4)]);else this.act(()=>this.data.set(x.key,{kind:v}))}))
    }
    const inline=free.filter(x=>x.kind!=='line')
    if(inline.length>1)box.append(this.select(say('Arrange'),[['left',say('Left sides in line')],['center',say('Middles below each other')],['right',say('Right sides in line')],['top',say('Tops in line')],['middle',say('Middles beside each other')],['bottom',say('Bottoms in line')],...inline.length>2?[['across',say('Spread evenly across')],['down',say('Spread evenly down')]]:[],['tidy',say('Tidy up in rows')]],v=>this.arrange(v)))
   }
   if(talk)box.append(this.button('remark',say('Comment'),()=>this.remark(x.key)))
   if(this.draws){
    if(whole.length)box.append(this.button('copy',say('Make a copy'),()=>this.double(),canvasMod+'D'))
    if(whole.length&&free.length)box.append(this.button('front',say('To the front'),()=>this.layerTo('front'),']'),this.button('back',say('To the back'),()=>this.layerTo('back'),'['))
    if(whole.length&&this.data.looks){const shut=whole.every(x=>canvasHas(x,'locked'));const b=this.button(shut?'unlock':'lock',shut?say('Unlock'):say('Lock in its place'),()=>{this.styled(['locked'],shut?'':'locked',whole);this.sync()});b.dataset.same='lock';box.append(b)}
    if(free.length)box.append(this.button('remove',say('Remove'),()=>this.erase(),'Delete'))
   }
   this.root.append(box)
   if(had){const every=[...all('button,select',box)];(every.find(b=>this.sameAs(b)===had)||this.top).focus({preventScroll:true})}
  }
  this.placeBar()
 }
 // sameAs finds a button again in a new bar, also when it says the opposite now.
 sameAs(b){return b.dataset.same||b.getAttribute('aria-label')}
 placeBar(){
  if(!this.more)return
  const list=this.picked().map(x=>{if(x.kind!=='line')return x;const a=this.data.get(x.from),b=this.data.get(x.to);if(!a||!b)return x;const [mx,my]=canvasRoute(a,b,x.look).mid;return {x:mx,y:my-12,w:0,h:24}}),box=canvasAround(list),r=this.top.getBoundingClientRect(),w=this.more.offsetWidth,h=this.more.offsetHeight;if(!box)return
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
   if(!this.draws||this.tool!=='choose'||e.target.closest('textarea'))return
   const key=this.at(e),x=this.data.get(key)
   if(x?.kind==='record')return one('a',this.els.get(key))?.click()
   if(key&&!(x.kind==='frame'&&!e.target.closest('.bk-words')))return this.edit(key)
   const at=this.point(e);this.start('text',{x:at.x+100,y:at.y})
  })
  top.addEventListener('keydown',e=>this.key(e))
  top.addEventListener('keyup',e=>{if(e.key===' '){this.space=false;delete top.dataset.space}})
  top.addEventListener('copy',e=>this.copy(e));top.addEventListener('cut',e=>{if(this.copy(e)&&this.draws)this.erase()});top.addEventListener('paste',e=>this.paste(e))
  top.addEventListener('dragover',e=>{if(this.draws&&e.dataTransfer?.types.includes('Files'))e.preventDefault()})
  top.addEventListener('drop',e=>{if(!this.draws||!e.dataTransfer?.files.length)return;e.preventDefault();this.addFiles([...e.dataTransfer.files],this.point(e))})
  top.addEventListener('focusin',e=>{const key=this.at(e);if(key&&!this.chosen.has(key)&&!this.pressing)this.choose([key])})
  top.addEventListener('pointermove',e=>{if(!this.stage)this.point_(this.point(e))})
  // A drag ends with a click on what is under it. That is not meant.
  top.addEventListener('click',e=>{if(this.dragged){this.dragged=false;e.preventDefault();e.stopPropagation()}},true)
 }
 down(e){
  const top=this.top,may=this.draws,start=this.point(e),key=this.at(e),x=this.data.get(key),from={x:e.clientX,y:e.clientY},view={...this.view},before=new Map(this.data.now),shut=canvasHas(x,'locked')
  const pan=e.button===1||this.space||this.tool==='hand'||!may&&!key||e.pointerType==='touch'&&(!key||shut)&&this.tool==='choose'
  const side=may&&(e.target.closest('[data-pull]')||this.tool==='line'&&key&&x.kind!=='line'),size=may&&e.target.closest('[data-size]')
  if(e.button===1)e.preventDefault()
  let far=false,run=()=>{},end=()=>{},box
  this.dragged=false
  if(pan){run=m=>this.look(view.x+m.clientX-from.x,view.y+m.clientY-from.y,view.z);end=(m,off)=>{if(shut&&!far&&!off&&this.tool==='choose'&&!this.space)this.choose([key])}}
  else if(may&&this.tool==='pen'){
   const line=svgPart('path','bk-line'),points=[[start.x,start.y]],color=this.inkColor||this.data.colors.at(-1),live=svgPart('g');live.dataset.color=color;live.append(line);line.style.strokeWidth=canvasInk[this.nib]||4;line.style.strokeLinecap='round';this.svg.append(live)
   run=m=>{for(const y of m.getCoalescedEvents?.().length?m.getCoalescedEvents():[m]){const p=this.point(y);points.push([p.x,p.y])}line.setAttribute('d','M'+points.map(p=>p.map(n=>Math.round(n*10)/10).join(' ')).join('L'))}
   end=(m,off)=>{live.remove();if(!off&&!this.full())this.act(()=>this.data.add({...canvasStroke(points,.7/this.view.z),color,look:this.data.looks?this.nib||'':''}))}
  }
  else if(size){
   run=m=>{const p=this.point(m);const ink=x.kind==='pen';this.data.set(key,{w:Math.max(ink?16:48,canvasRound(x.w+p.x-start.x)),h:Math.max(ink?16:32,canvasRound(x.h+p.y-start.y))});this.draw()};end=()=>this.act(null,before)
  }else if(side){
   const live=svgPart('g'),line=svgPart('path','bk-line'),head=svgPart('path','bk-head');live.append(line,head)
   run=m=>{const p=this.point(m),way=canvasRoute(x,{x:p.x-4,y:p.y-4,w:0,h:0});if(!live.isConnected)this.svg.append(live);line.setAttribute('d',way.d);head.setAttribute('d',way.heads);const over=this.under(m,key);for(const [k,el] of this.els)el.toggleAttribute('data-over',k===over)}
   end=(m,off)=>{
    live.remove();for(const el of this.els.values())el.removeAttribute('data-over')
    if(off)return
    const over=this.under(m,key),p=this.point(m)
    if(over)this.join(key,over)
    else if(far&&!this.full(2)){const [w,h]=canvasSizes[x.kind==='record'||x.kind==='file'||x.kind==='frame'?'note':x.kind],kind=canvasWords.includes(x.kind)?x.kind:'note';const made=this.act(()=>{const k=this.data.add({kind,color:canvasWords.includes(x.kind)?x.color:this.data.colors[0],x:canvasRound(p.x-w/2),y:canvasRound(p.y-h/2),w,h});this.data.add({kind:'line',from:key,to:k,w:16,h:16,color:this.data.colors.at(-1)});return k});this.choose([made]);this.edit(made)}
    this.use('choose')
   }
  }else if(may&&canvasSizes[this.tool]&&this.tool!=='choose'){
   const kind=this.tool;box=make('div','bk-choosing');const area=m=>{const p=this.point(m);return {x:Math.min(p.x,start.x),y:Math.min(p.y,start.y),w:Math.abs(p.x-start.x),h:Math.abs(p.y-start.y)}}
   run=m=>{if(!box.isConnected)this.layer.append(box);const a=area(m);Object.assign(box.style,{left:a.x+'px',top:a.y+'px',width:a.w+'px',height:a.h+'px'})}
   end=(m,off)=>{
    box.remove();if(off||this.full())return
    const a=area(m)
    if(!far||a.w<32||a.h<24)return this.start(kind,start)
    const made=this.act(()=>this.data.add({kind,color:kind==='note'?this.color||this.data.colors[0]:kind==='text'?this.data.colors[0]:this.color||this.data.colors.at(-1),x:canvasRound(a.x),y:canvasRound(a.y),w:Math.max(48,canvasRound(a.w)),h:Math.max(32,canvasRound(a.h))}));this.choose([made]);this.use('choose');this.edit(made)
   }
  }else if(key&&!shut){
   this.pressing=true
   if(e.shiftKey)this.choose([key],true);else if(!this.chosen.has(key))this.choose([key])
   if(may&&x.kind!=='line'){
    const keys=[...this.withInside(this.chosen)].filter(k=>this.data.get(k)&&this.data.get(k).kind!=='line'&&!canvasHas(this.data.get(k),'locked')),own=new Set(keys),box=canvasAround(keys.map(k=>before.get(k)).filter(Boolean)),others=this.data.list().filter(y=>y.kind!=='line'&&!own.has(y.key))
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
    this.chosen=new Set([...had,...this.data.list().filter(y=>y.kind!=='line'&&!canvasHas(y,'locked')&&(y.kind==='frame'?canvasInside(y,a):y.x<a.x+a.w&&y.x+y.w>a.x&&y.y<a.y+a.h&&y.y+y.h>a.y)).map(y=>y.key)]);this.draw()}
   end=(m,off)=>{box.remove();if(shut&&!far&&!off)this.choose([key],e.shiftKey)}
  }else if(shut)end=(m,off)=>{if(!far&&!off)this.choose([key])}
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
 reading(list){return [...list].sort((a,b)=>Math.round(a.y/80)-Math.round(b.y/80)||a.x-b.x||a.y-b.y)}
 next(key,back){
  const list=this.reading(this.data.list().filter(x=>x.kind!=='line')),lines=this.data.list().filter(x=>x.kind==='line'),keys=[...list,...lines].map(x=>x.key)
  return keys[key?keys.indexOf(key)+(back?-1:1):back?-1:0]
 }
 key(e){
  if(e.target.closest('textarea')||e.isComposing)return
  const mod=e.metaKey||e.ctrlKey,may=this.draws,k=e.key.length===1?e.key.toLowerCase():e.key,far=e.shiftKey?canvasGrid*8:canvasGrid,single=this.picked().length===1&&this.picked()[0]
  const done=()=>{e.preventDefault();e.stopPropagation()}
  if(this.stage){
   if(e.target.closest('button')&&(k==='Enter'||k===' ')||k==='Tab')return
   if(['ArrowRight','ArrowDown','PageDown',' ','Enter'].includes(k)){done();return this.step(1)}
   if(['ArrowLeft','ArrowUp','PageUp','Backspace'].includes(k)){done();return this.step(-1)}
   if(k==='Escape'){done();this.unshow()}
   return
  }
  const way={ArrowLeft:[-1,0],ArrowRight:[1,0],ArrowUp:[0,-1],ArrowDown:[0,1]}[k]
  if(k==='Tab'){
   const next=this.next([...this.chosen].at(-1),e.shiftKey);if(!next)return
   done();const kept=[...this.along||[]].filter(k=>k!==next&&this.data.get(k));this.choose([...kept,next],false,true);this.focus(next);const x=this.data.get(next),r=this.top.getBoundingClientRect(),v=this.view
   if(x.kind!=='line'&&(v.x+x.x*v.z<0||v.y+x.y*v.z<0||v.x+(x.x+x.w)*v.z>r.width||v.y+(x.y+x.h)*v.z>r.height))this.show(next);return
  }
  if(way){done();if(may&&this.chosen.size)this.move(way[0]*far,way[1]*far);else this.look(this.view.x-way[0]*60,this.view.y-way[1]*60,this.view.z);return}
  if(k==='Escape'){if(one(':popover-open'))return;if(this.drop){done();return this.drop(true)}if(this.tool!=='choose'){done();return this.use('choose')}if(this.chosen.size){done();this.choose([]);this.top.focus({preventScroll:true})}return}
  if(k===' '){done();if(!this.space){this.space=true;this.top.dataset.space=''}return}
  if(k==='Enter'&&single){done();if(single.kind==='record'){const a=this.els.get(single.key).querySelector('a');return a?.click()}if(single.kind==='file')return this.els.get(single.key).querySelector('a')?.click();return this.edit(single.key)}
  if(mod){
   if(k==='a'){done();this.choose(this.data.list().filter(x=>!canvasHas(x,'locked')).map(x=>x.key))}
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
  if(k==='x'&&this.chosen.size){
   // What is kept stays chosen when Tab goes on.
   done();const last=[...this.chosen].at(-1),kept=this.along=new Set([...this.chosen].filter(k=>k!==last||!this.along?.has(k)))
   return this.tell(say('{1} kept',kept.size))
  }
  if(k==='m'&&this.more){done();return void one('button:not(:disabled),select',this.more)?.focus()}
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
  if(e.target.closest?.('textarea')||!this.draws)return
  const files=[...e.clipboardData.files],held=e.clipboardData.getData('text/x-bk-canvas'),text=e.clipboardData.getData('text/plain').trim(),m=this.middle();e.preventDefault()
  if(held){try{const list=JSON.parse(held),box=canvasAround(list.filter(x=>x.kind!=='line')),same=this.data.list().some(x=>x.x===box.x&&x.y===box.y);const [dx,dy]=same?[24,24]:[canvasRound(m.x-box.x-box.w/2),canvasRound(m.y-box.y-box.h/2)];return void this.lay(list,dx,dy)}catch{return}}
  if(files.length)return void this.addFiles(files,m)
  if(!text)return
  if(this.full())return
  const at=this.free('note'),link=/^(?:https?:\/\/[^\s/]+)?(?:\/[a-z][\w-]*)?\/([a-z_]+)\/(\d+)(?:[?#]\S*)?$/.exec(text)
  if(link&&(!/^https?:/.test(text)||text.startsWith(location.origin)))return void this.place('record',at.x,at.y,{record:link[1]+'/'+link[2]})
  const key=this.place('note',at.x,at.y,{text:text.slice(0,this.data.limit||4000)}),el=this.els.get(key),need=Math.ceil((one('.bk-words',el).scrollHeight+8)/canvasGrid)*canvasGrid;if(need>120)this.act(()=>this.data.set(key,{h:Math.min(need,1200)}))
 }
 // ---- Showing it to others
 // show_ goes through the frames one by one, in the order somebody reads them.
 show_(){
  const frames=()=>this.reading(this.data.list().filter(x=>x.kind==='frame'));if(!frames().length)return
  this.finish();this.asks?.remove();this.asks=null;this.use('choose')
  // Whoever chose a frame starts there.
  const from=frames().findIndex(x=>this.chosen.has(x.key)),bar=make('div','bk-canvas-stage')
  this.stage={at:Math.max(0,from),keys:e=>{if(e.target===document.body||this.root.contains(e.target))this.key(e)},frames,bar,view:{...this.view},count:make('span')};this.choose([])
  bar.setAttribute('role','toolbar');bar.setAttribute('aria-label',say('Frames'));this.stage.count.setAttribute('aria-live','polite')
  bar.append(this.button('before',say('Previous'),()=>this.step(-1),'←'),this.stage.count,this.button('after',say('Next'),()=>this.step(1),'→'),this.button('stop',say('Stop showing'),()=>this.unshow(),'Esc'))
  // The keys work wherever the focus is, also after a click on a button.
  document.addEventListener('keydown',this.stage.keys)
  this.root.append(bar);this.root.dataset.showing='';this.top.focus({preventScroll:true})
  // Without the whole screen it fills the page.
  try{this.root.requestFullscreen?.()?.catch(()=>{})}catch{}
  this.step(0)
 }
 // step also follows what others do with the frames. news tells that nothing
 // else asked for it, so the view stays where it is when the frame did.
 step(by,news){
  const s=this.stage;if(!s)return
  const list=s.frames();if(!list.length)return this.unshow()
  const now=list.findIndex(x=>x.key===s.key);s.at=Math.max(0,Math.min(list.length-1,(now<0?s.at:now)+by));const x=list[s.at],where=[x.key,x.x,x.y,x.w,x.h].join(),[back,on]=all('button',s.bar)
  s.count.textContent=say('{1} of {2}',s.at+1,list.length)+(x.text?' · '+x.text.split('\n')[0]:'')
  back.disabled=!s.at;on.disabled=s.at===list.length-1;s.key=x.key;if(!news||where!==s.where)this.fit([x],3);s.where=where
  if(document.activeElement?.disabled)this.top.focus({preventScroll:true})
 }
 unshow(){
  const s=this.stage;if(!s)return
  this.stage=null;document.removeEventListener('keydown',s.keys);s.bar.remove();delete this.root.dataset.showing
  if(document.fullscreenElement===this.root)document.exitFullscreen().catch(()=>{})
  this.look(s.view.x,s.view.y,s.view.z);this.draw();this.top.focus({preventScroll:true})
 }
 // ---- Where the others are
 // point_ tells the others where this person points, when somebody else is there.
 point_(p){
  this.spot=[Math.round(p.x),Math.round(p.y)];if(!this.others.size||!streaming)return
  if(!this.telling)this.telling=setTimeout(()=>{this.telling=0;this.hello()},Math.max(0,250-(Date.now()-(this.told||0))))
 }
 hello(gone){
  if(!streaming||!this.ready||!gone&&document.hidden)return
  const m=this.middle(),[x,y]=this.spot||[Math.round(m.x),Math.round(m.y)];this.told=Date.now()
  if(Math.abs(x)>999999||Math.abs(y)>999999)return
  fetch(service('/api/live'),{method:'POST',keepalive:true,headers:{'X-By-Itself':'1'},body:new URLSearchParams({about:this.about,spot:gone?'gone':x+','+y})}).catch(()=>{})
 }
 other(news){
  const id=String(news.person);let x=this.others.get(id)
  if(news.spot==='gone')return this.away(id)
  const [left,top]=news.spot.split(',').map(Number)
  if(!x){
   const el=make('div','bk-cursor'),face=make('button','',(news.name||'?').split(/\s+/).map(w=>[...w][0]).slice(0,2).join(''))
   el.setAttribute('aria-hidden','true');el.dataset.color=face.dataset.color=this.data.colors[(news.person*3)%Math.max(1,this.data.colors.length-1)]
   const svg=svgPart('svg'),path=svgPart('path');svg.setAttribute('viewBox','0 0 16 20');path.setAttribute('d','M1 1l13 10-6 1-3 6z');svg.append(path);el.append(svg,make('span','',news.name))
   face.type='button';face.title=say('Go to {1}',news.name);face.setAttribute('aria-label',face.title)
   face.onclick=()=>{const y=this.others.get(id),r=this.top.getBoundingClientRect();if(y)this.look(r.width/2-y.left*this.view.z,r.height/2-y.top*this.view.z,this.view.z)}
   if(!this.here){this.here=make('div','bk-canvas-here');this.here.setAttribute('role','group');this.here.setAttribute('aria-label',say('Also here'));this.root.append(this.here)}
   this.here.append(face);this.layer.append(el);x={el,face};this.others.set(id,x)
   // Whoever is new does not know about this page yet.
   this.hello()
  }
  Object.assign(x,{left,top});x.el.style.left=left+'px';x.el.style.top=top+'px'
  clearTimeout(x.timer);x.timer=setTimeout(()=>this.away(id),60000)
 }
 away(id){const x=this.others.get(id);if(!x)return;clearTimeout(x.timer);x.el.remove();x.face.remove();this.others.delete(id);if(!this.others.size){this.here?.remove();this.here=null}}
 leave(){if(this.stage)document.removeEventListener('keydown',this.stage.keys);clearTimeout(this.timer);clearTimeout(this.telling);if(this.others.size)this.hello(true);for(const id of [...this.others.keys()])this.away(id)}
 // ---- Comments
 async settled(){for(let i=0;i<50&&(this.running||this.data.steps().length);i++){if(!this.running)await this.sync();else await new Promise(done=>setTimeout(done,100));if(this.retry||this.refused)return}}
 remark(key){
  const x=this.data.get(key);if(!x)return
  this.finish();remark({about:this.about,now:this.data.now,root:this.top,block:k=>this.els.get(k)||this.top,sync:()=>this.settled()},key,(one('.bk-words',this.els.get(key))?.innerText||canvasNames[x.kind]).replace(/\s+/g,' ').trim().slice(0,190)||canvasNames[x.kind])
 }
 // remarks marks the pieces that somebody said something about.
 remarks(){
  if(!this.root.dataset.comments)return
  // A document beside the canvas has comments of its own.
  for(const b of all('[data-of="'+this.about+'"] button[data-to-passage]'))b.disabled=!this.data.get(b.dataset.toPassage)
  const by={};for(const x of all('[data-passage]:not([data-settled])'))by[x.dataset.passage]=(by[x.dataset.passage]||0)+1
  for(const [key,el] of this.els){
   const has=one('.bk-remarks',el),n=by[key];if(!n){has?.remove();continue}
   const b=has||make('button','bk-remarks');if(!has){b.type='button';b.tabIndex=-1;b.onpointerdown=e=>e.stopPropagation();b.onclick=e=>{e.stopPropagation();const x=one('[data-passage="'+key+'"]:not([data-settled])'),box=x?.closest('[popover]');if(box&&!box.matches(':popover-open'))box.showPopover();x?.scrollIntoView({block:'center'});if(x){x.dataset.lit='';setTimeout(()=>delete x.dataset.lit,1600)}};el.append(b)}
   if(b.textContent!==String(n)){b.textContent=n;b.title=n>1?say('{1} comments',n):say('1 comment');b.setAttribute('aria-label',b.title)}
  }
 }
 // ---- A picture of it
 // picture draws what stands here, or what is chosen, as somebody sees it.
 async picture(){
  this.finish()
  const had=[...this.chosen],some=this.picked().some(x=>x.kind!=='line'),only=some?this.withInside(this.chosen):null,list=this.data.list().filter(x=>x.kind!=='line'&&(!only||only.has(x.key))),box=canvasAround(list);if(!box)return notice(say('There is nothing on it yet'))
  const has=new Set(list.map(x=>x.key)),lines=this.data.list().filter(x=>x.kind==='line'&&has.has(x.from)&&has.has(x.to)),edge=48,w=box.w+edge*2,h=box.h+edge*2,k=Math.min(2,8000/w,8000/h,Math.sqrt(16e6/(w*h)))
  const paper=make('canvas');paper.width=Math.round(w*k);paper.height=Math.round(h*k);const c=paper.getContext('2d')
  c.fillStyle=getComputedStyle(this.root).backgroundColor;c.fillRect(0,0,paper.width,paper.height);c.scale(k,k);c.translate(edge-box.x,edge-box.y)
  // What is chosen looks different, and that does not belong in a picture.
  this.choose([])
  // Without zoom, each piece is where it says. Nobody sees this moment.
  const was=this.layer.style.transform;this.layer.style.transform='none'
  try{
   const zero=this.layer.getBoundingClientRect(),place=r=>({x:r.left-zero.left,y:r.top-zero.top,w:r.width,h:r.height}),clear=v=>!v||v==='transparent'||/(, |\/ )0\)$/.test(v)
   const face=el=>{
    const s=getComputedStyle(el),r=place(el.getBoundingClientRect()),wide=parseFloat(s.borderTopWidth)||0;if(clear(s.backgroundColor)&&!wide||!r.w)return
    const round=s.borderTopLeftRadius;c.beginPath();if(round.endsWith('%')&&parseFloat(round)>=50)c.ellipse(r.x+r.w/2,r.y+r.h/2,r.w/2,r.h/2,0,0,7);else c.roundRect(r.x,r.y,r.w,r.h,Math.min(parseFloat(round)||0,r.w/2,r.h/2))
    if(!clear(s.backgroundColor)){c.fillStyle=s.backgroundColor;c.fill()}if(wide){c.strokeStyle=s.borderTopColor;c.lineWidth=wide;c.stroke()}
   }
   const words=el=>{
    const walk=document.createTreeWalker(el,NodeFilter.SHOW_TEXT),range=document.createRange()
    while(walk.nextNode()){
     const node=walk.currentNode,s=getComputedStyle(node.parentElement);if(s.visibility==='hidden')continue
     c.font=s.fontStyle+' '+s.fontWeight+' '+s.fontSize+' '+s.fontFamily;c.fillStyle=s.color;c.textAlign='left';c.textBaseline='alphabetic';c.direction=s.direction
     const put=(from,to)=>{range.setStart(node,from);range.setEnd(node,to);const rects=[...range.getClientRects()].filter(r=>r.width);if(rects.length>1&&to-from>1){for(let i=from;i<to;){const n=String.fromCodePoint(node.data.codePointAt(i)).length;put(i,i+n);i+=n}return}if(!rects.length)return
      const r=place(rects[0]),m=c.measureText('x'),up=m.fontBoundingBoxAscent,down=m.fontBoundingBoxDescent;c.fillText(node.data.slice(from,to),r.x,r.y+(r.h-up-down)/2+up,r.w)
      if(s.textDecorationLine.includes('line-through'))c.fillRect(r.x,r.y+r.h/2,r.w,1)}
     for(const m of node.data.matchAll(/\S+/g))put(m.index,m.index+m[0].length)
    }
   }
   const line=(path,d)=>{const s=getComputedStyle(path);c.strokeStyle=s.stroke;c.lineWidth=parseFloat(s.strokeWidth)||2;c.lineCap=s.strokeLinecap;c.lineJoin=s.strokeLinejoin;c.setLineDash((s.strokeDasharray==='none'?'':s.strokeDasharray).split(/[ ,]+/).filter(Boolean).map(parseFloat));c.stroke(d);c.setLineDash([])}
   const piece=x=>{
    const el=this.els.get(x.key),body=one('.bk-words',el),r=place(body.getBoundingClientRect());c.save()
    if(x.kind==='frame')face(el)
    for(const p of all('.bk-shape .bk-line',el)){const d=new Path2D(p.getAttribute('d')),s=getComputedStyle(p);c.translate(x.x,x.y);if(s.fill!=='none'){c.fillStyle=s.fill;c.fill(d)}line(p,d);c.translate(-x.x,-x.y)}
    face(body);c.beginPath();c.rect(r.x,r.y,r.w,r.h);c.clip()
    for(const part of all('*',body)){
     if(part.tagName==='IMG'){if(part.complete&&part.naturalWidth){const at=place(part.getBoundingClientRect()),z=Math.min(at.w/part.naturalWidth,at.h/part.naturalHeight),pw=part.naturalWidth*z,ph=part.naturalHeight*z;c.drawImage(part,at.x+(at.w-pw)/2,at.y+(at.h-ph)/2,pw,ph)}}
     else if(part instanceof HTMLElement)face(part)
    }
    words(body);c.restore()
   }
   for(const x of list)if(x.kind==='frame')piece(x)
   for(const x of lines){
    const [,path,head]=this.paths.get(x.key).querySelectorAll('path'),t=this.paths.get(x.key).querySelector('text');line(path,new Path2D(path.getAttribute('d')));c.fillStyle=getComputedStyle(head).fill;c.fill(new Path2D(head.getAttribute('d')))
    if(x.text){const s=getComputedStyle(t);c.font=s.fontWeight+' '+s.fontSize+' '+s.fontFamily;c.textAlign='center';c.textBaseline='alphabetic';c.direction=s.direction;c.lineJoin='round';c.lineWidth=5;c.strokeStyle=s.stroke;c.fillStyle=s.fill;const at=[Number(t.getAttribute('x')),Number(t.getAttribute('y'))];c.strokeText(x.text,...at);c.fillText(x.text,...at)}
   }
   for(const x of list)if(x.kind!=='frame')piece(x)
  }finally{this.layer.style.transform=was;this.choose(had)}
  const file=await new Promise(done=>paper.toBlob(done,'image/png'));if(!file)return notice(say('The picture could not be made'))
  const a=make('a');a.href=URL.createObjectURL(file);a.download=(this.root.getAttribute('aria-label')||say('Canvas')).replace(/[\\/:*?"<>|\n]+/g,' ').trim().slice(0,80)+'.png';a.click();setTimeout(()=>URL.revokeObjectURL(a.href),10000)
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
   if(this.editing){const e=this.editing,was=e.field.value,pos=e.field.selectionStart;this.data.take(news,sent,this.held||undefined);const now=this.data.get(e.key)?.text;if(now!==undefined&&now!==was){e.was={...e.was,text:merged(was,now,e.was.text)};e.field.value=now;const p=carry(was,now,pos);e.field.setSelectionRange(p,p)}}
   else this.data.take(news,sent,this.held||undefined)
   // Nobody goes on writing in a piece that somebody locked.
   if(this.editing&&canvasHas(this.data.get(this.editing.key),'locked'))this.finish()
   this.fixed=this.root.dataset.fixed!==undefined;this.retry=0;this.refused=false;this.ready=true
   if(first)this.tools()
   if(news.locked?.length)notice(say('Somebody locked this piece, so it stays as it was'))
   this.draw();this.step(0,true)
   if(first)this.open()
   const left=this.data.steps().length;this.tells(left?'Saving':steps.length?'Saved':'');if(left&&!this.dragging)this.later()
  }catch(e){
   for(const s of steps)if(s.do&&!this.data.now.has(s.key))this.data.removed.set(s.key,gone.get(s.key)??s.was)
   else if(s.layer&&this.data.get(s.key))this.data.set(s.key,{layer:s.layer})
   if(e.final){this.refused=true;this.tells('Not saved');if(!this.ready)this.root.append(make('p','bk-canvas-blank',e.message));else notice(e.message)}
   else{this.tells(steps.length?'Not saved yet. Trying again.':'');this.retry=Math.min(this.retry+1,6);clearTimeout(this.timer);this.timer=setTimeout(()=>this.sync(look),1000*2**(this.retry-1))}
  }finally{this.running=false}
  if(this.more_){const again=this.more_;this.more_=0;this.sync(again===true)}
 }
 open(){
  const key=/^#k-([a-z0-9]+)$/.exec(location.hash)?.[1];let kept
  try{kept=JSON.parse(sessionStorage.getItem('bk-canvas-'+this.about))}catch{}
  if(kept?.z)this.look(kept.x,kept.y,kept.z);else this.begin()
  if(key&&this.data.get(key)){this.zoom(Math.max(this.view.z,.8));this.show(key);this.choose([key])}
  this.root.dataset.ready='';this.hello()
 }
 writer(news){
  for(const [k,x] of this.who)if(x.name===news.name){clearTimeout(x.timer);this.who.delete(k)}
  if(!news.done&&news.at)this.who.set(news.at,{name:news.name,timer:setTimeout(()=>{this.who.delete(news.at);this.draw()},30000)})
  this.draw()
 }
}
const canvases=new Map()
function openCanvases(){
 for(const [root,c] of canvases)if(!root.isConnected){c.leave();canvases.delete(root)}
 for(const root of all('[data-canvas]'))if(!canvases.has(root))canvases.set(root,new CanvasView(root))
}
document.addEventListener('DOMContentLoaded',openCanvases);document.addEventListener('bk-refresh',openCanvases)
document.addEventListener('bk-writer',e=>{for(const c of canvases.values())if(c.about===e.detail.about)c.writer(e.detail)})
document.addEventListener('bk-refresh',()=>{for(const c of canvases.values())if(c.ready)c.remarks()})
document.addEventListener('bk-spot',e=>{for(const c of canvases.values())if(c.about===e.detail.about&&c.ready)c.other(e.detail)})
// Whoever only looks stays there for the others.
setInterval(()=>{for(const c of canvases.values())if(c.others.size)c.hello()},25000)
window.addEventListener('pagehide',()=>{for(const c of canvases.values())c.leave()})
document.addEventListener('fullscreenchange',()=>{for(const c of canvases.values())if(c.stage){if(document.fullscreenElement!==c.root&&c.stage.whole)c.unshow();else{c.stage.whole=document.fullscreenElement===c.root;c.step(0)}}})
document.addEventListener('click',e=>{
 const make=e.target.closest('[data-canvas-picture]'),go=e.target.closest('[data-to-passage]')
 for(const c of canvases.values()){
  if(make?.dataset.canvasPicture===c.about){make.closest('[popover]')?.hidePopover();c.picture()}
  if(go&&c.data.get(go.dataset.toPassage)){e.preventDefault();go.closest('[popover]')?.hidePopover();c.zoom(Math.max(c.view.z,.8));c.show(go.dataset.toPassage);c.choose([go.dataset.toPassage]);c.focus(go.dataset.toPassage)}
 }
})
document.addEventListener('bk-news',e=>{
 const x=e.detail,lists=x.lists?.split(',')||[]
 for(const c of canvases.values()){
  // The stream is there now, so the others can hear of this page.
  if(x.start)setTimeout(()=>c.hello(),0)
  if(x.start?x.rev<=c.data.rev:x.rev<=c.data.rev)continue
  if(x.start||x.more||lists.includes(c.root.dataset.list))c.sync(true)
  // The state on a card changes with its record.
  else if(Object.values(c.data.cards).some(y=>lists.includes(y?.record?.split('/')[0]))){clearTimeout(c.look_);c.look_=setTimeout(()=>c.sync(true),400)}
 }
})
setInterval(()=>{if(!document.hidden&&!streaming)for(const c of canvases.values())if(c.ready&&!c.retry)c.sync(true)},4000)
document.addEventListener('visibilitychange',()=>{for(const c of canvases.values())if(c.ready){if(document.hidden&&c.others.size)c.hello(true);c.sync(!document.hidden)}})
window.addEventListener('beforeunload',e=>{
 for(const c of canvases.values()){
  const steps=c.ready&&c.data.may&&!c.fixed?c.data.steps():[];if(!steps.length)continue
  const body=JSON.stringify({about:c.about,steps})
  if(c.retry||body.length>60000)e.preventDefault()
  else fetch(service('/api/canvas'),{method:'POST',keepalive:true,headers:{'Content-Type':'application/json'},body}).catch(()=>{})
 }
})
window.addEventListener('resize',()=>{for(const c of canvases.values())if(c.ready){c.placeBar();c.step(0)}})

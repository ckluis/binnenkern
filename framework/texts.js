// A text that several people write in at once. The page holds the paragraphs as
// the server last had them and as they stand here. What differs goes to the
// server a moment after somebody stops, and what others did comes back and is
// brought together with what is still being typed.
const inlineMarks=/`([^`\n]+)`|\*\*(.+?)\*\*|~~(.+?)~~|\b_([^_\n]+)_\b|\[([^\]\n]+)\]\((https?:\/\/[^\s()<>"]+)\)/s
const stateWords={Saving:say('Saving'),Saved:say('Saved'),'Not saved':say('Not saved'),'Not saved yet. Trying again.':say('Not saved yet. Trying again.')}
const kindNames={text:[say('Text'),say('Plain words')],h1:[say('Heading 1'),'#'],h2:[say('Heading 2'),'##'],h3:[say('Heading 3'),'###'],bullet:[say('Bulleted list'),'-'],number:[say('Numbered list'),'1.'],check:[say('Checklist'),'[]'],quote:[say('Quote'),'>'],code:[say('Code'),'```'],line:[say('Divider'),'---'],table:[say('Table'),say('Rows and columns')],file:[say('File or picture'),say('Up to the size for files')]}
const signs={'#':'h1','##':'h2','###':'h3','-':'bullet','*':'bullet','1.':'number','1)':'number','[]':'check','[ ]':'check','>':'quote'}
const listKinds=['bullet','number','check'],closedKinds=['line','file','table'],headKinds=['h1','h2','h3']
const textKey=()=>{let out='';for(const n of crypto.getRandomValues(new Uint8Array(12)))out+='abcdefghijklmnopqrstuvwxyz234567'[n%32];return out}
const make=(name,className,text)=>{const el=document.createElement(name);if(className)el.className=className;if(text!==undefined)el.textContent=text;return el}

// inlineInto draws a text with its marks. readInline is the way back.
function inlineInto(box,text){
 for(let m;text&&(m=inlineMarks.exec(text));text=text.slice(m.index+m[0].length)){
  if(m.index)box.append(text.slice(0,m.index))
  const kind=m[1]!==undefined?'code':m[2]!==undefined?'strong':m[3]!==undefined?'s':m[4]!==undefined?'em':'a',el=make(kind)
  if(kind==='code')el.textContent=m[1]
  else if(kind==='a'){el.href=m[6];el.dataset.link='';el.textContent=m[5]}
  else inlineInto(el,m[2]??m[3]??m[4])
  box.append(el)
 }
 if(text)box.append(text)
}
function markOf(node){
 const name=node.localName,style=node.style||{}
 if(name==='strong'||name==='b')return style.fontWeight==='normal'||style.fontWeight==='400'?'':'**'
 if(name==='em'||name==='i')return style.fontStyle==='normal'?'':'_'
 if(name==='s'||name==='strike'||name==='del')return '~~'
 if(name==='code')return '`'
 if(style.fontWeight==='bold'||Number(style.fontWeight)>=600)return '**'
 if(style.fontStyle==='italic')return '_'
 return ''
}
// readInline gives the text of an element, and where a point in it is.
function readInline(box,at){
 let out='',pos=-1
 const walk=(node,inside)=>{
  if(node.nodeType===3){
   if(at&&at.node===node)pos=out.length+at.offset
   out+=node.data.replace(/\u00a0/g,' ');return
  }
  if(node.nodeType!==1&&node.nodeType!==11)return
  if(node.localName==='br'){if(node!==box.lastChild&&node.parentNode.lastChild!==node||node.nextSibling)out+='\n';return}
  let mark=node===box?'':markOf(node),link=node!==box&&node.localName==='a'&&'link' in node.dataset?node.getAttribute('href'):''
  if(mark&&(inside.includes(mark)||inside.includes('`')||!node.textContent.trim()))mark=''
  if(inside.includes('`')||!node.textContent)link=''
  out+=mark+(link?'[':'')
  const kids=node.childNodes
  for(let i=0;i<kids.length;i++){if(at&&at.node===node&&at.offset===i)pos=out.length;walk(kids[i],mark?[...inside,mark]:inside)}
  if(at&&at.node===node&&at.offset>=kids.length)pos=out.length
  out+=(link?']('+link+')':'')+mark
 }
 walk(box,[])
 return {text:out,pos}
}
// pointIn finds the place in an element for a place in its text.
function pointIn(box,pos){
 let count=0,found,last
 const walk=(node,inside)=>{
  if(found)return
  if(node.nodeType===3){
   last=node
   if(pos<=count+node.length)found=[node,Math.max(0,pos-count)]
   count+=node.length;return
  }
  if(node.nodeType!==1||node.localName==='br')return
  let mark=node===box?'':markOf(node),link=node!==box&&node.localName==='a'&&'link' in node.dataset?node.getAttribute('href'):''
  if(mark&&(inside.includes(mark)||inside.includes('`')||!node.textContent.trim()))mark=''
  if(inside.includes('`')||!node.textContent)link=''
  count+=mark.length+(link?1:0)
  for(const x of node.childNodes)walk(x,mark?[...inside,mark]:inside)
  count+=(link?link.length+3:0)+mark.length
 }
 walk(box,[])
 return found||(last&&last.parentNode===box?[last,last.length]:last?[box,box.childNodes.length]:[box,0])
}
// carry moves a place in a text along with a change of that text.
function carry(old,now,pos){
 const a=partsOf(old),starts=[0]
 for(const x of a)starts.push(starts.at(-1)+x.length)
 let out=pos
 for(const h of hunks(a,partsOf(now))){
  const from=starts[h.from],to=starts[h.to],size=h.words.join('').length
  if(to<=pos&&!(from===to&&from===pos))out+=size-(to-from)
  else if(from<pos)out=out-pos+from+Math.min(pos-from,size)
 }
 return Math.max(0,Math.min(out,now.length))
}
// leavesOf reads paragraphs from something copied elsewhere.
const blockTags={h1:'h1',h2:'h2',h3:'h3',h4:'h3',h5:'h3',h6:'h3',p:'text',div:'text',li:'bullet',blockquote:'quote',pre:'code',section:'text',article:'text',tr:'text',ul:'',ol:'',table:'',tbody:'',thead:'',body:'',header:'',main:'',footer:'',figure:'',dl:'',dt:'text',dd:'text'}
function leavesOf(html){
 const out=[],doc=new DOMParser().parseFromString(html,'text/html')
 let line=null
 const close=()=>{
  if(line){
   let {text}=readInline(line.box)
   text=line.kind==='code'?text.replace(/\n$/,''):text.trim()
   if(text||line.keep)out.push({kind:line.kind,depth:line.depth,checked:line.checked,text})
  }
  line=null
 }
 const start=(kind,depth,checked,keep)=>{close();line={kind,depth,checked:!!checked,keep,box:make('div')}}
 const inline=(node,into,pre)=>{
  if(node.nodeType===3){into.append(pre?node.data:node.data.replace(/\s+/g,' '));return}
  if(node.nodeType!==1||['script','style','meta','link','title','input','button','svg','img'].includes(node.localName))return
  const copy=node.cloneNode(false)
  if(node.localName==='a'&&/^https?:/.test(node.getAttribute('href')||'')&&node.textContent.trim()!==node.getAttribute('href')&&!node.classList.contains('bk-record'))copy.dataset.link=''
  into.append(copy)
  for(const x of node.childNodes)inline(x,copy,pre)
 }
 const holds=node=>Object.keys(blockTags).some(tag=>node.querySelector(tag))
 const walk=(node,kind,depth)=>{
  for(const x of node.childNodes){
   const tag=x.localName
   if(x.nodeType===1&&['script','style','meta','link','title','head'].includes(tag))continue
   if(tag==='table'){const cells=cellsOf(x,inline);if(cells){close();out.push(...tableLeaves(cells,!!one('thead,tr:first-child>th:first-child',x)));continue}}
   if(x.nodeType===1&&x.dataset?.kind&&kindNames[x.dataset.kind]){
    start(x.dataset.kind,Number(x.dataset.depth)||0,'checked' in x.dataset,true)
    for(const y of x.childNodes)inline(y,line.box,true)
    close();continue
   }
   if(tag==='hr'){close();out.push({kind:'line',depth:0,checked:false,text:''});continue}
   if(tag in blockTags){
    const list=tag==='ul'||tag==='ol'
    const next=tag==='li'?(x.parentNode.localName==='ol'?'number':'bullet'):blockTags[tag]||kind
    const deeper=list&&node.closest?.('li')?depth+1:depth
    const box=tag==='li'&&x.querySelector('input[type=checkbox]')
    if(list||!blockTags[tag]){close();walk(x,next,deeper);close();continue}
    const own=kind==='bullet'||kind==='number'||kind==='check'||kind==='quote'?(tag==='li'?next:tag==='p'||tag==='div'?kind:next):next
    start(box?'check':own,depth,box&&box.hasAttribute('checked'))
    if(tag==='pre'){inline(x,line.box,true);for(const c of all('code',line.box))c.replaceWith(...c.childNodes)}
    else walk(x,box?'check':own,depth)
    if(tag==='tr'&&line)line.box.append('')
    close();continue
   }
   if(x.nodeType===3&&!x.data.trim()&&!line)continue
   if(x.nodeType===1&&holds(x)){walk(x,kind,depth);continue}
   if(!line)start(kind||'text',depth)
   if(tag==='td'||tag==='th'){if(line.box.textContent)line.box.append(' | ')}
   inline(x,line.box)
  }
 }
 walk(doc.body,'text',0);close()
 return out.slice(0,3000)
}
// cellsOf reads a table, unless it only arranges a page.
function cellsOf(table,inline){
 const rows=all('tr',table).filter(x=>x.closest('table')===table)
 if(one('table',table)||rows.length*Math.max(0,...rows.map(x=>x.cells.length))<2)return null
 return rows.map(row=>[...row.cells].flatMap(cell=>{
  const box=make('div');for(const x of cell.childNodes)inline(x,box)
  for(const x of all('p,div,li',box))if(x.nextSibling)x.append(make('br'),'')
  return [readInline(box).text.trim(),...Array(Math.min(20,cell.colSpan)-1).fill('')]
 }))
}
// linesOf reads paragraphs from plain text, with the usual signs in front.
function linesOf(text){
 const out=[],lines=text.replace(/\r\n?/g,'\n').split('\n')
 let code=null,steps=[]
 for(let i=0;i<lines.length;i++){
  const raw=lines[i]
  if(/^\s*```/.test(raw)){if(code){out.push({kind:'code',depth:0,checked:false,text:code.join('\n')});code=null}else code=[];continue}
  if(code){code.push(raw);continue}
  if(!raw.trim())continue
  const table=tableAt(lines,i)
  if(table){out.push(...table.leaves);i+=table.lines-1;continue}
  if(/^\s*(---+|\*\*\*+)\s*$/.test(raw)){out.push({kind:'line',depth:0,checked:false,text:''});continue}
  const m=/^(\s*)(#{1,3}|[-*•]\s\[[ xX]?\]|\[[ xX]?\]|[-*•]|\d+[.)]|>)\s+(.*)$/.exec(raw)
  if(!m){out.push({kind:'text',depth:0,checked:false,text:raw.trim().replace(/^\\(?=[#>|`*+\d-])/,'')});continue}
  const sign=m[2],kind=sign[0]==='#'?'h'+sign.length:sign.includes('[')?'check':sign==='>'?'quote':/\d/.test(sign)?'number':'bullet'
  // How far a point is set in depends on the ones before it.
  const wide=m[1].replace(/\t/g,'    ').length
  if(listKinds.includes(kind)){steps=steps.filter(x=>x<wide);steps.push(wide)}else steps=[]
  out.push({kind,depth:Math.max(0,Math.min(5,steps.length-1)),checked:/x/i.test(sign),text:m[3].trim()})
 }
 if(code)out.push({kind:'code',depth:0,checked:false,text:code.join('\n')})
 return out.slice(0,3000)
}
const plainInline=text=>{const box=make('div');inlineInto(box,text);return box.textContent}

class Text{
 constructor(root,part){
  if(part)return
  Object.assign(this,{root,about:root.dataset.text,list:root.dataset.list,base:new Map(),now:new Map(),order:[],dropped:new Map(),moved:new Set(),at:'',rev:0,may:false,past:[],future:[],retry:0,ready:false,writers:new Map()})
  this.watcher=new MutationObserver(list=>this.noticed(list))
  this.listeners()
  this.sync(true)
 }
 block(key){return this.root.querySelector(':scope > [data-key="'+key+'"]')}
 body(key){return this.block(key)?.querySelector(':scope > .bk-body')}
 keyAt(node){const el=node?.nodeType===1?node:node?.parentElement,b=el?.closest('.bk-block');return b&&this.root.contains(b)?b.dataset.key:''}

 // ---- What is on the page
 quiet(change){
  const list=this.watcher.takeRecords()
  if(list.length)this.noticed(list)
  try{return change()}finally{this.watcher.takeRecords()}
 }
 draw(key,force){
  const x=this.now.get(key),item=this.base.get(key)
  let el=this.block(key)
  if(!el){el=make('div','bk-block');el.dataset.key=key;el.id='p-'+key;el.append(make('div','bk-body'))}
  const kind=x.kind
  if(el.dataset.kind!==kind){
   el.dataset.kind=kind
   if(headKinds.includes(kind)){el.setAttribute('role','heading');el.setAttribute('aria-level',Number(kind[1])+1)}
   else{el.removeAttribute('role');el.removeAttribute('aria-level')}
   force=true
  }
  if(x.depth)el.dataset.depth=x.depth;else delete el.dataset.depth
  el.toggleAttribute('data-checked',kind==='check'&&x.checked)
  let box=el.querySelector(':scope > input')
  if(kind==='check'){
   if(!box){box=make('input');box.type='checkbox';box.setAttribute('aria-label',say('Done'));box.contentEditable='false';el.prepend(box)}
   box.disabled=!this.may;box.checked=x.checked;box.tabIndex=this.may?0:-1
  }else box?.remove()
  const body=el.querySelector(':scope > .bk-body'),same=item&&item.text===x.text&&item.kind===kind
  if(kind==='table'){delete body.dataset.html;showTable(this,body,x,same&&item)}
  else if(closedKinds.includes(kind)){
   body.contentEditable='false'
   const html=kind==='line'?'<hr>':same?item.html:'<p>Uploading</p>'
   if(force||body.dataset.html!==html){body.innerHTML=html;body.dataset.html=html}
  }else if(force||readInline(body).text!==x.text||same&&body.dataset.html!==item.html&&this.here!==key){
   body.removeAttribute('contenteditable');delete body.dataset.html
   if(same&&this.here!==key){body.innerHTML=item.html;body.dataset.html=item.html}
   if(!same||this.here===key||readInline(body).text!==x.text){
    body.replaceChildren()
    if(kind==='code')body.textContent=x.text;else inlineInto(body,x.text)
    if(readInline(body).text!==x.text)body.textContent=x.text
   }
   if(!x.text||x.text.endsWith('\n'))body.append(make('br'))
  }
  // A paragraph runs the way of its own words, and an empty one that of the page.
  const side=closedKinds.includes(kind)||kind==='table'?'':kind==='code'?'ltr':sideOf(plainInline(x.text))
  if(side)el.dir=side;else el.removeAttribute('dir')
  el.toggleAttribute('data-blank',!x.text&&!closedKinds.includes(kind))
  let card=el.querySelector(':scope > .bk-card')
  const wanted=same&&this.here!==key?item.card:''
  if((card?.outerHTML||'')!==wanted){card?.remove();if(wanted){el.insertAdjacentHTML('beforeend',wanted);el.lastChild.contentEditable='false'}}
  return el
 }
 // show brings the page in line, and keeps the caret where it was.
 show(caret,keys){
  this.quiet(()=>{
   const held=caret===undefined?this.held():caret
   for(const el of [...this.root.children])if(!this.now.has(el.dataset.key))el.remove()
   let next=this.root.firstElementChild,moved=false
   for(const key of this.order){
    const el=!keys||keys.has(key)||!this.block(key)?this.draw(key):next?.dataset.key===key?next:this.block(key)
    if(el!==next){this.root.insertBefore(el,next);moved=true}else next=next.nextElementSibling
   }
   this.count()
   if(held)this.hold(held)
  })
 }
 count(){
  const counts=[]
  for(const key of this.order){
   const x=this.now.get(key),el=this.block(key)
   counts.length=Math.min(counts.length,x.depth+1)
   if(x.kind==='number'){counts[x.depth]=(counts[x.depth]||0)+1;const n=counts[x.depth]+'.';if(el.dataset.number!==n)el.dataset.number=n}
   else{counts.length=Math.min(counts.length,x.depth);if('number' in el.dataset)delete el.dataset.number}
  }
  this.root.toggleAttribute('data-blank',this.order.every(k=>!this.now.get(k).text&&this.now.get(k).kind==='text'))
 }
 // held is what is selected, in paragraphs and places in their text.
 held(){
  const s=getSelection()
  if(!s.rangeCount||!this.root.contains(s.anchorNode)||!this.root.contains(s.focusNode)||!this.root.isContentEditable)return null
  if(this.cellAt(s.anchorNode)&&this.keyAt(s.anchorNode)===this.keyAt(s.focusNode)&&!(this instanceof Cell))return null
  const a=this.point(s.anchorNode,s.anchorOffset),b=s.isCollapsed?a:this.point(s.focusNode,s.focusOffset)
  if(!a||!b)return null
  const i=this.order.indexOf(a.key),j=this.order.indexOf(b.key),turned=i>j||i===j&&a.pos>b.pos
  let from=turned?b:a,to=turned?a:b
  // Three clicks select up to the start of the next paragraph.
  if(from.key!==to.key&&to.pos===0){const key=this.order[this.order.indexOf(to.key)-1];to={key,pos:this.now.get(key).text.length}}
  return {a,b,from,to,single:s.isCollapsed||from.key===to.key&&from.pos===to.pos}
 }
 point(node,offset){
  if(node===this.root){
   const el=this.root.children[offset]||this.root.lastElementChild
   return el&&{key:el.dataset.key,pos:this.root.children[offset]?0:this.now.get(el.dataset.key)?.text.length||0}
  }
  const key=this.keyAt(node),body=key&&this.body(key)
  if(!key||!this.now.has(key))return null
  if(!body||!body.contains(node)||closedKinds.includes(this.now.get(key).kind))return {key,pos:0}
  const {text,pos}=readInline(body,{node,offset})
  return {key,pos:Math.max(0,Math.min(pos,text.length))}
 }
 hold({a,b}){
  const from=this.body(a.key),to=this.body(b.key)
  if(!from||!to)return
  const [n,i]=pointIn(from,a.pos),[m,j]=pointIn(to,b.pos),s=getSelection()
  if(s.anchorNode===n&&s.anchorOffset===i&&s.focusNode===m&&s.focusOffset===j)return
  s.setBaseAndExtent(n,i,m,j)
 }
 caret(key,pos){const x={key,pos};this.here=key;return {a:x,b:x}}
 // parts gives the text before and after a place, each with whole marks.
 parts({key,pos}){
  const body=this.body(key),[node,offset]=pointIn(body,pos),read=set=>{const r=document.createRange();r.selectNodeContents(body);set(r);const box=make('div');box.append(r.cloneContents());return readInline(box).text}
  if(this.now.get(key).kind==='code'){const t=this.now.get(key).text;return [t.slice(0,pos),t.slice(pos)]}
  let after=read(r=>r.setStart(node,offset))
  return [read(r=>r.setEnd(node,offset)),after]
 }
 // spelled writes the selected paragraphs with their marks, as Markdown does.
 spelled(h){
  const keys=this.chosen(h),r=document.createRange()
  let out=''
  for(const [i,key] of keys.entries()){
   const x=this.now.get(key),body=this.body(key),box=make('div')
   r.selectNodeContents(body)
   if(key===h.from.key)r.setStart(...pointIn(body,h.from.pos))
   if(key===h.to.key)r.setEnd(...pointIn(body,h.to.pos))
   box.append(r.cloneContents())
   const {text}=readInline(box),sign=keys.length<2?'':'  '.repeat(x.depth)+({h1:'# ',h2:'## ',h3:'### ',bullet:'- ',number:'1. ',check:x.checked?'- [x] ':'- [ ] ',quote:'> '}[x.kind]||'')
   out+=(i?listKinds.includes(x.kind)&&this.now.get(keys[i-1]).kind===x.kind?'\n':'\n\n':'')+(x.kind==='code'&&keys.length>1?'```\n'+text+'\n```':sign+text)
  }
  return out
 }
 join(a,b){for(const m of ['**','~~'])if(a.endsWith(m)&&b.startsWith(m)&&a.length>m.length&&b.length>m.length)return a.slice(0,-2)+b.slice(2);return a+b}

 // ---- Changes made here
 // act runs a change of paragraphs, so that it can be taken back.
 act(change,typing){
  const before=this.now,order=this.order,held=this.held()
  this.now=new Map(before);this.order=[...order]
  const caret=change()
  const list=[]
  for(const [key,x] of before)if(this.now.get(key)!==x)list.push({key,was:x,now:this.now.get(key)||null,after:order[order.indexOf(key)-1]||''})
  for(const [key,x] of this.now)if(!before.has(key))list.push({key,was:null,now:x})
  if(!typing&&order.length===this.order.length&&order.some((k,i)=>k!==this.order[i]))list.push({order})
  if(!list.length)return caret&&this.hold(caret)
  this.drop(before)
  const last=this.past.at(-1)
  if(typing&&last?.typing===typing&&Date.now()-last.when<1200&&list.length===1&&last.list[0].now===list[0].was&&!/\s/.test(typing==='type'?list[0].now.text.at(-1)||'':'x')){last.list[0].now=list[0].now;last.when=Date.now()}
  else{this.past.push({list,held,typing,when:Date.now()});if(this.past.length>300)this.past.shift()}
  this.future=[]
  this.show(caret,new Set(list.map(x=>x.key)))
  this.later()
 }
 // drop remembers what was taken away here, and what came back.
 drop(before){
  for(const [key] of before)if(!this.now.has(key)&&this.base.has(key))this.dropped.set(key,this.base.get(key).text)
  for(const key of [...this.dropped.keys()])if(this.now.has(key))this.dropped.delete(key)
 }
 set(key,change){this.now.set(key,{...this.now.get(key),...change})}
 add(after,leaf){
  const key=textKey()
  this.order.splice(after?this.order.indexOf(after)+1:0,0,key)
  this.now.set(key,{key,kind:'text',text:'',depth:0,checked:false,...leaf})
  return key
 }
 remove(key){this.order=this.order.filter(k=>k!==key);this.now.delete(key);this.some()}
 // some makes sure that there is a paragraph to write in.
 some(){if(!this.order.length)return this.add('',{})}
 undo(from,to){
  const x=from.pop()
  if(!x)return
  const before=this.now,held=this.held(),back=[]
  this.now=new Map(before);const order=this.order;this.order=[...order]
  // What comes back stands after what it stood after, so that one comes first.
  const gone=x.list.filter(y=>y.was&&!this.now.has(y.key)),again=[]
  while(gone.length){
   const i=Math.max(0,gone.findIndex(y=>!y.after||!gone.some(z=>z.key===y.after)))
   again.push(...gone.splice(i,1))
  }
  for(const y of [...x.list.filter(y=>!again.includes(y)).reverse(),...again]){
   if(y.order){
    back.push({order});const known=y.order.filter(k=>this.now.has(k))
    this.order=[...known,...this.order.filter(k=>!known.includes(k))];known.forEach(k=>this.moved.add(k));continue
   }
   const cur=this.now.get(y.key)
   if(!y.was){
    if(cur){back.push({key:y.key,was:cur,now:null,after:order[order.indexOf(y.key)-1]||''});this.order=this.order.filter(k=>k!==y.key);this.now.delete(y.key)}
   }else if(!cur){
    const i=this.order.indexOf(y.after);this.order.splice(i+1,0,y.key);this.now.set(y.key,y.was);back.push({key:y.key,was:null,now:y.was})
   }else{
    const next={...cur,text:y.now?mergedAs(cur.kind,y.now.text,cur.text,y.was.text):cur.text}
    for(const f of ['kind','depth','checked'])if(y.now&&cur[f]===y.now[f])next[f]=y.was[f]
    this.now.set(y.key,next);back.push({key:y.key,was:cur,now:next})
   }
  }
  this.some();this.drop(before)
  to.push({list:back,held,when:0})
  const goal=x.held&&this.now.has(x.held.a.key)&&this.now.has(x.held.b.key)?x.held:null
  if(goal)this.here=goal.b.key
  this.show(goal);this.later()
 }
 // noticed reads what the browser changed by itself.
 noticed(list){
  if(!this.ready||!this.may||this.composing)return
  const keys=new Set()
  let odd=false,cells=false
  for(const m of list){
   if(this.cellAt(m.target)){cells=true;continue}
   if(m.target===this.root){odd=true;continue}
   const key=this.keyAt(m.target)
   if(key&&this.now.has(key))keys.add(key)
  }
  if(odd){
   for(const el of [...this.root.childNodes])if(el.nodeType!==1||!this.now.has(el.dataset?.key)){
    const text=el.nodeType===3||el.nodeType===1?readInline(el).text.trim():''
    const held=this.held();el.remove()
    if(text)this.act(()=>{const k=this.add(this.keyBefore(held),{text});return this.caret(k,text.length)})
   }
   if(this.order.some(k=>!this.block(k)))this.act(()=>{for(const k of [...this.order])if(!this.block(k))this.remove(k);const k=this.order[0];return this.caret(k,0)})
  }
  if(cells&&this.cell?.box)this.cell.typed('cell')
  // A browser may take the inside of a paragraph along with its words.
  for(const el of this.root.children){
   const key=el.dataset.key
   if(!this.now.has(key)||one(':scope > .bk-body',el)&&all('.bk-body',el).length===1)continue
   keys.delete(key)
   const text=closedKinds.includes(this.now.get(key).kind)?this.now.get(key).text:readInline(el).text.trim()
   el.replaceChildren(make('div','bk-body'));this.act(()=>{this.set(key,{text});return this.caret(key,text.length)});this.draw(key,true)
  }
  // What changed in one go is taken back in one go, such as bold over two paragraphs.
  const from=this.past.length
  for(const key of keys)this.typed(key)
  if(keys.size>1&&this.past.length>from+1){const list=this.past.splice(from);this.past.push({...list[0],list:list.flatMap(x=>x.list),typing:undefined})}
 }
 keyBefore(held){return held?.from.key||this.order.at(-1)||''}
 typed(key){
  const x=this.now.get(key),body=this.body(key)
  if(!x||closedKinds.includes(x.kind))return
  if(!body)return this.show()
  const text=readInline(body).text,held=this.held()
  if(text===x.text)return
  const typing=text.length>x.text.length?'type':'erase'
  // The browser drew this already, so only the state changes.
  this.quiet(()=>{if(!body.firstChild)body.append(make('br'))})
  const pos=held?.a.key===key?held.a.pos:text.length
  // Marks that were typed out turn into what they mean once writing goes on.
  const plain=x.kind!=='code'&&plainInline(text)!==body.textContent&&!(pos===text.length&&/[*_~`)]$/.test(text))
  this.here=key
  this.act(()=>{this.set(key,{text})},typing)
  if(plain)this.quiet(()=>{this.draw(key,true);if(held)this.hold(held)})
  this.shortcut(key,pos)
 }
 // shortcut turns "- " and the like at the start into what it stands for.
 shortcut(key,pos){
  const x=this.now.get(key)
  if(x.kind==='code')return
  const m=/^(\S{1,3}|\[ \])\s/.exec(x.text),kind=m&&pos===m[0].length&&signs[m[1]]
  if(kind&&x.kind!==kind&&this.has(kind))return this.act(()=>{this.set(key,{kind,text:x.text.slice(m[0].length)});return this.caret(key,0)})
  if(x.kind!=='text')return
  if(x.text==='```'&&this.has('code'))return this.act(()=>{this.set(key,{kind:'code',text:''});return this.caret(key,0)})
  if(x.text==='---'&&this.has('line'))return this.act(()=>{this.set(key,{kind:'line',text:''});return this.caret(this.add(key,{}),0)})
 }
 has(kind){return this.kinds?.includes(kind)}
 // erase takes away what is selected and gives the place where it was.
 erase(h){
  if(h.single)return h.from
  const [head]=this.parts(h.from),[,tail]=this.parts(h.to),i=this.order.indexOf(h.from.key),j=this.order.indexOf(h.to.key),first=this.now.get(h.from.key)
  const gone=this.order.slice(i+1,j+1)
  if(closedKinds.includes(first.kind))this.set(h.from.key,{kind:'text',text:''})
  const last=this.now.get(h.to.key),text=this.join(closedKinds.includes(first.kind)?'':head,closedKinds.includes(last.kind)?'':tail)
  this.set(h.from.key,{text})
  for(const k of gone){this.order=this.order.filter(x=>x!==k);this.now.delete(k)}
  return {key:h.from.key,pos:Math.min(head.length,text.length)}
 }
 write(text){
  const h=this.held();if(!h)return
  this.act(()=>{const at=this.erase(h),x=this.now.get(at.key);if(closedKinds.includes(x.kind))return;this.set(at.key,{text:x.text.slice(0,at.pos)+text+x.text.slice(at.pos)});return this.caret(at.key,at.pos+text.length)})
 }
 split(){
  const h=this.held();if(!h)return
  this.act(()=>{
   const many=!h.single,at=this.erase(h),x=this.now.get(at.key)
   if(closedKinds.includes(x.kind))return this.caret(this.add(at.key,{}),0)
   if(x.kind==='code'){
    if(!many&&at.pos===x.text.length&&x.text.endsWith('\n')){this.set(at.key,{text:x.text.slice(0,-1)});return this.caret(this.add(at.key,{}),0)}
    this.set(at.key,{text:x.text.slice(0,at.pos)+'\n'+x.text.slice(at.pos)});return this.caret(at.key,at.pos+1)
   }
   if(!x.text&&(x.kind!=='text')){
    // An empty line ends a list, one step at a time.
    this.set(at.key,x.depth?{depth:x.depth-1}:{kind:'text'});return this.caret(at.key,0)
   }
   const [head,tail]=many?[x.text.slice(0,at.pos),x.text.slice(at.pos)]:this.parts(at),same=listKinds.includes(x.kind)
   if(!head&&tail){
    // At the start an empty paragraph goes before, so comments stay with the words.
    const i=this.order.indexOf(at.key);this.add(this.order[i-1]||'',{kind:same?x.kind:'text',depth:x.depth});return this.caret(at.key,0)
   }
   this.set(at.key,{text:head})
   return this.caret(this.add(at.key,{kind:same||tail&&x.kind==='quote'?x.kind:'text',depth:same?x.depth:0,text:tail}),0)
  })
 }
 // back joins with the paragraph before, or makes the kind plain first.
 back(key){
  const x=this.now.get(key),i=this.order.indexOf(key),up=this.order[i-1]
  if(x.depth)return this.act(()=>{this.set(key,{depth:x.depth-1});return this.caret(key,0)})
  if(x.kind!=='text'&&!closedKinds.includes(x.kind))return this.act(()=>{this.set(key,{kind:'text'});return this.caret(key,0)})
  if(!up)return
  const y=this.now.get(up)
  if(y.kind==='table')return this.leaveTable(key,-1)
  this.act(()=>{
   if(closedKinds.includes(y.kind)){this.remove(up);return this.caret(key,0)}
   const pos=y.text.length
   if(!y.text&&x.text){this.remove(up);return this.caret(key,0)}
   this.set(up,{text:this.join(y.text,x.text)});this.remove(key);return this.caret(up,pos)
  })
 }
 forward(key){
  const i=this.order.indexOf(key),next=this.order[i+1],x=this.now.get(key),y=this.now.get(next)
  if(!y)return
  if(y.kind==='table')return this.enter(next)
  this.act(()=>{
   if(!closedKinds.includes(y.kind))this.set(key,{text:this.join(x.text,y.text)})
   this.remove(next);return this.caret(key,x.text.length)
  })
 }
 edge(h,end){
  const body=this.body(h.from.key),s=getSelection()
  if(!body||!body.contains(s.anchorNode))return true
  const r=document.createRange();r.selectNodeContents(body);end?r.setStart(s.anchorNode,s.anchorOffset):r.setEnd(s.anchorNode,s.anchorOffset)
  return !r.toString()
 }
 turn(keys,kind){
  this.act(()=>{
   const every=keys.every(k=>this.now.get(k).kind===kind)
   for(const k of keys){const x=this.now.get(k);if(!closedKinds.includes(x.kind))this.set(k,{kind:every?'text':kind,depth:listKinds.includes(kind)&&!every?x.depth:0,text:kind==='code'?plainInline(x.text):x.text})}
   const h=this.held();if(h)return h
  })
 }
 deepen(step){
  const h=this.held();if(!h)return
  const keys=this.chosen(h).filter(k=>listKinds.includes(this.now.get(k).kind))
  this.act(()=>{for(const k of keys){const i=this.order.indexOf(k),up=this.now.get(this.order[i-1]),x=this.now.get(k);this.set(k,{depth:Math.max(0,Math.min(x.depth+step,step>0?(up&&listKinds.includes(up.kind)?up.depth+1:0):5,5))})}return h})
 }
 chosen(h){return this.order.slice(this.order.indexOf(h.from.key),this.order.indexOf(h.to.key)+1)}
 shift(keys,step){
  const i=this.order.indexOf(keys[0]),j=this.order.indexOf(keys.at(-1))
  if(step<0?i<1:j>=this.order.length-1)return
  const h=this.held()
  this.act(()=>{
   const rest=this.order.filter(k=>!keys.includes(k));rest.splice(i+step,0,...keys);this.order=rest;keys.forEach(k=>this.moved.add(k));return h||undefined
  })
 }
 moveTo(key,before){
  if(key===before)return
  this.act(()=>{const rest=this.order.filter(k=>k!==key),i=before?rest.indexOf(before):rest.length;rest.splice(i<0?rest.length:i,0,key);this.order=rest;this.moved.add(key)})
 }
 // mark makes the selected words bold and so on, or plain again.
 mark(kind){
  const h=this.held();if(!h||h.single)return
  const command={'**':'bold',_:'italic','~~':'strikeThrough'}[kind]
  if(command){
   if(h.from.key===h.to.key&&this.now.get(h.from.key).kind==='code')return
   if(kind==='**'&&headKinds.includes(this.now.get(h.from.key).kind))return
   if(kind==='_'){
    // Part of a word cannot slant by itself in what is stored, so the word does.
    const r=getSelection().getRangeAt(0),word=c=>/[\p{L}\p{N}_]/u.test(c||'')
    let {startContainer:a,startOffset:i,endContainer:b,endOffset:j}=r
    if(a.nodeType===3)while(i&&word(a.data[i-1])&&word(a.data[i]))i--
    if(b.nodeType===3)while(j<b.length&&word(b.data[j])&&word(b.data[j-1]))j++
    getSelection().setBaseAndExtent(a,i,b,j)
   }
   document.execCommand('styleWithCSS',false,false);document.execCommand(command)
   return
  }
  if(h.from.key!==h.to.key)return
  const key=h.from.key,node=getSelection().anchorNode,inside=(node.nodeType===1?node:node.parentElement).closest('code')
  if(this.now.get(key).kind==='code')return
  this.act(()=>{
   if(inside&&this.body(key).contains(inside)){this.quiet(()=>inside.replaceWith(...inside.childNodes));this.set(key,{text:readInline(this.body(key)).text});return this.caret(key,h.from.pos)}
   const [head]=this.parts(h.from),[,tail]=this.parts(h.to),mid=getSelection().toString().replace(/[`\n]/g,' ')
   this.set(key,{text:head+'`'+mid+'`'+tail});return this.caret(key,head.length+mid.length+2)
  })
 }
 link(url,h){
  url=url.trim();if(url&&!/^https?:\/\//.test(url))url='https://'+url
  if(url&&!/^https?:\/\/[^\s()<>"]+$/.test(url))return notice(say('This is not a link that works here'))
  const key=h.from.key
  this.act(()=>{
   const [head]=this.parts(h.from),[,tail]=this.parts(h.to),mid=h.words
   this.set(key,{text:head+(url?'['+mid.replace(/[\][\n]/g,' ')+']('+url+')':mid)+tail});return this.caret(key,(head+(url?'['+mid+']('+url+')':mid)).length)
  })
 }
 paste(leaves){
  const h=this.held();if(!h||!leaves.length)return
  leaves=leaves.flatMap(x=>this.has(x.kind)&&x.kind!=='file'?[x]:spokenText(x).split(x.kind==='table'?'\n':/$^/).map(text=>({...x,kind:'text',text})))
  this.act(()=>{
   const many=!h.single,at=this.erase(h),x=this.now.get(at.key)
   if(leaves.length===1&&(x.text||leaves[0].kind==='text')&&!closedKinds.includes(leaves[0].kind)){
    this.set(at.key,{text:x.text.slice(0,at.pos)+leaves[0].text+x.text.slice(at.pos)});return this.caret(at.key,at.pos+leaves[0].text.length)
   }
   const [head,tail]=many?[x.text.slice(0,at.pos),x.text.slice(at.pos)]:this.parts(at)
   let last=at.key,rest=leaves
   if(!head){this.set(at.key,{...leaves[0]});rest=leaves.slice(1)}
   else if(leaves[0].kind==='text'){this.set(at.key,{text:head+leaves[0].text});rest=leaves.slice(1)}
   else this.set(at.key,{text:head})
   for(const y of rest)last=this.add(last,y)
   const end=this.now.get(last),pos=end.text.length
   if(closedKinds.includes(end.kind)){last=this.add(last,{text:tail});return this.caret(last,0)}
   this.set(last,{text:end.text+tail});return this.caret(last,pos)
  })
 }
 async addFiles(files,after){
  const form=make('form'),limit=Number(this.root.dataset.files)||0
  for(const file of files){
   if(limit&&file.size>limit){notice(say('{1} is larger than {2} MB',file.name,Math.round(limit/1048576)));continue}
   try{
    this.tells(say('Uploading {1}',file.name))
    const body=new FormData();body.append('about',this.about);body.append('file',file,file.name)
    const r=await fetch(service('/api/attachments'),{method:'POST',headers:{Accept:'application/json'},body})
    if(!r.ok)throw Error((await r.text()).trim()||say('The file could not be stored'))
    const id=String((await r.json()).added[0].id)
    this.act(()=>{
     let at=this.now.has(after)?after:this.order.at(-1)
     const x=this.now.get(at)
     if(x&&!x.text&&x.kind==='text'){this.set(at,{kind:'file',text:id});after=at}else after=this.add(at,{kind:'file',text:id})
     if(this.order.at(-1)===after)this.add(after,{})
    })
   }catch(e){notice(file.name+': '+e.message)}
  }
  this.tells('')
 }

 // ---- The server
 later(ms=450){
  this.tells('Saving');this.first??=Date.now()
  clearTimeout(this.timer);this.timer=setTimeout(()=>this.sync(),Math.max(0,Math.min(ms,this.first+2000-Date.now())))
 }
 steps(){
  const out=[...this.dropped].map(([key,was])=>({key,do:'remove',was}))
  const alone=this.order.length===1&&!this.base.size
  let after=''
  for(const key of this.order){
   const x=this.now.get(key),b=this.base.get(key)
   if(!b){if(!(alone&&!x.text&&x.kind==='text'))out.push({key,was:'',text:x.text,kind:x.kind,depth:x.depth,checked:x.checked,after})}
   else{
    const y={}
    if(x.text!==b.text)y.text=x.text
    for(const f of ['kind','depth','checked'])if(x[f]!==b[f])y[f]=x[f]
    if(this.moved.has(key))y.after=after
    if(Object.keys(y).length)out.push({key,was:b.text,...y})
   }
   after=key
  }
  return out.slice(0,500)
 }
 async sync(look){
  if(this.running){this.again=this.again||look||1;return}
  const steps=this.ready&&this.may?this.steps():[]
  if(!steps.length&&!look){this.first=undefined;this.tells('');return}
  this.running=true;clearTimeout(this.timer)
  const sent=new Map(),moved=[]
  for(const s of steps){const x=this.now.get(s.key);if(x)sent.set(s.key,x);if(s.do)this.dropped.delete(s.key);if('after' in s&&this.moved.delete(s.key))moved.push(s.key)}
  this.first=undefined
  try{
   const url=service('/api/texts'),query='?about='+encodeURIComponent(this.about)+(this.at?'&since='+encodeURIComponent(this.at):'')
   const r=steps.length?await fetch(url,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({about:this.about,since:this.at,steps})}):await fetch(url+query)
   if(!r.ok){
    const words=(await r.text()).trim(),error=Error(words);error.final=r.status===422||r.status===403||r.status===404||r.status===401;throw error
   }
   this.take(await r.json(),sent);this.retry=0;this.stopped=false
   this.tells(this.steps().length?'Saving':steps.length?'Saved':this.told==='Saved'?'Saved':'')
  }catch(e){
   for(const s of steps){if(s.do&&!this.now.has(s.key))this.dropped.set(s.key,s.was)}
   moved.forEach(k=>this.moved.add(k))
   if(e.final){this.stopped=true;this.tells('Not saved');if(steps.length)notice(e.message)}
   else{this.tells(steps.length||this.told==='Saving'?'Not saved yet. Trying again.':'');this.retry=Math.min(this.retry+1,6);clearTimeout(this.timer);this.timer=setTimeout(()=>this.sync(look),1000*2**(this.retry-1))}
  }finally{
   this.running=false
   if(this.again){const a=this.again;this.again=0;if(!this.retry)this.sync(a===true)}
   else if(!this.retry&&!this.stopped&&this.ready&&this.may&&this.steps().length)this.later()
  }
 }
 // take brings what the server says together with what is on the page.
 take(x,sent){
  if(this.composing&&this.ready){this.kept=[...this.kept||[],[x,sent]];return}
  this.watcher.takeRecords().length&&this.noticed([])
  const held=this.held(),changed=new Set(),first=!this.ready
  this.at=x.at||this.at;this.rev=Math.max(this.rev,x.rev||0);this.kinds=x.kinds
  const known=this.base,now=new Map(this.now);this.base=new Map(known)
  for(const item of x.items){
   const was=sent.get(item.key)||known.get(item.key),mine=now.get(item.key)
   this.base.set(item.key,item)
   if(!mine){if(!this.dropped.has(item.key)){now.set(item.key,{key:item.key,kind:item.kind,text:item.text,depth:item.depth,checked:item.checked});changed.add(item.key)}continue}
   if(was&&(mine.kind==='table')!==(item.kind==='table')&&item.text!==was.text){now.set(item.key,{key:item.key,kind:item.kind,text:item.text,depth:item.depth,checked:item.checked});changed.add(item.key);continue}
   const text=mergedAs(mine.kind,was?was.text:'',item.text,mine.text),next={...mine,text}
   for(const f of ['kind','depth','checked'])if(!was||mine[f]===was[f])next[f]=item[f]
   if(held&&text!==mine.text)for(const p of [held.a,held.b])if(p.key===item.key)p.pos=carry(mine.text,text,p.pos)
   if(text!==mine.text||['kind','depth','checked'].some(f=>next[f]!==mine[f]))now.set(item.key,next)
   changed.add(item.key)
  }
  // The order of the server counts, and what is new here goes after what it was
  // written after.
  const there=new Set(x.order),order=x.order.filter(k=>now.has(k))
  for(const key of known.keys())if(!there.has(key))this.base.delete(key)
  for(const key of this.dropped.keys())if(!there.has(key))this.dropped.delete(key)
  this.order.forEach((key,i)=>{
   const local=!there.has(key)
   if(local&&known.has(key)){
    const was=sent.get(key)||known.get(key)
    if(now.get(key).text===was.text){now.delete(key);return}
   }
   if(!local&&!this.moved.has(key))return
   if(!local)order.splice(order.indexOf(key),1)
   let j=i-1;while(j>=0&&!order.includes(this.order[j]))j--
   order.splice(j<0?0:order.indexOf(this.order[j])+1,0,key)
  })
  this.now=now;this.order=order
  const was=this.may;this.may=x.may&&!this.root.hasAttribute('data-fixed')
  if(first||was!==this.may){
   this.ready=true
   if(this.may){this.some();this.root.contentEditable='true';this.root.setAttribute('role','textbox');this.root.setAttribute('aria-multiline','true');this.root.spellcheck=true}
   else{this.root.removeAttribute('contenteditable');this.root.removeAttribute('role')}
   this.root.toggleAttribute('data-writable',this.may)
   if(first)this.watcher.observe(this.root,{childList:true,subtree:true,characterData:true})
  }else if(this.may)this.some()
  let caret=held
  if(held)for(const p of [held.a,held.b])if(!this.now.has(p.key)){caret=this.caret(this.order[0],0);break}
  this.show(caret,first?undefined:changed)
  if(first&&this.root.hasAttribute('data-begin')&&this.may&&!this.now.get(this.order[0]).text)this.focus()
  if(first)document.dispatchEvent(new CustomEvent('bk-text',{detail:this}))
 }
 focus(){this.root.focus();const k=this.order[0];this.quiet(()=>this.hold(this.caret(k,0)))}
 tells(text){
  if(this.told===text)return
  this.told=text
  for(const el of all('[data-text-state="'+this.about+'"]'))el.textContent=stateWords[text]??text
 }

 // ---- What people do
 listeners(){
  const on=(name,f,where=this.root)=>where.addEventListener(name,e=>{
   const cell=cellEvents[name]&&this.may&&this.cellAt(e.target)
   if(cell)cellEvents[name](this.useCell(cell),e);else f(e)
  })
  on('beforeinput',e=>this.before(e))
  on('input',()=>{const list=this.watcher.takeRecords();if(list.length)this.noticed(list);this.telling();textMenu.look(this)})
  on('compositionstart',()=>{this.composing=true;const h=this.held();if(h&&h.from.key!==h.to.key)this.erased=true})
  on('compositionend',()=>{
   this.composing=false;const list=this.watcher.takeRecords()
   for(const key of new Set([this.keyAt(getSelection().anchorNode),...list.map(m=>this.keyAt(m.target))]))if(key&&this.now.has(key))this.typed(key)
   if(this.erased){this.erased=false;this.act(()=>{for(const k of [...this.order])if(!this.block(k))this.remove(k)});this.show()}
   const kept=this.kept;this.kept=null;for(const [x,sent] of kept||[])this.take(x,sent)
  })
  on('keydown',e=>this.key(e))
  on('paste',e=>{
   if(!this.may)return
   e.preventDefault();e.stopPropagation()
   const data=e.clipboardData,html=data.getData('text/html'),text=data.getData('text/plain'),h=this.held()
   if(data.files.length&&!text)return this.addFiles([...data.files],h?.to.key)
   if(h&&this.now.get(h.from.key).kind==='code'||this.raw){this.raw=false;return this.write(text.replace(/\r\n?/g,'\n'))}
   if(h&&!h.single&&h.from.key===h.to.key&&/^https?:\/\/[^\s()<>"]+$/.test(text.trim())){h.words=getSelection().toString();return this.link(text,h)}
   const leaves=html&&leavesOf(html)||[]
   this.paste(leaves.length?leaves:text.includes('\n')?linesOf(text):[{kind:'text',depth:0,checked:false,text}])
  })
  const copy=e=>{
   const h=this.held();if(!h||h.single)return
   const plain=[],box=make('div')
   for(const key of this.chosen(h)){
    const x=this.now.get(key),r=document.createRange(),body=this.body(key),g=x.kind==='table'&&readGrid(x.text)
    if(g){const el=drawGrid(g).firstChild;box.append(el);plain.push(gridCells(g).map(y=>y.map(z=>plainInline(z).replaceAll('\n',' ')).join('\t')).join('\n'));continue}
    r.selectNodeContents(body)
    if(key===h.from.key)r.setStart(...pointIn(body,h.from.pos))
    if(key===h.to.key)r.setEnd(...pointIn(body,h.to.pos))
    const part=make('div');part.append(r.cloneContents());const {text}=readInline(part)
    const el=make({h1:'h1',h2:'h2',h3:'h3',quote:'blockquote',code:'pre',line:'hr'}[x.kind]||'p')
    const whole=this.chosen(h).length>1
    if(x.kind==='code')el.textContent=text;else if(x.kind!=='line')inlineInto(el,text)
    if(whole&&x.kind!=='file'){el.dataset.kind=x.kind;if(x.depth)el.dataset.depth=x.depth;if(x.checked)el.dataset.checked=''}
    if(x.kind==='file'){el.textContent=body.textContent.trim()||one('img',body)?.alt||''}
    if(whole)box.append(el);else box.append(...el.childNodes)
    plain.push((whole?'  '.repeat(x.depth)+({bullet:'- ',number:(this.block(key).dataset.number||'1.')+' ',check:x.checked?'[x] ':'[ ] ',quote:'> ',line:'---'}[x.kind]||''):'')+el.textContent)
   }
   e.clipboardData.setData('text/plain',plain.join('\n'));e.clipboardData.setData('text/html',box.innerHTML)
   e.preventDefault()
   if(e.type==='cut'&&this.may)this.act(()=>{const at=this.erase(h);return this.caret(at.key,at.pos)})
  }
  on('copy',copy);on('cut',copy)
  on('drop',e=>{
   if(!this.may)return
   e.preventDefault()
   if(e.dataTransfer.files.length){e.stopPropagation();this.addFiles([...e.dataTransfer.files],this.keyAt(e.target)||this.order.at(-1))}
  })
  on('change',e=>{if(e.target.matches('.bk-block > input')&&this.may){const key=this.keyAt(e.target),checked=e.target.checked;this.act(()=>{this.set(key,{checked})})}})
  on('click',e=>{
   const a=e.target.closest('a[href]')
   if(a&&this.root.contains(a)&&this.may&&'link' in a.dataset||a&&this.may&&a.target==='_blank'){e.preventDefault();if(getSelection().isCollapsed)window.open(a.href,'_blank','noopener')}
  })
  // Below the last paragraph is room to go on.
  on('mousedown',e=>{
   if(e.target!==this.root||!this.may||e.clientY<this.root.lastElementChild.getBoundingClientRect().bottom)return
   e.preventDefault();this.root.focus()
   const k=this.order.at(-1),x=this.now.get(k)
   if(x.kind==='text'&&!x.text)this.quiet(()=>this.hold(this.caret(k,0)));else this.act(()=>this.caret(this.add(k,{}),0))
  })
  on('focusout',()=>setTimeout(()=>{
   if(this.root.contains(document.activeElement)||textMenu.box?.contains(document.activeElement)||textBar.box?.contains(document.activeElement))return
   const key=this.here;this.here='';this.quiet(()=>{if(this.now.has(key)&&this.root.isConnected)this.draw(key)})
   if(tableTools.box?.contains(document.activeElement)||one('.bk-text-actions')?.contains(document.activeElement))return
   this.leaveCell();textMenu.close();textBar.close();this.tellDone();if(this.ready&&this.may&&!this.retry)this.sync()
  },0))
 }
 selected(){
  const s=getSelection(),box=s.rangeCount&&this.cellAt(s.anchorNode)
  if(box&&box.contains(s.focusNode)&&box.isContentEditable){
   const cell=this.useCell(box),key=cell.key,old=this.here
   if(old!==key){this.here=key;if(this.now.has(old))this.quiet(()=>this.draw(old));this.telling(true)}
   for(const el of all(':scope > [data-here]',this.root))delete el.dataset.here
   return textBar.look(cell,cell.held())
  }
  const h=this.held(),key=h?.b.key||''
  if(h)this.leaveCell()
  if(key!==this.here&&this.ready&&!this.composing){
   const old=this.here;this.here=key
   if(old&&this.now.has(old))this.quiet(()=>{const held=this.held();this.draw(old);if(held)this.hold(held)})
   if(key)this.telling(true)
   textMenu.close()
  }
  for(const el of all(':scope > [data-here]',this.root))if(el.dataset.key!==key)delete el.dataset.here
  const el=key&&h.single&&this.block(key);if(el)el.dataset.here=''
  textBar.look(this,h)
 }
 before(e){
  if(!this.may)return e.preventDefault()
  const h=this.held(),type=e.inputType,many=h&&h.from.key!==h.to.key
  if(!h)return
  if(type==='insertParagraph'){e.preventDefault();return this.split()}
  if(type==='insertLineBreak'){e.preventDefault();return this.write('\n')}
  if(type==='historyUndo'){e.preventDefault();return this.undo(this.past,this.future)}
  if(type==='historyRedo'){e.preventDefault();return this.undo(this.future,this.past)}
  if(type.startsWith('format')){
   if(['formatBold','formatItalic','formatStrikeThrough'].includes(type)&&!this.own)e.preventDefault(),this.styled({formatBold:'**',formatItalic:'_',formatStrikeThrough:'~~'}[type])
   else if(!this.own)e.preventDefault()
   return
  }
  if(['insertOrderedList','insertUnorderedList','insertHorizontalRule','insertFromPaste','insertFromDrop','deleteByDrag'].includes(type))return e.preventDefault()
  if(type.startsWith('delete')){
   if(many){e.preventDefault();return this.act(()=>{const at=this.erase(h);return this.caret(at.key,at.pos)})}
   if(!h.single)return
   const forward=type.includes('Forward')
   if(closedKinds.includes(this.now.get(h.from.key).kind)){e.preventDefault();return this.act(()=>{const k=h.from.key;this.set(k,{kind:'text',text:''});return this.caret(k,0)})}
   if(this.edge(h,forward)){e.preventDefault();return forward?this.forward(h.from.key):this.back(h.from.key)}
   return
  }
  if(closedKinds.includes(this.now.get(h.from.key).kind)&&h.single){e.preventDefault();return e.data&&this.act(()=>{const k=this.add(h.from.key,{text:e.data});return this.caret(k,e.data.length)})}
  if(many&&e.cancelable){e.preventDefault();const data=e.data??e.dataTransfer?.getData('text/plain');if(data)this.write(data)}
 }
 styled(kind){this.own=true;try{this.mark(kind)}finally{this.own=false}}
 key(e){
  if(!this.may||e.isComposing)return
  if(textMenu.key(e))return
  const mod=e.metaKey||e.ctrlKey,h=this.held(),k=e.key.toLowerCase(),done=()=>{e.preventDefault();e.stopPropagation()}
  if(!h)return
  if(mod&&k==='z'){done();return e.shiftKey?this.undo(this.future,this.past):this.undo(this.past,this.future)}
  if(mod&&k==='y'){done();return this.undo(this.future,this.past)}
  if(mod&&!e.altKey&&!e.shiftKey&&(k==='b'||k==='i'||k==='e')){done();return this.styled({b:'**',i:'_',e:'`'}[k])}
  if(mod&&e.shiftKey&&k==='s'){done();return this.styled('~~')}
  if(mod&&k==='k'&&!h.single&&h.from.key===h.to.key){done();return textBar.link(this,h)}
  if(mod&&e.shiftKey&&k==='v'){this.raw=true;setTimeout(()=>this.raw=false,500);return}
  if(mod&&e.altKey&&/^[0-3]$/.test(e.code.slice(-1))){done();return this.turn(this.chosen(h),['text','h1','h2','h3'][e.code.slice(-1)])}
  if(mod&&e.shiftKey&&(e.key==='ArrowUp'||e.key==='ArrowDown')){done();return this.shift(this.chosen(h),e.key==='ArrowUp'?-1:1)}
  if(mod&&e.key==='Enter'){const x=this.now.get(h.from.key);if(x.kind==='check'){done();this.act(()=>{this.set(x.key,{checked:!x.checked});return h})}return}
  if(/^Arrow/.test(e.key)&&!mod&&!e.altKey&&!e.shiftKey&&h.single){
   const key=keyAlong(e,this.body(h.a.key)),down=key==='ArrowDown'||key==='ArrowRight',near=this.order[this.order.indexOf(h.a.key)+(down?1:-1)],g=this.now.get(near)?.kind==='table'&&readGrid(this.now.get(near).text)
   if(g&&this.leaving(h,e.key)){done();return this.enter(near,down?'':g.rows.at(-1),key==='ArrowLeft'?g.cols.at(-1):'',key==='ArrowLeft')}
  }
  if(e.key==='Tab'&&!mod&&!e.altKey){
   const x=this.now.get(h.from.key)
   if(x.kind==='code'&&!e.shiftKey){done();return this.write('  ')}
   // Outside a list Tab goes on to the next thing on the page.
   if(this.chosen(h).some(k=>listKinds.includes(this.now.get(k).kind))){done();return this.deepen(e.shiftKey?-1:1)}
  }
 }

 // leaving tells whether an arrow key would go out of the paragraph.
 leaving(h,name){
  if(closedKinds.includes(this.now.get(h.a.key).kind))return true
  if(name==='ArrowLeft'||name==='ArrowRight')return this.edge(h,(name==='ArrowRight')!==mirrored(this.body(h.a.key)))
  const r=caretRect(this),b=this.body(h.a.key).getBoundingClientRect()
  return !r||(name==='ArrowUp'?r.top-b.top<r.height*.7:b.bottom-r.bottom<r.height*.7)
 }

 // ---- Who writes where
 telling(moved){
  if(!streaming||!this.here||!moved&&Date.now()-(this.said||0)<4000)return
  if(moved&&this.saidAt===this.here&&Date.now()-(this.said||0)<4000)return
  this.said=Date.now();this.saidAt=this.here
  sayWriting({about:this.about,at:this.here})
 }
 tellDone(){if(this.saidAt){this.saidAt='';if(streaming)sayWriting({about:this.about,at:'',done:1})}}
 writer({person,name,at,done}){
  const old=this.writers.get(person);clearTimeout(old?.timer)
  if(done||!at)this.writers.delete(person)
  else this.writers.set(person,{name,at,timer:setTimeout(()=>{this.writers.delete(person);this.paintWriters()},20000)})
  this.paintWriters()
 }
 paintWriters(){
  this.quiet(()=>{
   const by={};for(const w of this.writers.values())(by[w.at]??=[]).push(w.name.split(' ')[0])
   for(const el of this.root.children){const names=by[el.dataset.key]?.join(', ');if(names)el.dataset.who=names;else delete el.dataset.who}
  })
 }
}

// The list under the caret: kinds of paragraphs after /, colleagues after @ and
// records after #.
const textMenu={box:null,items:[],at:0,turn:0,
 close(){this.turn++;this.ask?.abort();this.box?.remove();this.box=null;this.items=[];this.word=null},
 // follow keeps the menu at the caret while the page scrolls, as it does by
 // itself when somebody types near the end of the window.
 follow(){
  if(!this.box)return
  const r=this.text.held()&&caretRect(this.text)
  if(!r||r.bottom<0||r.top>innerHeight)return this.close()
  float(this.text,this.box,r)
 },
 async look(text){
  const h=text.held()
  if(!h?.single||text.now.get(h.a.key)?.kind==='code')return this.close()
  const before=text.now.get(h.a.key).text.slice(0,h.a.pos),m=/(?:^|[\s(])([@#/])([^@#/\n]{0,40})$/.exec(before)
  if(!m||m[2].split(' ').length>4||m[1]==='#'&&!m[2].trim()||m[2].startsWith(' '))return this.close()
  const word={sign:m[1],text:m[2],key:h.a.key,from:h.a.pos-m[2].length-1}
  if(word.sign==='/')return this.show(text,word,this.kinds(text,m[2]))
  this.ask?.abort();const turn=++this.turn,ask=this.ask=new AbortController()
  await new Promise(done=>setTimeout(done,word.sign==='@'?40:140))
  if(turn!==this.turn)return
  try{const items=await matching(word,text.about,ask.signal);if(turn===this.turn)items.length?this.show(text,word,items):this.close()}catch{/* The words can be typed in full. */}
 },
 kinds(text,typed){
  const q=typed.trim().toLowerCase()
  return Object.entries(kindNames).filter(([k,[name]])=>text.has(k)&&(k!=='file'||text.root.dataset.files)&&(!q||name.toLowerCase().split(' ').some(w=>w.startsWith(q))||name.toLowerCase().startsWith(q))).map(([kind,[label,hint]])=>({kind,label,hint})).concat(text.root.dataset.write&&(!q||say('Write with the assistant').toLowerCase().split(' ').some(w=>w.startsWith(q)))?[{kind:'assistant',label:say('Write with the assistant'),hint:''}]:[])
 },
 show(text,word,items){
  if(!items.length)return this.close()
  this.box?.remove()
  const box=make('div','bk-suggest bk-float');box.id='bk-text-menu';box.setAttribute('role','listbox');box.setAttribute('aria-label',{'/':say('Kinds of paragraphs'),'@':say('Colleagues'),'#':say('Records')}[word.sign])
  items.forEach((item,i)=>{
   const row=make('button');row.type='button';row.tabIndex=-1;row.id='bk-text-menu-'+i;row.setAttribute('role','option')
   row.append(make('span','',item.label),make('small','',item.hint));if(item.off)row.dataset.off=''
   row.onmousedown=e=>e.preventDefault();row.onclick=()=>this.take(i);box.append(row)
  })
  Object.assign(this,{box,items,text,word});float(text,box,caretRect(text));this.point(0)
 },
 point(i){
  this.at=(i+this.items.length)%this.items.length
  all('button',this.box).forEach((b,j)=>b.setAttribute('aria-selected',String(j===this.at)))
  this.text.root.setAttribute('aria-activedescendant','bk-text-menu-'+this.at);this.box.children[this.at].scrollIntoView({block:'nearest'})
 },
 key(e){
  if(!this.box)return false
  if(e.key==='ArrowDown'||e.key==='ArrowUp')this.point(this.at+(e.key==='ArrowDown'?1:-1))
  else if((e.key==='Enter'||e.key==='Tab')&&!e.metaKey&&!e.ctrlKey&&!e.shiftKey)this.take(this.at)
  else if(e.key==='Escape')this.close()
  else return false
  e.preventDefault();e.stopPropagation();return true
 },
 take(i){
  const {text,word}=this,item=this.items[i],h=text.held();this.close()
  const x=text.now.get(word.key);if(!x||!h)return
  const end=word.typed===0?word.from:h.a.key===word.key?h.a.pos:word.from+word.text.length+1
  if(item.kind){
   const rest=(x.text.slice(0,word.from)+x.text.slice(end)).trimEnd()
   if(item.kind==='assistant'){text.act(()=>{text.set(word.key,{text:rest});return text.caret(word.key,Math.min(word.from,rest.length))});return writeInText(text)}
   if(item.kind==='file'){text.act(()=>{text.set(word.key,{text:rest});return text.caret(word.key,word.from)});return pickFiles(text,word.key)}
   if(item.kind==='table'){
    let key=word.key
    text.act(()=>{
     const leaf={kind:'table',text:gridText(gridOf([['','',''],['','',''],['','','']],true)),depth:0}
     if(rest){text.set(key,{text:rest});key=text.add(key,leaf)}else text.set(key,leaf)
     if(text.order.at(-1)===key)text.add(key,{})
    })
    return text.enter(key)
   }
   return text.act(()=>{
    // With words before it a new paragraph follows, otherwise this one turns.
    if(item.kind==='line'){text.set(word.key,rest?{text:rest}:{kind:'line',text:''});return text.caret(text.add(rest?text.add(word.key,{kind:'line'}):word.key,{}),0)}
    if(rest){text.set(word.key,{text:rest});return text.caret(text.add(word.key,{kind:item.kind}),0)}
    text.set(word.key,{kind:item.kind,text:'',depth:0});return text.caret(word.key,0)
   })
  }
  const put=item.text+' '
  text.act(()=>{text.set(word.key,{text:x.text.slice(0,word.from)+put+x.text.slice(end).replace(/^ /,'')});return text.caret(word.key,word.from+put.length)})
  if(item.off)notice(say('{1} cannot open this and will not be told.',item.label))
 }}
// bringText puts a file with Markdown, plain text or a spreadsheet's commas at
// the end of a text.
function bringText(text){
 const input=make('input');input.type='file';input.accept='.md,.markdown,.txt,.csv,.tsv,text/markdown,text/plain,text/csv'
 input.onchange=async()=>{
  const file=input.files[0];if(!file)return
  if(file.size>1e6)return notice(say('This file is too large. Up to 1 MB fits.'))
  const words=await file.text();if(words.includes('\0'))return notice(say('This file has no text to read.'))
  const title=one('[data-title="'+text.about+'"]')?.value?.trim()
  let leaves=/\.(csv|tsv)$/i.test(file.name)?tableLeaves(csvCells(words,/\.tsv$/i.test(file.name)),true):linesOf(words)
  if(leaves[0]?.kind==='h1'&&plainInline(leaves[0].text)===title)leaves=leaves.slice(1)
  if(!leaves.length)return notice(say('This file is empty.'))
  text.root.focus()
  const last=text.now.get(text.order.at(-1))
  text.act(()=>{const key=last&&last.kind==='text'&&!last.text?last.key:text.add(text.order.at(-1)||'',{});return text.caret(key,0)})
  text.paste(leaves)
  notice(leaves.length===3000?say('The first 3,000 paragraphs are in the text now'):say('{1} is in the text now',file.name))
 }
 input.click()
}
function csvCells(words,tabs){
 words=words.replace(/^\ufeff/,'').replace(/\r\n?/g,'\n')
 const first=words.split('\n',1)[0],sign=tabs?'\t':[',',';','\t'].sort((a,b)=>first.split(b).length-first.split(a).length)[0],out=[];let row=[],cell='',quoted=false
 for(let i=0;i<words.length;i++){
  const c=words[i]
  if(quoted){if(c!=='"')cell+=c;else if(words[i+1]==='"'){cell+=c;i++}else quoted=false}
  else if(c==='"'&&!cell)quoted=true
  else if(c===sign){row.push(cell);cell=''}
  else if(c==='\n'){row.push(cell);out.push(row);row=[];cell=''}
  else cell+=c
 }
 if(cell||row.length){row.push(cell);out.push(row)}
 return out.filter(x=>x.some(y=>y.trim()))
}
function pickFiles(text,after){
 const input=make('input');input.type='file';input.multiple=true;input.onchange=()=>text.addFiles([...input.files],after);input.click()
}
function caretRect(text){
 const r=getSelection().getRangeAt(0);let box=[...r.getClientRects()].at(-1)
 if(!box||!box.height)box=text.body(text.held()?.b.key)?.getBoundingClientRect()
 return box
}
// float puts a box above everything, near a place in the text.
function float(text,box,at,above){
 (text.root.closest('dialog')||document.body).append(box)
 if(!at)return
 const w=box.offsetWidth,hgt=box.offsetHeight,room=innerHeight-at.bottom
 let top=above&&at.top-hgt-8>4||!above&&room<hgt+12&&at.top>hgt?at.top-hgt-8:at.bottom+6
 box.style.left=Math.max(8,Math.min(above?at.left+at.width/2-w/2:mirrored(text.root)?at.right-w:at.left,innerWidth-w-8))+'px';box.style.top=Math.max(4,Math.min(top,innerHeight-hgt-4))+'px'
}
// The buttons above selected words.
const textBar={box:null,
 close(){if(this.box?.contains(document.activeElement))return;this.box?.remove();this.box=null},
 look(text,h){
  if(this.box?.dataset.asks!==undefined)return
  if(!h||h.single||!text.may||textBar.down||matchMedia('(pointer:coarse)').matches)return this.close()
  this.show(text,h)
 },
 buttons(text){
  const out=[]
  const add=(label,face,run,keys)=>{const b=make('button','',face);b.type='button';b.title=label+(keys?' ('+keys+')':'');b.setAttribute('aria-label',label);b.onmousedown=e=>e.preventDefault();b.onclick=run;out.push(b);return b}
  const cmd=/Mac|iP/.test(navigator.platform)?'⌘':'Ctrl '
  add(say('Bold'),'B',()=>text.styled('**'),cmd+'B').dataset.face='bold';add(say('Italic'),'I',()=>text.styled('_'),cmd+'I').dataset.face='italic';add(say('Strikethrough'),'S',()=>text.styled('~~'),cmd+'Shift S').dataset.face='strike'
  add(say('Code'),'<>',()=>text.mark('`'),cmd+'E');add(say('Link'),say('Link'),()=>{const h=text.held();if(h&&!h.single)this.link(text,h)},cmd+'K')
  return out
 },
 show(text,h){
  const at=getSelection().getRangeAt(0).getBoundingClientRect()
  if(!this.box){
   this.box=make('div','bk-text-bar bk-float');this.box.setAttribute('role','toolbar');this.box.setAttribute('aria-label',say('Style'))
   this.box.append(...this.buttons(text))
   document.dispatchEvent(new CustomEvent('bk-text-bar',{detail:{text,bar:this.box}}))
  }
  float(text,this.box,at,true)
 },
 // link asks where the selected words lead.
 link(text,h){
  if(h.from.key!==h.to.key)return
  const node=getSelection().anchorNode,old=(node.nodeType===1?node:node.parentElement).closest('a[data-link]')
  if(old&&text.root.contains(old)){getSelection().selectAllChildren(old);h=text.held();const x=text.now.get(h.from.key).text,i=x.lastIndexOf('[',h.from.pos);h.from={...h.from,pos:i};h.to={...h.to,pos:x.indexOf(')',h.to.pos)+1}}
  h.words=getSelection().toString()
  const at=getSelection().getRangeAt(0).getBoundingClientRect()
  this.box?.remove()
  const box=this.box=make('form','bk-text-bar bk-float'),input=make('input'),ok=make('button','',old?say('Change'):say('Link'));box.dataset.asks=''
  input.type='text';input.inputMode='url';input.placeholder=say('Paste or type a link');input.setAttribute('aria-label',say('Link'));input.value=old?.getAttribute('href')||''
  const leave=()=>{box.remove();this.box=null}
  box.append(input,ok)
  if(old){const off=make('button','',say('Remove'));off.type='button';off.onclick=()=>{leave();text.root.focus();text.link('',h)};box.append(off)}
  box.onsubmit=e=>{e.preventDefault();e.stopPropagation();const url=input.value;leave();text.root.focus();if(url.trim())text.link(url,h);else text.quiet(()=>text.hold(h))}
  box.onkeydown=e=>{e.stopPropagation();if(e.key==='Escape'){e.preventDefault();leave();text.root.focus();text.quiet(()=>text.hold(h))}}
  box.addEventListener('focusout',e=>{if(!box.contains(e.relatedTarget))setTimeout(()=>{if(this.box===box&&!box.contains(document.activeElement))leave()},0)})
  float(text,box,at,true);input.focus()
 }}
// The handle beside a paragraph moves it, and opens what can be done with it.
const textHandle={el:null,
 at(text,key){
  if(!this.el){
   const el=this.el=make('button','bk-text-handle');el.type='button';el.setAttribute('aria-label',say('Move this paragraph, or open its menu'));el.setAttribute('aria-haspopup','menu')
   el.innerHTML='<svg viewBox="0 0 10 16" aria-hidden="true"><circle cx="3" cy="3" r="1.3"/><circle cx="7" cy="3" r="1.3"/><circle cx="3" cy="8" r="1.3"/><circle cx="7" cy="8" r="1.3"/><circle cx="3" cy="13" r="1.3"/><circle cx="7" cy="13" r="1.3"/></svg>'
   el.tabIndex=-1;el.onpointerdown=e=>this.hold(e);el.onclick=e=>{if(this.dragged){this.dragged=false;return}this.menu()}
  }
  this.text=text;this.key=key
  const b=text.body(key),line=b.getBoundingClientRect(),style=getComputedStyle(b),high=Math.min(line.height,parseFloat(style.lineHeight)||22)
  if(this.el.parentNode!==(text.root.closest('dialog')||document.body))(text.root.closest('dialog')||document.body).append(this.el)
  this.el.hidden=false
  const at=text.block(key).getBoundingClientRect()
  this.el.style.left=(mirrored(text.root)?at.right+2:at.left-26)+'px';this.el.style.top=line.top+high/2-12+'px'
 },
 hide(){if(this.el&&!this.pop&&!this.holding)this.el.hidden=true},
 hold(e){
  if(e.button)return
  const {text,key}=this,y=e.clientY,el=this.el;let line,before
  this.holding=true;this.dragged=false;el.setPointerCapture(e.pointerId)
  el.onpointermove=m=>{
   if(!line&&Math.abs(m.clientY-y)<5)return
   if(!line){line=make('div','bk-text-drop');document.body.append(line);text.block(key).dataset.moving='';this.dragged=true}
   const blocks=[...text.root.children],next=blocks.find(b=>{const r=b.getBoundingClientRect();return m.clientY<r.top+r.height/2}),r=text.root.getBoundingClientRect()
   before=next?.dataset.key||'';el.style.top=m.clientY-12+'px'
   line.style.left=r.left+'px';line.style.width=r.width+'px';line.style.top=(next?next.getBoundingClientRect().top-2:blocks.at(-1).getBoundingClientRect().bottom)+'px'
  }
  el.onpointerup=el.onpointercancel=m=>{
   el.onpointermove=el.onpointerup=el.onpointercancel=null;this.holding=false;line?.remove()
   const b=text.block(key);if(b)delete b.dataset.moving
   if(line&&m.type==='pointerup'&&text.now.has(key))text.moveTo(key,before)
   if(line)this.hide()
  }
 },
 menu(){
  const {text,key}=this,x=text.now.get(key);if(!x)return
  const pop=this.pop=make('div','bk-suggest bk-float bk-text-actions');pop.setAttribute('role','menu')
  const leave=()=>{pop.remove();this.pop=null;removeEventListener('pointerdown',out,true);this.hide()},out=e=>{if(!pop.contains(e.target))leave()}
  const add=(label,hint,run)=>{const b=make('button');b.type='button';b.setAttribute('role','menuitem');b.append(make('span','',label),make('small','',hint));b.onclick=()=>{leave();run()};pop.append(b)}
  if(!closedKinds.includes(x.kind))for(const [kind,[label,hint]] of Object.entries(kindNames))if(text.has(kind)&&!closedKinds.includes(kind)&&kind!==x.kind)add(label,hint===say('Plain words')?'':hint,()=>text.turn([key],kind))
  const rule=()=>pop.append(make('hr'))
  if(pop.children.length)rule()
  add(say('Move up'),'',()=>text.shift([key],-1));add(say('Move down'),'',()=>text.shift([key],1))
  add(say('Duplicate'),'',()=>text.act(()=>{const {key:_,...leaf}=x;const k=text.add(key,leaf);return closedKinds.includes(x.kind)?undefined:text.caret(k,leaf.text.length)}))
  document.dispatchEvent(new CustomEvent('bk-text-menu',{detail:{text,key,add}}))
  add(say('Copy link'),'',()=>navigator.clipboard?.writeText(location.origin+location.pathname+location.search+'#p-'+key).then(()=>notice(say('Link copied'))))
  rule();add('Delete','',()=>text.act(()=>{text.remove(key)}))
  pop.onkeydown=e=>{const list=all('button',pop),i=list.indexOf(document.activeElement);if(e.key==='Escape'){e.preventDefault();e.stopPropagation();leave();text.root.focus()}else if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();list.at((i+(e.key==='ArrowDown'?1:-1))%list.length).focus()}}
  addEventListener('pointerdown',out,true);float(text,pop,this.el.getBoundingClientRect());one('button',pop).focus({preventScroll:true})
 }}
const texts=new Map()
function openTexts(){
 for(const [root,text] of texts)if(!root.isConnected){text.sync();text.watcher.disconnect();texts.delete(root)}
 for(const root of all('[data-text]'))if(!texts.has(root))texts.set(root,new Text(root))
}
document.addEventListener('DOMContentLoaded',openTexts)
document.addEventListener('bk-refresh',openTexts)
document.addEventListener('bk-writer',e=>{for(const t of texts.values())if(t.about===e.detail.about)t.writer(e.detail)})
document.addEventListener('bk-news',e=>{
 const x=e.detail,lists=x.lists?.split(',')||[]
 for(const t of texts.values())if(x.start?x.rev>t.rev:x.more||lists.includes(t.list)&&x.rev>t.rev)t.sync(true)
})
document.addEventListener('selectionchange',()=>{for(const t of texts.values())if(t.ready&&t.may)t.selected()})
document.addEventListener('pointerdown',e=>{textBar.down=true;if(textMenu.box&&!textMenu.box.contains(e.target))textMenu.close()},true)
document.addEventListener('pointerup',()=>{textBar.down=false;setTimeout(()=>{for(const t of texts.values())if(t.ready&&t.may)t.selected()},0)},true)
document.addEventListener('pointermove',e=>{
 if(e.pointerType!=='mouse'||textHandle.holding||textHandle.pop||e.buttons)return
 if(textHandle.el?.contains(e.target))return
 for(const t of texts.values()){
  if(!t.may)continue
  const r=t.root.getBoundingClientRect()
  if(e.clientX<r.left-40||e.clientX>r.right+(mirrored(t.root)?40:0)||e.clientY<r.top||e.clientY>r.bottom)continue
  const over=[...document.elementsFromPoint(Math.max(r.left+4,Math.min(e.clientX,r.right-4)),e.clientY)].find(x=>x.classList?.contains('bk-block')&&x.parentNode===t.root)
  if(over)return textHandle.at(t,over.dataset.key)
 }
 textHandle.hide()
},{passive:true})
document.addEventListener('scroll',e=>{if(textMenu.box?.contains(e.target))return;textHandle.hide();textMenu.follow();if(textBar.box&&textBar.box.dataset.asks===undefined)for(const y of texts.values()){const t=y.cell||y,h=t.held();if(h&&!h.single)textBar.show(t,h)}},{capture:true,passive:true})
// Without a stream the page asks now and then.
setInterval(()=>{if(!document.hidden&&!streaming)for(const t of texts.values())if(t.ready&&!t.retry)t.sync(true)},4000)
document.addEventListener('visibilitychange',()=>{for(const t of texts.values())if(t.ready){if(document.hidden){if(t.may)t.sync()}else t.sync(true)}})
window.addEventListener('beforeunload',e=>{
 for(const t of texts.values()){
  if(!t.ready||!t.may)continue
  const steps=t.steps()
  if(!steps.length)continue
  // A small change still arrives while the page goes away.
  const body=JSON.stringify({about:t.about,steps})
  if(t.retry||t.stopped||body.length>60000)e.preventDefault()
  else fetch(service('/api/texts'),{method:'POST',keepalive:true,headers:{'Content-Type':'application/json'},body}).catch(()=>{})
 }
})

// The title above a text is saved while somebody types. Enter goes on into the text.
const titles=new WeakMap()
function saveTitle(field){
 const x=titles.get(field)||{};titles.set(field,x);clearTimeout(x.timer)
 x.timer=setTimeout(()=>x.now=(x.now||Promise.resolve()).then(async()=>{
  const [route,id]=field.dataset.title.split('/'),url=service('/api/'+route+'/'+id),value=field.value.trim()
  if(!value||value===field.dataset.saved)return
  for(let i=0;i<4;i++){
   try{
    const old=await(await fetch(url)).json(),version=Object.keys(old).find(k=>k.endsWith('_version'))
    const r=await fetch(url,{method:'PATCH',headers:{'Content-Type':'application/json'},body:JSON.stringify({[version]:old[version],[field.name]:value})})
    if(r.ok){field.dataset.saved=value;return}
    if(r.status!==409)return notice((await r.text()).trim())
   }catch{await new Promise(done=>setTimeout(done,1500))}
  }
  notice(say('The title is not saved yet'))
 }),500)
}
const fitTitle=field=>{field.style.height='auto';field.style.height=field.scrollHeight+'px'}
document.addEventListener('input',e=>{if(e.target.matches?.('textarea[data-title]')){if(/\n/.test(e.target.value))e.target.value=e.target.value.replace(/\s*\n\s*/g,' ');fitTitle(e.target);saveTitle(e.target)}})
document.addEventListener('keydown',e=>{
 if(!e.target.matches?.('textarea[data-title]')||e.isComposing)return
 if(e.key==='Enter'||e.key==='ArrowDown'&&e.target.selectionStart===e.target.value.length){const t=[...texts.values()].find(t=>t.about===e.target.dataset.title);e.preventDefault();if(t?.ready&&t.may)t.focus()}
})
document.addEventListener('focusin',e=>{if(e.target.matches?.('textarea[data-title]')&&e.target.value==='Untitled')e.target.select()})
document.addEventListener('bk-news',async e=>{
 for(const field of all('textarea[data-title]')){
  const [route,id]=field.dataset.title.split('/')
  if(document.activeElement===field||!e.detail.lists?.split(',').includes(route))continue
  try{const x=await(await fetch(service('/api/'+route+'/'+id))).json(),value=x[field.name];if(value&&document.activeElement!==field&&value!==field.value){field.value=field.dataset.saved=value;fitTitle(field)}}catch{/* The next news brings it. */}
 }
})
const fitTitles=()=>all('textarea[data-title]').forEach(fitTitle)
document.addEventListener('DOMContentLoaded',fitTitles);window.addEventListener('resize',fitTitles)

// Comments on a passage. The page lists them, each marked data-passage with the
// paragraph, and here they get a sign in the text.
function paintComments(){
 for(const t of texts.values()){
  if(!t.root.dataset.comments)continue
  const by={},ranges=[]
  for(const x of all('[data-passage]:not([data-settled])')){(by[x.dataset.passage]??=[]).push(x)}
  t.quiet(()=>{
   for(const el of t.root.children){
    const list=by[el.dataset.key]
    if(list)el.dataset.remarks=list.length;else delete el.dataset.remarks
    for(const x of list||[]){const r=quoted(el,x.dataset.quote);if(r)ranges.push(r)}
   }
  })
  if(window.Highlight&&CSS.highlights)CSS.highlights.set('bk-remark',new Highlight(...ranges))
 }
}
// quoted finds the words of a comment in a paragraph.
function quoted(el,words){
 const body=one('.bk-body',el);words=words?.replace(/…$/,'').trim();if(!body||!words)return null
 const nodes=[],walk=document.createTreeWalker(body,NodeFilter.SHOW_TEXT);let text=''
 while(walk.nextNode()){nodes.push([text.length,walk.currentNode]);text+=walk.currentNode.data}
 // The quote has single spaces, the text may not.
 let at=text.indexOf(words),end=at+words.length
 if(at<0){const m=new RegExp(words.split(/\s+/).map(w=>w.replace(/[.*+?^${}()|[\]\\]/g,'\\$&')).join('\\s+')).exec(text);if(!m)return null;at=m.index;end=at+m[0].length}
 const place=pos=>{const [from,node]=nodes.findLast(([from])=>from<=pos);return [node,Math.min(pos-from,node.length)]},r=document.createRange()
 r.setStart(...place(at));r.setEnd(...place(end));return r
}
document.addEventListener('bk-refresh',paintComments);document.addEventListener('bk-text',paintComments)
document.addEventListener('focusout',()=>setTimeout(paintComments,50))
function remark(text,key,quote){
 const at=(getSelection().rangeCount&&!getSelection().isCollapsed?getSelection().getRangeAt(0):text.block(key)).getBoundingClientRect()
 textBar.box?.remove();textBar.box=null
 const form=make('form','bk-remark bk-float'),said=make('p','',quote?'“'+quote+'”':say('About this paragraph')),field=make('textarea'),row=make('footer'),no=make('button','',say('Cancel')),ok=make('button','primary',say('Comment'))
 field.name='text';field.rows=3;field.maxLength=4000;field.required=true;field.dataset.mentions=text.about;field.placeholder=say('Ask or suggest something. Type @ to name a colleague.');field.setAttribute('aria-label',say('Comment'))
 const area=make('div','writing');area.append(field);no.type='button';no.onclick=()=>form.remove();row.append(no,ok);form.append(said,area,row)
 // Other words for the whole paragraph, which somebody who writes can take over.
 const was=text.now.get(key);let words=null
 if(text.root.dataset.suggests&&was?.text&&!closedKinds.includes(was.kind)&&was.kind!=='table'){
  const other=make('button','bk-other',say('Suggest other words'));other.type='button'
  other.onclick=()=>{
   words=make('textarea');words.name='proposal';words.rows=Math.min(9,2+Math.ceil(was.text.length/42));words.maxLength=10000;words.value=was.text;words.setAttribute('aria-label',say('What the paragraph should say'))
   said.textContent=say('What the paragraph should say');said.after(words);field.required=false;field.rows=1;field.placeholder=say('Why? You can leave this empty.');ok.textContent=say('Suggest');other.remove();words.focus()
   const at=was.text.indexOf(quote);if(quote&&at>=0)words.setSelectionRange(at,at+quote.length)
  }
  row.prepend(other)
 }
 form.onsubmit=async e=>{
  e.preventDefault();e.stopPropagation();ok.disabled=true
  await text.sync()
  try{
   const r=await fetch(service('/api/discussions'),{method:'POST',headers:{Accept:'application/json'},body:new URLSearchParams({do:'post',about:text.about,passage:key,quote,text:field.value,...words?{was:was.text,proposal:words.value}:{}})})
   if(!r.ok)throw Error((await r.text()).trim());form.remove();await refresh(true);notice(words?say('Suggestion added'):say('Comment added'))
  }catch(error){ok.disabled=false;notice(error.message)}
 }
 form.onkeydown=e=>{if(e.key==='Escape'&&!suggest.box){e.stopPropagation();form.remove();text.root.focus()}}
 float(text,form,at);field.focus({preventScroll:true})
}
document.addEventListener('bk-text-bar',e=>{
 const {text,bar}=e.detail;if(!(text.owner||text).root.dataset.comments)return
 const b=make('button','',say('Comment'));b.type='button';b.onmousedown=x=>x.preventDefault()
 b.onclick=()=>{const h=text.held();if(h&&text.owner)return remark(text.owner,text.key,getSelection().toString().trim().slice(0,190));if(h)remark(text,h.from.key,(h.from.key===h.to.key?getSelection().toString():text.body(h.from.key).textContent).trim().slice(0,190))}
 bar.append(b)
})
// Whoever only reads gets one button at the words they select.
const readerBar={box:null,
 close(){this.box?.remove();this.box=null},
 look(){
  if(this.pressed)return
  const s=getSelection(),range=s.rangeCount&&!s.isCollapsed&&s.getRangeAt(0),text=range&&[...texts.values()].find(t=>t.ready&&!t.may&&t.root.dataset.comments&&!t.root.hasAttribute('data-fixed')&&t.root.contains(range.startContainer))
  const key=text&&text.keyAt(range.startContainer),words=text&&s.toString().trim()
  this.close();if(!key||!words||textBar.down)return
  const b=make('button','',say('Comment'));b.type='button';b.onmousedown=e=>e.preventDefault();b.onpointerdown=()=>{this.pressed=true}
  b.onclick=()=>{this.pressed=false;this.close();remark(text,key,(key===text.keyAt(range.endContainer)?words:text.body(key).textContent).trim().slice(0,190))}
  this.box=make('div','bk-text-bar bk-float');this.box.setAttribute('role','toolbar');this.box.setAttribute('aria-label',say('Comment'));this.box.append(b)
  float(text,this.box,range.getBoundingClientRect(),true)
 }}
document.addEventListener('pointercancel',()=>{textBar.down=readerBar.pressed=false;readerBar.look()});document.addEventListener('pointerdown',e=>{if(!readerBar.box?.contains(e.target))readerBar.pressed=false},true);document.addEventListener('selectionchange',()=>readerBar.look());document.addEventListener('pointerup',()=>setTimeout(()=>readerBar.look(),0))
document.addEventListener('bk-text-menu',e=>{const {text,key,add}=e.detail;if(text.root.dataset.comments)add(say('Comment'),'',()=>remark(text,key,''))})
// A comment leads to its words, and the words lead to their comments.
document.addEventListener('click',e=>{
 const bring=e.target.closest('[data-bring-text]'),into=bring&&[...texts.values()].find(x=>x.about===bring.dataset.bringText)
 if(into?.may){bring.closest('[popover]')?.hidePopover();return bringText(into)}
 const go=e.target.closest('[data-to-passage]')
 if(go){
  const el=document.getElementById('p-'+go.dataset.toPassage);if(!el)return
  e.preventDefault();el.scrollIntoView({block:'center',behavior:'smooth'});el.dataset.lit='';setTimeout(()=>delete el.dataset.lit,1600);return
 }
 const b=e.target.closest?.('.bk-block[data-remarks]')
 if(b&&(mirrored(b)?e.clientX<b.getBoundingClientRect().left+4:e.clientX>b.getBoundingClientRect().right-4)){const x=one('[data-passage="'+b.dataset.key+'"]:not([data-settled])');x?.scrollIntoView({block:'center',behavior:'smooth'});if(x){x.dataset.lit='';setTimeout(()=>delete x.dataset.lit,1600)}}
})
// On a phone the buttons stand above the keyboard, as there are no other keys.
const textKeys={box:null,
 show(text){
  if(!text.may||!matchMedia('(pointer:coarse)').matches)return
  this.text=text;this.box?.remove()
  const box=this.box=make('div','bk-text-keys');box.setAttribute('role','toolbar');box.setAttribute('aria-label',say('Writing'))
  const add=(label,face,run,more)=>{const b=make('button','',face);b.type='button';b.tabIndex=-1;b.setAttribute('aria-label',label);b.onmousedown=e=>e.preventDefault();b.onclick=()=>{const x=text.cell||text,h=x.held();if(h)run(h,x)};Object.assign(b.dataset,more);box.append(b)}
  const turn=kind=>(h,x)=>x.turn(x.chosen(h),kind)
  add(say('Kind of paragraph'),'＋',(h,x)=>x===text&&textMenu.show(text,{sign:'/',text:'',key:h.a.key,from:h.a.pos,typed:0},textMenu.kinds(text,'')))
  add(say('Bold'),'B',(h,x)=>x.styled('**'),{face:'bold'});add(say('Italic'),'I',(h,x)=>x.styled('_'),{face:'italic'})
  if(text.has('h2'))add(say('Heading'),'H',turn('h2'));if(text.has('bullet'))add(say('Bulleted list'),'•',turn('bullet'));if(text.has('check'))add(say('Checklist'),'☐',turn('check'))
  add(say('Less far in'),'⇤',(h,x)=>x.deepen(-1));add(say('Further in'),'⇥',(h,x)=>x.deepen(1))
  add(say('Mention a colleague'),'@',(h,x)=>{x.write('@');textMenu.look(x)})
  if(text.root.dataset.comments)add(say('Comment'),say('Comment'),(h,x)=>remark(text,x===text?h.from.key:x.key,(h.single?'':getSelection().toString()).trim().slice(0,190)))
  if(text.root.dataset.write)add(say('Write with the assistant'),'✦',(h,x)=>x===text&&writeInText(text))
  add(say('Undo'),'↶',()=>text.undo(text.past,text.future))
  document.body.append(box);this.place()
 },
 place(){const v=window.visualViewport;if(this.box&&v)this.box.style.top=v.offsetTop+v.height-this.box.offsetHeight+'px'},
 hide(){this.box?.remove();this.box=null}
}
for(const type of ['resize','scroll'])window.visualViewport?.addEventListener(type,()=>textKeys.place())
document.addEventListener('focusin',e=>{const t=[...texts.values()].find(t=>t.root===e.target||t.cellAt(e.target));if(t)textKeys.show(t);else if(!textKeys.box?.contains(e.target))textKeys.hide()})
document.addEventListener('focusout',()=>setTimeout(()=>{if(!textKeys.text?.root.contains(document.activeElement))textKeys.hide()},100))

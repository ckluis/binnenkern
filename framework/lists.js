// A button with data-either opens the choices for a filter beside the one it
// belongs to, of which one is enough. The usual button opens them for a filter
// that has to hold as well.
document.addEventListener('click',e=>{
 const button=e.target.closest('button[popovertarget]'),box=button&&document.getElementById(button.getAttribute('popovertarget'))
 if(!box)return
 for(const input of all('input[name=either]',box))input.value=button.dataset.either??''
 if(one('input[name=either]',box))box.toggleAttribute('data-joins',button.hasAttribute('data-either'))
},true)
// Columns get another width at the edge of their head, with a pointer or with
// the arrow keys. The browser keeps it for each table with data-widths, by the
// name of the column. Two clicks on the edge give the usual width back.
;(()=>{
 const least=60,most=900,sheet=new CSSStyleSheet()
 document.adoptedStyleSheets=[...document.adoptedStyleSheets,sheet]
 const keyOf=table=>'bk-widths:'+table.dataset.widths
 function kept(table){
  try{const x=JSON.parse(localStorage.getItem(keyOf(table)));return x&&typeof x==='object'?x:{}}catch{return{}}
 }
 const heads=table=>[...(table.tHead?.rows[0]?.cells||[])]
 const limit=n=>Math.round(Math.min(most,Math.max(least,n)))
 let held=null
 function show(){
  const rules=[]
  for(const table of all('table[data-widths]')){
   const widths=held?.table===table?{...kept(table),[held.name]:held.width}:kept(table),name=CSS.escape(table.dataset.widths)
   heads(table).forEach((head,i)=>{
    const n=widths[head.dataset.name]
    if(Number.isFinite(n))rules.push('table[data-widths="'+name+'"]>*>tr:not(.grouphead)>:nth-child('+(i+1)+'){box-sizing:border-box;width:'+limit(n)+'px;min-width:'+limit(n)+'px;max-width:'+limit(n)+'px;overflow:hidden;text-overflow:ellipsis}')
   })
  }
  const text=rules.length?'@media (min-width:641px){'+rules.join('\n')+'}':''
  if(sheet.text!==text){sheet.text=text;sheet.replaceSync(text)}
 }
 function edges(){
  for(const table of all('table[data-widths]'))for(const head of heads(table)){
   if(!head.dataset.name||one(':scope>[data-edge]',head))continue
   const edge=document.createElement('span')
   edge.dataset.edge='';edge.tabIndex=0;edge.setAttribute('role','separator');edge.setAttribute('aria-orientation','vertical')
   edge.setAttribute('aria-label',say('Width of {1}',head.dataset.label||head.textContent.trim()))
   edge.setAttribute('aria-valuenow',Math.round(head.getBoundingClientRect().width));edge.title=say('Drag to change the width. Two clicks give the usual one.')
   head.append(edge)
  }
  show()
 }
 function keep(table,name,width){
  const next=kept(table)
  if(width===null)delete next[name]
  else next[name]=limit(width)
  try{
   if(Object.keys(next).length)localStorage.setItem(keyOf(table),JSON.stringify(next))
   else localStorage.removeItem(keyOf(table))
  }catch{/* Without storage the width lasts as long as the page. */}
 }
 const about=target=>{
  const edge=target.closest?.('[data-edge]'),head=edge?.closest('th')
  return edge&&{edge,head,table:head.closest('table'),name:head.dataset.name}
 }
 document.addEventListener('pointerdown',e=>{
  const x=e.button===0&&about(e.target)
  if(!x)return
  e.preventDefault();e.stopPropagation()
  held={...x,from:e.clientX,was:x.head.getBoundingClientRect().width}
  held.width=held.was
  x.edge.setPointerCapture(e.pointerId);x.edge.toggleAttribute('data-held',true)
 },true)
 document.addEventListener('pointermove',e=>{
  if(!held)return
  held.moved=held.moved||Math.abs(e.clientX-held.from)>2
  if(held.moved){held.width=limit(held.was+(e.clientX-held.from)*(mirrored(held.table)?-1:1));show()}
 })
 function done(e){
  if(!held)return
  const x=held
  held=null
  x.edge.removeAttribute('data-held')
  if(x.moved&&e.type==='pointerup')keep(x.table,x.name,x.width)
  show();x.edge.setAttribute('aria-valuenow',Math.round(x.head.getBoundingClientRect().width))
 }
 document.addEventListener('pointerup',done);document.addEventListener('pointercancel',done)
 document.addEventListener('dblclick',e=>{const x=about(e.target);if(x){e.preventDefault();keep(x.table,x.name,null);show()}})
 // The head sorts with a click, and its edge does not.
 document.addEventListener('click',e=>{if(about(e.target)){e.preventDefault();e.stopPropagation()}},true)
 document.addEventListener('keydown',e=>{
  const x=about(e.target)
  if(!x||!['ArrowLeft','ArrowRight','Escape','Home'].includes(e.key))return
  e.preventDefault();e.stopPropagation()
  if(e.key==='ArrowLeft'||e.key==='ArrowRight')keep(x.table,x.name,x.head.getBoundingClientRect().width+(keyAlong(e,x.table)==='ArrowRight'?1:-1)*(e.shiftKey?50:10))
  else keep(x.table,x.name,null)
  show();x.edge.setAttribute('aria-valuenow',Math.round(x.head.getBoundingClientRect().width))
 },true)
 edges()
 // A page that renews itself brings new tables.
 new MutationObserver(edges).observe(document.documentElement,{childList:true,subtree:true})
})()

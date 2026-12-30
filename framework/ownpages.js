// Arrange a page. While somebody arranges it, every part of the page stands in
// an element marked data-arrange-part. Parts go elsewhere with the mouse, or
// with the buttons in them. Nothing changes for good before Save.
;(()=>{
 const bar=()=>one('[data-arrange]')
 const form=()=>one('[data-arrange] form[data-arrange-save]')
 const box=()=>one('[data-parts]')
 const columns=()=>all('[data-column]',box())
 const parts=(root=box())=>all('[data-arrange-part]',root)
 const nameOf=part=>one('[data-arrange-title]',part)?.textContent.trim()||''
 let held=null,start='',gone=[]
 function layoutOf(){
  const out={}
  for(const c of columns())out[c.dataset.column]=parts(c).map(p=>({part:p.dataset.arrangePart,...p.hasAttribute('data-off')&&{off:true},...p.dataset.card&&{card:JSON.parse(p.dataset.card)}}))
  return JSON.stringify({columns:out})
 }
 // The first part cannot go up and the last cannot go down.
 function settle(){
  if(!bar()||!box())return
  const several=columns().length>1
  for(const c of columns()){
   const list=parts(c)
   c.toggleAttribute('data-bare',!list.length)
   list.forEach((p,i)=>{
    const up=one('[data-arrange-move="up"]',p),down=one('[data-arrange-move="down"]',p),over=one('[data-arrange-move="over"]',p)
    if(up)up.disabled=!i
    if(down)down.disabled=i===list.length-1
    if(over)over.hidden=!several
   })
  }
 }
 function changed(){
  settle()
  const f=form(),now=layoutOf()
  f.elements.placed.value=now
  const differs=now!==start
  f.toggleAttribute('data-dirty',differs)
  one('[data-arrange-done]',f).disabled=!differs
 }
 function tell(text){const said=one('[data-arrange-said]',bar());if(said)said.textContent=text}
 function place(part){
  const list=parts(part.closest('[data-column]'))
  tell(nameOf(part)+': '+(list.indexOf(part)+1)+' / '+list.length)
 }
 function move(button,part){
  const list=parts(part.closest('[data-column]')),i=list.indexOf(part),to=button.dataset.arrangeMove
  if(to==='up')list[i-1]?.before(part)
  else if(to==='down')list[i+1]?.after(part)
  else{
   const all=columns(),next=all[(all.indexOf(part.closest('[data-column]'))+1)%all.length]
   next.append(part)
  }
  changed();place(part)
  ;(button.disabled?all('[data-arrange-move]',part).find(b=>!b.disabled&&!b.hidden):button)?.focus()
  part.scrollIntoView({block:'nearest'})
 }
 function off(part){
  const hidden=part.toggleAttribute('data-off'),button=one('[data-arrange-off]',part)
  button.setAttribute('aria-pressed',String(hidden))
  changed();tell(nameOf(part)+': '+(hidden?say('Hidden'):say('Shown')))
 }
 function drop(part){
  const column=part.closest('[data-column]'),at=parts(column).indexOf(part),id=part.dataset.arrangePart
  const next=parts(column)[at+1]||parts(column)[at-1]
  part.remove();gone.push(id);changed()
  notice(say('Card removed'),()=>{
   gone=gone.filter(x=>x!==id)
   const now=parts(column)[at]
   now?now.before(part):column.append(part)
   changed()
  })
  one('button:not(:disabled)',next||bar())?.focus()
 }
 async function draw(card){
  const f=form(),body=new URLSearchParams({page:f.elements.page.value,card:JSON.stringify(card)})
  const response=await fetch(f.action+'/card',{method:'POST',body,headers:{Accept:'text/html'}})
  if(!response.ok)throw Error(await refusal(response))
  return one('[data-arrange-part]',new DOMParser().parseFromString(await response.text(),'text/html'))
 }
 async function add(card,by,old){
  if(by.disabled)return
  by.disabled=true
  const box=by.closest('[popover]'),problem=box&&one('[data-arrange-problem]',box)
  if(problem)problem.textContent=''
  try{
   const part=await draw(card)
   if(!part)return
   // The menu that it was chosen from goes too, because the card may lie below it.
   for(let open=box;open;open=one('[popover]:popover-open [popovertarget="'+open.id+'"]')?.closest('[popover]'))open.hidePopover()
   if(old){
    gone.push(old.dataset.arrangePart);old.replaceWith(part)
   }else{
    const last=columns().at(-1),first=columns().find(c=>c.dataset.column==='main')||columns()[0]
    ;(card.kind==='list'&&card.link||card.kind==='report'?first:last).prepend(part)
    // What always stands on top of a column stays there.
    const c=part.closest('[data-column]'),other=parts(c)[1]
    if(other)other.before(part);else c.append(part)
   }
   for(const input of all('input,textarea',box||document.createElement('i'))){if(input.type==='checkbox')input.checked=false;else input.value=''}
   changed();place(part)
   part.scrollIntoView({block:'center'});one('button:not(:disabled)',part)?.focus()
  }catch(error){problem?problem.textContent=error.message:notice(error.message)}
  finally{by.disabled=false}
 }
 let editing=null
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('button')
  if(!button||!bar())return
  const part=button.closest('[data-arrange-part]')
  if(part&&button.matches('[data-arrange-move]'))move(button,part)
  else if(part&&button.matches('[data-arrange-off]'))off(part)
  else if(part&&button.matches('[data-arrange-drop]'))drop(part)
  else if(part&&button.matches('[data-arrange-text]')){
   const note=JSON.parse(part.dataset.note),pop=one('[data-arrange-note]',bar())
   editing=part;pop.showPopover()
   one('[data-arrange-name]',pop).value=note.name||'';one('textarea',pop).value=note.text||'';one('textarea',pop).focus()
  }else if(button.matches('[data-arrange-add]')){
   const pop=button.closest('[popover]'),kind=button.dataset.arrangeAdd
   if(kind==='fields')add({kind,name:one('[data-arrange-name]',pop).value,fields:all('input[type=checkbox]:checked',pop).map(x=>x.value)},button)
   else if(kind==='text')add({kind,name:one('[data-arrange-name]',pop).value,text:one('textarea',pop).value},button,editing?.isConnected?editing:null)
   else add(JSON.parse(kind),button)
  }
 })
 document.addEventListener('toggle',e=>{
  if(!e.target.matches?.('[data-arrange-note]')||e.newState!=='closed')return
  if(editing)for(const input of all('input,textarea',e.target))input.value=''
  editing=null
 },true)
 document.addEventListener('submit',e=>{
  if(!e.target.matches?.('[data-arrange-save]'))return
  for(const old of all('input[name=gone]',e.target))old.remove()
  for(const id of gone){const input=document.createElement('input');input.type='hidden';input.name='gone';input.value=id;e.target.append(input)}
 },true)
 // Whoever chooses these leaves on purpose. When that is refused, the page warns
 // again a little later.
 let leaving=0
 document.addEventListener('click',e=>{
  // With one of these keys the link opens elsewhere, and this page stays.
  if(e.button||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey)return
  if(e.target.closest?.('[data-arrange] [data-arrange-leave]'))leaving=Date.now()
 })
 document.addEventListener('dragstart',e=>{
  const part=bar()&&e.target.closest?.('[data-arrange-part]')
  if(!part)return
  // While it moves, news from the server waits.
  form().setAttribute('data-dirty','')
  held=part;e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',nameOf(part))
  setTimeout(()=>{part.setAttribute('data-held','');box().setAttribute('data-moving','')})
 })
 document.addEventListener('dragover',e=>{
  const column=held&&e.target.closest?.('[data-column]')
  if(!column||!box().contains(column))return
  e.preventDefault();e.dataTransfer.dropEffect='move'
  const over=e.target.closest('[data-arrange-part]')
  if(over===held)return
  if(!over){if(!column.contains(held))column.append(held);return}
  const r=over.getBoundingClientRect()
  e.clientY<r.top+r.height/2?over.before(held):over.after(held)
 })
 document.addEventListener('drop',e=>{if(held)e.preventDefault()})
 document.addEventListener('dragend',()=>{
  if(!held)return
  held.removeAttribute('data-held');box().removeAttribute('data-moving');changed();place(held);held=null
 })
 function begin(){
  if(!bar()||!box()||form().hasAttribute('data-dirty'))return
  gone=[];settle();start=layoutOf()
  one('[data-arrange-done]',form()).disabled=true
 }
 document.addEventListener('DOMContentLoaded',begin)
 document.addEventListener('bk-refresh',begin)
 addEventListener('beforeunload',e=>{if(form()?.hasAttribute('data-dirty')&&Date.now()-leaving>5000)e.preventDefault()})
})()

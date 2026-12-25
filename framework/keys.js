// One letter changes the row at hand, or all picked rows: S for the step, P for
// the priority. An element with data-keys names the letters for the records in
// it. The same choices are in the command menu, and dragging rows to a group or
// a lane with data-put does the same with a pointer.
const keysAt=el=>{
 const box=el?.closest?.('[data-keys]:not([data-keys=""])')
 try{return box&&JSON.parse(box.dataset.keys)}catch{return null}
}
const numberOf=row=>Number(row.dataset.for?.split('/')[1]||row.dataset.key?.split('/').at(-1))
// What a letter is about: the record in the side panel, the picked rows, the
// row the keys are on, or the record of this page.
function subjects(row=place.row?.isConnected?place.row:null){
 const own=root=>{
  const box=one('[data-keys][data-for]:not([data-keys=""])',root),known=box&&keysAt(box)
  return known&&{...known,ids:[numberOf(box)]}
 }
 if(dialog?.open)return own(dialog)
 const at=row&&keysAt(row),root=(row||one('[data-keys]:not([data-keys=""])'))?.closest('[data-collection]')
 const chosen=root?picked(root).map(b=>Number(b.value.split(':')[0])):[]
 const known=at||chosen.length&&keysAt(one('[data-keys]:not([data-keys=""])',root)||root)
 if(!known)return own(document)
 const id=row&&numberOf(row)
 if(chosen.length)return{...known,ids:chosen}
 return id>0?{...known,ids:[id]}:null
}
// Rows that get a value. An answer names those that could not take it, and what
// the others had can come back.
// Also and back are what else changes with it, now and when somebody undoes it.
async function putInto(route,field,rows,value,label,quiet,also={},back={}){
 if(busy)return
 busy=true
 try{
  const response=await fetch(service('/api/'+route+'/each'),{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify({rows:rows.map(x=>({id:x.id,version:x.version})),values:{[field]:value,...also}})})
  if(!response.ok)throw Error(await refusal(response))
  const run=await response.json()
  if(dialog?.open&&stack.length){
   const top=dialog.scrollTop
   await show(stack.at(-1),false)
   dialog.scrollTop=top
  }
  await refresh(true)
  if(run.failed.length)return rows.length===1?notice(run.failed[0].reason):outcome(run)
  if(quiet)return
  const done=new Set(run.done.map(x=>x.id)),n=run.done.length
  notice(n===1?label:label+' · '+say('{1} records',n),()=>takeBack(route,field,rows.filter(x=>done.has(x.id)),back))
 }catch(error){notice(error.message)}
 finally{busy=false}
}
async function choices(route,field,ids,q=''){
 const response=await fetch(service('/query/choices'),{method:'POST',body:new URLSearchParams({resource:route,field,rows:ids.join(','),q})})
 if(!response.ok)throw Error(await refusal(response))
 return response.json()
}
async function takeBack(route,field,rows,back={}){
 try{
  const now=new Map((await choices(route,field,rows.map(x=>x.id))).rows.map(x=>[x.id,x.version])),by=new Map()
  for(const x of rows){
   const key=JSON.stringify([x.in,x.was??null])
   by.set(key,[...by.get(key)||[],{id:x.id,version:now.get(x.id)}])
  }
  for(const [key,list] of by){
   const [name,was]=JSON.parse(key)
   await putInto(route,name,list,was,'',true,back)
  }
  notice(say('Undone'))
 }catch(error){notice(error.message)}
}
async function pickFor(about,key){
 let found
 try{found=await choices(about.route,key.field,about.ids)}catch(error){return notice(error.message)}
 const popup=document.createElement('dialog'),back=document.activeElement
 popup.className='bk-commands bk-choices'
 popup.setAttribute('aria-label',found.label)
 const several=found.kind==='several',typed=found.kind==='date'||found.kind==='number'
 const about1=document.createElement('p'),search=document.createElement('input'),list=document.createElement('div'),foot=document.createElement('footer')
 about1.textContent=found.label+' · '+(found.rows.length>1?say('{1} records',found.rows.length):found.noun+' '+found.rows[0].id)
 search.type=typed?found.kind:'search';search.placeholder=typed?'':say('Type to find…');search.autocomplete='off'
 if(found.kind==='number')search.step='any'
 search.setAttribute('role','combobox');search.setAttribute('aria-expanded','true');search.setAttribute('aria-controls','bk-choices');search.setAttribute('aria-label',found.label)
 list.id='bk-choices';list.className='bk-options';list.setAttribute('role','listbox')
 if(several)list.setAttribute('aria-multiselectable','true')
 for(const text of several?[say('Space chooses'),say('↵ saves'),say('esc closes')]:[say('↑↓ to move'),say('↵ to choose'),say('esc closes')]){const s=document.createElement('span');s.textContent=text;foot.append(s)}
 const save=document.createElement('button')
 save.type='button';save.textContent=say('Save');save.className='bk-save'
 if(several)foot.append(save)
 popup.append(about1,search,list,foot);document.body.append(popup)
 let shown=[],cursor=0,seen=new Map(),turn=0
 const total=found.rows.length,want=new Map()
 const state=c=>want.has(c.value)?(want.get(c.value)?total:0):c.on
 function move(i){
  cursor=Math.max(0,Math.min(i,shown.length-1))
  shown.forEach((x,j)=>{x.el.toggleAttribute('data-current',j===cursor);if(!several)x.el.setAttribute('aria-selected',String(j===cursor))})
  const now=shown[cursor]?.el
  if(now){search.setAttribute('aria-activedescendant',now.id);now.scrollIntoView({block:'nearest'})}else search.removeAttribute('aria-activedescendant')
 }
 function mark(x){
  const on=state(x.choice)
  x.el.dataset.on=on===0?'no':on===total?'yes':'some'
  if(several)x.el.setAttribute('aria-selected',String(on===total))
 }
 function toggle(x){
  want.set(x.choice.value,state(x.choice)!==total)
  mark(x)
 }
 function draw(){
  const words=typed?[]:plainWords(search.value)
  list.replaceChildren();shown=[]
  for(const c of found.choices){
   seen.set(c.value,c)
   if(!words.every(w=>plainWords(c.label+' '+c.hint).join(' ').includes(w)))continue
   const b=document.createElement('button'),name=document.createElement('span'),x={choice:c,el:b}
   b.type='button';b.id='bk-choice-'+shown.length;b.tabIndex=-1;b.setAttribute('role','option');name.textContent=c.label;b.append(name)
   if(c.hint){const hint=document.createElement('small');hint.textContent=c.hint;b.append(hint)}
   b.onclick=()=>{if(several){toggle(x);search.focus()}else take(c.value,c.label)}
   mark(x);list.append(b);shown.push(x)
  }
  if(!shown.length&&!typed)list.textContent=say('No matches')
  // The value that they have now is where the keys start.
  const at=search.value?0:shown.findIndex(x=>x.el.dataset.on==='yes')
  move(typed&&search.value?-1:Math.max(0,at))
  if(typed&&search.value){cursor=-1;shown.forEach(x=>x.el.removeAttribute('data-current'))}
 }
 const close=()=>popup.close()
 popup.onclose=()=>{popup.remove();if(back?.isConnected&&!dialog?.open)back.focus({preventScroll:true})}
 popup.onclick=e=>{if(e.target===popup)close()}
 function take(value,label){
  close()
  const card=found.kind==='date'&&found.rows.length===1&&one('[data-put-also][data-key="'+found.rows[0].id+'"]')
  putInto(found.route,found.field,found.rows,value,found.label+': '+label,false,...card?lasting(card,value):[])
 }
 function finish(){
  const add=[],remove=[]
  for(const [id,on] of want)if(on?seen.get(id).on<total:seen.get(id).on>0)(on?add:remove).push(id)
  close()
  if(add.length||remove.length)putInto(found.route,found.field,found.rows,{add,remove},say('{1} changed',found.label))
 }
 save.onclick=finish
 search.oninput=()=>{
  draw()
  // A long list is on the server.
  if(!found.more&&!found.long||typed)return
  found.long=true
  const mine=++turn
  setTimeout(async()=>{
   if(mine!==turn||!popup.open)return
   try{const next=await choices(about.route,key.field,about.ids,search.value.trim());if(mine===turn&&popup.open){found.choices=next.choices;draw()}}catch{/* What is shown stays. */}
  },120)
 }
 popup.onkeydown=e=>{
  e.stopPropagation()
  if(e.isComposing)return
  if((e.key==='ArrowDown'||e.key==='ArrowUp')&&!(typed&&search.value)){e.preventDefault();move(cursor+(e.key==='ArrowDown'?1:-1))}
  else if(e.key===' '&&several&&!search.value&&shown[cursor]){e.preventDefault();toggle(shown[cursor])}
  else if(e.key==='Enter'&&e.target!==save){
   e.preventDefault()
   if(typed&&search.value){
    if(!search.reportValidity())return
    return take(found.kind==='number'?Number(search.value):search.value,search.value)
   }
   const now=shown[cursor]
   if(!several)return now&&take(now.choice.value,now.choice.label)
   // Typing and Enter picks that one, and goes on with the rest.
   if(search.value&&now){toggle(now);search.value='';return draw()}
   finish()
  }
 }
 popup.showModal();draw();search.focus()
}
document.addEventListener('keydown',e=>{
 if(e.ctrlKey||e.metaKey||e.altKey||e.shiftKey||e.defaultPrevented||e.isComposing||!/^[a-z]$/i.test(e.key))return
 if(e.target.closest?.('input:not([type=checkbox]),select,textarea,[contenteditable],[popover]')||one(':popover-open')||all('dialog[open]').some(x=>x!==dialog))return
 const about=subjects(),key=about?.keys.find(k=>k.key===e.key.toLowerCase())
 if(!key)return
 // A button of the row itself goes first.
 if(!dialog?.open&&place.row?.isConnected&&one('[data-hotkey="'+key.key+'"]',place.row))return
 e.preventDefault();pickFor(about,key)
})
// A button that opens the choices of a letter, for people without a keyboard.
document.addEventListener('click',e=>{
 const button=e.target.closest('[data-key-for]')
 if(!button)return
 e.preventDefault();e.stopPropagation()
 const about=subjects(button.closest('[data-key]')||undefined),key=about?.keys.find(k=>k.field===button.dataset.keyFor)
 if(key)pickFor(about,key)
},true)
// A record with a first and a last day keeps its length on another day.
function lasting(row,day){
 const {putAlso:field,until,length}=row.dataset
 if(!field||!until)return []
 const to=new Date(day+'T00:00:00Z');to.setUTCDate(to.getUTCDate()+Number(length))
 return [{[field]:to.toISOString().slice(0,10)},{[field]:until}]
}
// Rows and cards go to another group or lane. A picked one takes the others along.
function putting(target){return target.closest?.('[data-put]:not(button,[data-put=""])')}
document.addEventListener('dragstart',e=>{
 const row=e.target.closest?.('[draggable=true][data-key]')
 if(!row||row.dataset.action||!keysAt(row))return
 drag=row;row.toggleAttribute('data-dragged',true)
 e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',row.dataset.key)
})
document.addEventListener('dragover',e=>{
 const place=drag&&!drag.dataset.action&&putting(e.target)
 if(!place)return
 e.preventDefault()
 for(const x of all('.over'))if(x!==place)x.classList.remove('over')
 place.classList.add('over')
 const rail=place.closest('[data-scroll]'),box=rail?.getBoundingClientRect()
 if(!box)return
 if(e.clientX>box.right-45)rail.scrollLeft+=28
 if(e.clientX<box.left+45)rail.scrollLeft-=28
 if(e.clientY>box.bottom-45)rail.scrollTop+=22
 if(e.clientY<box.top+45)rail.scrollTop-=22
})
document.addEventListener('drop',async e=>{
 const place=drag&&!drag.dataset.action&&putting(e.target)
 if(!place)return
 e.preventDefault()
 if(place.contains(drag))return
 const row=drag,known=keysAt(row),root=row.closest('[data-collection]'),[[field,value]]=new URLSearchParams(place.dataset.put)
 const chosen=root?picked(root).map(b=>Number(b.value.split(':')[0])):[],id=numberOf(row),ids=chosen.includes(id)?chosen:[id]
 try{
  const found=await choices(known.route,field,ids)
  // A step of one team does not fit a record of another. The server says so.
  const now=found.rows.map(x=>({...x})),worth=value===''?null:/^-?\d+(\.\d+)?$/.test(value)&&!place.hasAttribute('data-text')?Number(value):{true:true,false:false}[value]??value
  // A label comes in the place of the one whose group the row was in.
  const from=new URLSearchParams(putting(row)?.dataset.put||'').get(field)
  const several=found.kind==='several'&&value?{add:value,...from?{remove:from}:{}}:null
  await putInto(known.route,field,now,several||worth,place.dataset.putLabel?say('Moved to {1}',place.dataset.putLabel):say('{1} changed',found.label),false,...lasting(row,value))
 }catch(error){notice(error.message)}
})
document.addEventListener('dragend',()=>{for(const x of all('[data-dragged]'))x.removeAttribute('data-dragged')})

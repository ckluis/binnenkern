// Change a value where it stands. A row or a list of fields names in data-edits
// what this person may change of the record in data-for, and data-name marks
// where each value is, on the value or on the head of its column. The server gives the control and checks what is saved.
;(()=>{
 // In a table the head of a column can say it for all the cells below.
 const head=cell=>cell.localName==='td'?cell.closest('table').tHead?.rows[0]?.cells[cell.cellIndex]:null
 const nameOf=x=>x.dataset.name||head(x)?.dataset.name||''
 const labelOf=x=>x.dataset.label||head(x)?.textContent.replace(/[↑↓]/g,'').trim()||'this'
 const may=holder=>holder.dataset.edits.split(' ').filter(Boolean)
 const spots=holder=>all('td,[data-name]',holder).filter(x=>x.closest('[data-edits]')===holder&&may(holder).includes(nameOf(x)))
 const spotOf=el=>{
  const spot=el.closest?.('td,[data-name]'),holder=spot?.closest('[data-edits]')
  return holder&&may(holder).includes(nameOf(spot))?spot:null
 }
 let now=null
 // In a list one pencil goes along with the pointer, so the page stays light.
 const pencil=document.createElement('button')
 pencil.type='button';pencil.className='bk-pencil';pencil.tabIndex=-1
 pencil.innerHTML='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 20l1-4L16.5 4.5a2.1 2.1 0 0 1 3 3L8 19z"/></svg>'
 document.addEventListener('pointerover',e=>{
  if(e.pointerType==='touch'||pencil.contains(e.target))return
  const spot=now?null:spotOf(e.target)
  if(!spot||spot.closest('dl')){pencil.remove();return}
  if(pencil.parentElement===spot)return
  pencil.setAttribute('aria-label',say('Edit {1}',labelOf(spot)));pencil.title=pencil.getAttribute('aria-label')
  spot.append(pencil)
 })
 // The page has buttons of its own beside the values of one record.
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('.bk-pencil,[data-edit-field]')
  if(!button)return
  e.preventDefault();e.stopPropagation()
  const spot=button.closest('td,[data-name]')
  if(spot)edit(spot)
 },true)
 document.addEventListener('keydown',e=>{
  if(e.ctrlKey||e.metaKey||e.altKey||e.defaultPrevented||now)return
  if(e.target.closest?.('input:not([type=checkbox]),select,textarea,[contenteditable],[popover]')||one('dialog[open]')||one(':popover-open'))return
  const row=place.row?.isConnected&&place.row.matches('[data-edits]')?place.row:null
  if(!row)return
  const cell=e.target.matches?.('td')&&row.contains(e.target)?e.target:null
  const to=walk(keyAlong(e),row,cell,row.contains(e.target))
  if(!to&&e.key.toLowerCase()!=='e'&&!(cell&&(e.key==='Enter'||e.key==='F2')))return
  const spot=to||cell||spots(row)[0]
  if(!spot)return
  e.preventDefault()
  if(!to)edit(spot)
  else if(to.localName==='td')stop(to)
  else to.focus({preventScroll:true})
 })
 // The arrows go from cell to cell among the values that can change: into the
 // row from its link, and back to the link at the start.
 function walk(key,row,cell,inside){
  const list=spots(row).filter(x=>x.localName==='td'&&x.offsetParent),i=list.indexOf(cell)
  if(key==='ArrowRight')return inside&&(list[i+1]||cell)
  if(!cell)return null
  if(key==='ArrowLeft')return list[i-1]||linkIn(row)
  if(key==='Escape')return linkIn(row)
  const by={ArrowDown:1,ArrowUp:-1}[key],rows=by?rowsAt():[]
  if(!by)return null
  for(let n=rows.indexOf(row)+by;rows[n];n+=by){
   const other=rows[n].matches('[data-edits]')&&spots(rows[n]).find(x=>nameOf(x)===nameOf(cell))
   if(other)return other
  }
  return cell
 }
 function stop(cell){
  cell.tabIndex=-1
  cell.addEventListener('blur',()=>cell.removeAttribute('tabindex'),{once:true})
  cell.focus({preventScroll:true});cell.scrollIntoView({block:'nearest',inline:'nearest'})
 }
 // Where the keyboard goes on after a value: its cell, or its pencil.
 function rest(holder,spot){
  if(spot?.localName==='td'&&holder.matches('[data-key]'))stop(spot)
  else (spot&&one('[data-edit-field]',spot)||(holder.matches('[data-key]')?linkIn(holder):null))?.focus({preventScroll:true})
 }
 function close(back){
  const mine=now
  now=null
  if(!mine)return
  mine.form.remove();mine.old.hidden=false;mine.old.replaceWith(...mine.old.childNodes)
  delete mine.spot.dataset.editing
  const holder=back&&mine.spot.closest('[data-edits]')
  if(holder)rest(holder,mine.spot)
 }
 const find=(target,name)=>{
  const root=dialog?.open?dialog:document,holder=all('[data-edits]',root).find(x=>x.dataset.for===target)
  return holder&&{holder,spot:spots(holder).find(x=>nameOf(x)===name)}
 }
 async function edit(spot){
  if(now||busy)return
  const target=spot.closest('[data-edits]').dataset.for,[resource,id]=target.split('/'),name=nameOf(spot)
  pencil.remove()
  const old=document.createElement('span'),mine=now={spot,old,target,name,form:old}
  let html
  try{
   const response=await fetch(service('/query/field'),{method:'POST',body:new URLSearchParams({resource,id,field:name})})
   if(!response.ok)throw Error(await refusal(response))
   html=await response.text()
  }catch(error){now=null;return notice(error.message)}
  if(!spot.isConnected){now=null;return}
  const box=document.createElement('template')
  box.innerHTML=html
  const form=mine.form=box.content.querySelector('form')
  old.hidden=true;old.append(...spot.childNodes);spot.append(old,form);spot.dataset.editing=''
  const control=[...form.elements].find(x=>x.type!=='hidden'&&x.name),before=worth(control)
  let was=before
  const changed=()=>worth(control)!==was
  let byKey=false
  // This choice needs more than itself, such as a reason.
  const asks=()=>{
   const name=!control.multiple&&control.selectedOptions?.[0]?.dataset.ask
   if(!name)return false
   close()
   ask('resource='+resource+'&id='+id).then(found=>{
    const command=found.actions.find(x=>x.name===name)
    if(!command||command.reason)return notice(command?.reason||say('Not available'))
    return act(command,{...found.record,href:pageBase+found.record.href})
   }).catch(error=>notice(error.message))
   return true
  }
  const leave=next=>{
   if(now!==mine||mine.saving||mine.asked)return
   if(asks())return
   if(changed())return save(next)
   close(!next)
   if(next)edit(next.spot)
  }
  async function save(next){
   if(mine.saving||!form.reportValidity())return
   mine.saving=busy=true;mine.asked=false
   const row=place.key
   try{
    const response=await send(form.action,new URLSearchParams(new FormData(form)),form)
    if(response.status===409&&/^revision conflict/.test(await response.clone().text())){
     mine.saving=busy=false
     return clash(next)
    }
    if(!response.ok)throw Error(await refusal(response))
    const way=wayBack((await response.json()).undo),label=labelOf(spot)
    close()
    if(dialog?.open&&stack.length){
     const top=dialog.scrollTop
     await show(stack.at(-1),false)
     dialog.scrollTop=top
    }
    await refresh(true)
    busy=false
    // The list was drawn again, so look for the place by its name.
    const at=find(target,next?.name||name)
    if(!at&&row&&!dialog?.open)notice(say('Saved. The record is no longer in this list.'),way)
    else if(way)notice(say('{1} changed',label),way)
    if(next&&at?.spot)return edit(at.spot)
    if(at)rest(at.holder,at.spot)
   }catch(error){
    mine.saving=false
    if(now===mine)problem(form,error)
    else notice(error.message)
   }finally{busy=false}
  }
  // Somebody saved the record in the meantime. A change of something else stands
  // beside this one. When both changed the same value, this person sees the other
  // one and decides.
  async function clash(next){
   let fresh
   try{
    const response=await fetch(service('/query/field'),{method:'POST',body:new URLSearchParams({resource,id,field:name})})
    if(!response.ok)throw Error(await refusal(response))
    const box=document.createElement('template')
    box.innerHTML=await response.text()
    fresh=box.content.querySelector('form')
   }catch(error){return now===mine?problem(form,error):notice(error.message)}
   if(now!==mine)return
   const version=[...form.elements].find(x=>x.type==='hidden'),other=[...fresh.elements].find(x=>x.name===control.name),theirs=worth(other)
   version.value=[...fresh.elements].find(x=>x.name===version.name).value
   if(theirs===was)return save(next)
   const settled=async()=>{
    close();await refresh(true)
    const at=find(target,name)
    if(at)rest(at.holder,at.spot)
   }
   if(theirs===worth(control))return settled()
   was=theirs
   const said=one('[data-error]',form)||document.createElement('p'),shown=document.createElement('strong')
   const lang=document.documentElement.lang||undefined
   shown.textContent=theirs===''?'nothing':other.type==='number'?Number(theirs).toLocaleString(lang):other.type==='date'?new Date(theirs+'T00:00').toLocaleDateString(lang,{day:'numeric',month:'short',year:'numeric'}):(other.multiple&&[...other.selectedOptions].map(x=>x.text).join(', ')||other.selectedOptions?.[0]?.textContent||theirs).trim()
   said.dataset.error='';said.setAttribute('role','alert')
   const mineButton=document.createElement('button'),theirButton=document.createElement('button')
   mineButton.type=theirButton.type='button'
   mineButton.textContent=say('Save mine');theirButton.textContent=say('Keep theirs')
   mineButton.onclick=()=>save(next)
   theirButton.onclick=settled
   said.replaceChildren(say('Somebody just changed this to:'),' ',shown,' ',mineButton,theirButton)
   form.append(said)
   mine.asked=true
   mineButton.focus()
  }
  // What happens in here is not about the row around it.
  form.addEventListener('click',e=>e.stopPropagation())
  form.addEventListener('submit',e=>{e.preventDefault();e.stopPropagation();asks()||(changed()?save():close(true))})
  form.addEventListener('pointerdown',()=>{byKey=false})
  form.addEventListener('change',e=>{
   if(control.multiple)return e.stopPropagation()
   if(control.localName!=='select'&&!control.closest('[data-picker]'))return
   e.stopPropagation()
   // Letters and arrows go through the choices of a closed list. Enter, Tab or
   // leaving the field takes the one that is shown.
   if(byKey&&e.target===document.activeElement)return
   leave()
  })
  form.addEventListener('keydown',e=>{
   byKey=true
   if(e.key==='Escape'&&!e.defaultPrevented){e.preventDefault();e.stopPropagation();close(true)}
   else if(e.key==='Enter'&&!e.defaultPrevented&&!e.isComposing&&(e.metaKey||e.ctrlKey||e.target.matches('input,select'))){e.preventDefault();form.requestSubmit()}
   else if(e.key==='Tab'&&!e.defaultPrevented){
    const list=spots(spot.closest('[data-edits]')),to=list[list.indexOf(spot)+(e.shiftKey?-1:1)]
    if(!to)return
    e.preventDefault()
    leave({spot:to,name:nameOf(to)})
   }
   e.stopPropagation()
  })
  // Going elsewhere keeps what was typed. A small form for a new record that
  // opened from here is not elsewhere.
  form.addEventListener('focusout',()=>setTimeout(()=>{
   if(now===mine&&!mine.saving&&document.hasFocus()&&!form.contains(document.activeElement)&&!one('dialog.bk-quick'))leave()
  }))
  const field=[...form.elements].find(x=>x.type!=='hidden'&&!x.classList.contains('bk-held'))
  field.focus()
  if(field.type==='text'||field.type==='number')field.select()
  // The choices are open at once, where the browser allows it.
  if(control.multiple)field.click()
  if(field.localName==='select')try{field.showPicker()}catch{/* The list opens with a click. */}
 }
 // One value for all picked rows: the control follows the chosen field.
 async function fill(form){
  const choice=one('[data-change-field]',form),box=one('[data-change-value]',form),name=choice.value
  form.changing=name
  try{
   const response=await fetch(service('/query/field'),{method:'POST',body:new URLSearchParams({resource:choice.dataset.changeField,field:name})})
   if(!response.ok)throw Error(await refusal(response))
   const html=await response.text()
   if(form.changing===name&&form.isConnected)box.innerHTML=html
  }catch(error){notice(error.message)}
 }
 document.addEventListener('toggle',e=>{if(e.newState==='open'&&e.target.querySelector&&one('[data-change-field]',e.target))fill(e.target)},true)
 document.addEventListener('change',e=>{if(e.target.matches?.('[data-change-field]'))fill(e.target.form)})
})()

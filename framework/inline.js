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
  pencil.setAttribute('aria-label','Edit '+labelOf(spot));pencil.title=pencil.getAttribute('aria-label')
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
  if(e.key.toLowerCase()!=='e'||e.ctrlKey||e.metaKey||e.altKey||e.defaultPrevented||now)return
  if(e.target.closest?.('input:not([type=checkbox]),select,textarea,[contenteditable],[popover]')||one('dialog[open]')||one(':popover-open'))return
  const row=place.row?.isConnected&&place.row.matches('[data-edits]')?place.row:null,spot=row&&spots(row)[0]
  if(spot){e.preventDefault();edit(spot)}
 })
 function close(back){
  const mine=now
  now=null
  if(!mine)return
  const link=mine.spot.closest('[data-key]')
  mine.form.remove();mine.old.hidden=false;mine.old.replaceWith(...mine.old.childNodes)
  delete mine.spot.dataset.editing
  if(back)(one('[data-edit-field]',mine.spot)||link&&linkIn(link))?.focus({preventScroll:true})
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
  const control=[...form.elements].find(x=>x.type!=='hidden'&&x.name),before=control.value
  const changed=()=>control.value!==before
  let byKey=false
  // This choice needs more than itself, such as a reason.
  const asks=()=>{
   const name=control.selectedOptions?.[0]?.dataset.ask
   if(!name)return false
   close()
   ask('resource='+resource+'&id='+id).then(found=>{
    const command=found.actions.find(x=>x.name===name)
    if(!command||command.reason)return notice(command?.reason||'Not available')
    return act(command,{...found.record,href:pageBase+found.record.href})
   }).catch(error=>notice(error.message))
   return true
  }
  const leave=next=>{
   if(now!==mine||mine.saving)return
   if(asks())return
   if(changed())return save(next)
   close(!next)
   if(next)edit(next.spot)
  }
  async function save(next){
   if(mine.saving||!form.reportValidity())return
   mine.saving=busy=true
   const row=place.key
   try{
    const response=await send(form.action,new URLSearchParams(new FormData(form)),form)
    if(!response.ok)throw Error(await refusal(response))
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
    if(next&&at?.spot)return edit(at.spot)
    if(at)(at.spot&&one('[data-edit-field]',at.spot)||(at.holder.matches('[data-key]')?linkIn(at.holder):null))?.focus({preventScroll:true})
    else if(row&&!dialog?.open)notice('Saved. The record is no longer in this list.')
   }catch(error){
    mine.saving=false
    if(now===mine)problem(form,error)
    else notice(error.message)
   }finally{busy=false}
  }
  // What happens in here is not about the row around it.
  form.addEventListener('click',e=>e.stopPropagation())
  form.addEventListener('submit',e=>{e.preventDefault();e.stopPropagation();asks()||(changed()?save():close(true))})
  form.addEventListener('pointerdown',()=>{byKey=false})
  form.addEventListener('change',e=>{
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

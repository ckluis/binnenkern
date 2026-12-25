// Arrange a form. A form marked data-layout has parts with a heading and fields
// in them. Fields go elsewhere with the mouse, or with the arrows beside them,
// also into the next part. What it looks like then stands in the element marked
// data-layout-preview, and the server draws that.
;(()=>{
 const formOf=x=>x.closest?.('form[data-layout]')
 const parts=form=>all('[data-part]',form)
 const list=part=>one('[data-part-fields]',part)
 let held=null,later=0,asked=0
 function layoutOf(form){
  const out={parts:parts(form).map(p=>({name:one('[data-part-name]',p).value.trim(),fields:all('[data-layout-field]',p).map(f=>f.dataset.layoutField)})).filter(p=>p.fields.length)}
  const short=all('[data-layout-short]',form)
  if(short.some(b=>!b.checked))out.short=short.filter(b=>b.checked).map(b=>b.closest('[data-layout-field]').dataset.layoutField)
  const away={}
  for(const box of all('[data-layout-role]',form))if(!box.checked&&!box.disabled)(away[box.dataset.layoutRole]||=[]).push(box.closest('[data-layout-field]').dataset.layoutField)
  if(Object.keys(away).length)out.away=away
  return out
 }
 // The first field cannot go up and the last cannot go down.
 function settle(form){
  const fields=all('[data-layout-field]',form),shown=parts(form)
  for(const button of all('[data-layout-move]',form)){
   const field=button.closest('[data-layout-field]'),up=button.dataset.layoutMove==='up'
   button.disabled=up?field===fields[0]&&field.closest('[data-part]')===shown[0]:field===fields.at(-1)&&field.closest('[data-part]')===shown.at(-1)
  }
  for(const who of all('[data-layout-who]',form)){
   const away=all('[data-layout-role]:not(:checked,:disabled)',who.closest('[data-layout-field]')).length
   who.textContent=away?who.dataset.some+' '+away:who.dataset.all
  }
  for(const p of shown)p.toggleAttribute('data-bare',!one('[data-layout-field]',p))
 }
 function changed(form){
  form.dataset.dirty=''
  settle(form)
  form.elements.layout.value=JSON.stringify(layoutOf(form))
  clearTimeout(later)
  later=setTimeout(()=>preview(form).catch(()=>{}),250)
 }
 async function preview(form){
  const at=one('[data-layout-preview]'),n=++asked
  if(!at)return
  const url=new URL(location.href)
  if(form.hasAttribute('data-dirty'))url.searchParams.set('_layout',form.elements.layout.value)
  const response=await fetch(url,{headers:{Accept:'text/html'}})
  if(!response.ok||n!==asked)return
  const next=one('[data-layout-preview]',new DOMParser().parseFromString(await response.text(),'text/html'))
  if(next)at.replaceChildren(...next.childNodes)
 }
 function tell(form,field){
  const box=one('[data-layout-said]',form),part=field.closest('[data-part]'),fields=all('[data-layout-field]',part)
  if(box)box.textContent=(field.dataset.label||'')+': '+(fields.indexOf(field)+1)+' / '+fields.length+(one('[data-part-name]',part).value?', '+one('[data-part-name]',part).value:'')
 }
 function move(button){
  const form=formOf(button),field=button.closest('[data-layout-field]'),up=button.dataset.layoutMove==='up'
  const next=up?field.previousElementSibling:field.nextElementSibling,shown=parts(form),at=shown.indexOf(field.closest('[data-part]'))
  if(next)up?next.before(field):next.after(field)
  else{
   const part=shown[at+(up?-1:1)]
   if(!part)return
   up?list(part).append(field):list(part).prepend(field)
  }
  changed(form);tell(form,field)
  ;(button.disabled?all('[data-layout-move]',field).find(b=>!b.disabled):button)?.focus()
 }
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('[data-layout-move],[data-part-add],[data-part-drop],[data-part-up]'),form=button&&formOf(button)
  if(!form)return
  if(button.matches('[data-layout-move]'))return move(button)
  const part=button.closest('[data-part]')
  if(button.matches('[data-part-add]')){
   const fresh=one('template[data-part-new]',form).content.firstElementChild.cloneNode(true)
   parts(form).at(-1).after(fresh);one('[data-part-name]',fresh).focus()
  }else if(button.matches('[data-part-up]')){
   const before=parts(form)[parts(form).indexOf(part)-1]
   if(before)before.before(part)
   button.focus()
  }else{
   // The fields of a part that goes away move into the one before it.
   const shown=parts(form),i=shown.indexOf(part),to=shown[i-1]||shown[i+1]
   if(!to)return
   i?list(to).append(...list(part).children):list(to).prepend(...list(part).children)
   part.remove();one('[data-part-name]',to).focus()
  }
  changed(form)
 })
 document.addEventListener('input',e=>{const form=formOf(e.target);if(form)changed(form)})
 document.addEventListener('dragstart',e=>{
  const field=e.target.closest?.('[data-layout-field]')
  if(!field||!formOf(field))return
  held=field;e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',field.dataset.layoutField)
  setTimeout(()=>field.setAttribute('data-held',''))
 })
 document.addEventListener('dragover',e=>{
  const part=held&&e.target.closest?.('[data-part]')
  if(!part||formOf(part)!==formOf(held))return
  e.preventDefault();e.dataTransfer.dropEffect='move'
  const over=e.target.closest('[data-layout-field]')
  if(over===held)return
  if(!over){if(!list(part).contains(held))list(part).append(held);return}
  const box=over.getBoundingClientRect()
  e.clientY<box.top+box.height/2?over.before(held):over.after(held)
 })
 document.addEventListener('drop',e=>{if(held)e.preventDefault()})
 document.addEventListener('dragend',()=>{
  if(!held)return
  held.removeAttribute('data-held');changed(formOf(held));tell(formOf(held),held);held=null
 })
 document.addEventListener('DOMContentLoaded',()=>{for(const form of all('form[data-layout]'))settle(form)})
 document.addEventListener('bk-refresh',()=>{for(const form of all('form[data-layout]'))settle(form)})
})()

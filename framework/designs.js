// Arrange a printed document. A form marked data-design has lists of pieces,
// each in an element marked data-design-item. What it looks like then stands in
// the element marked data-design-preview, and the server draws that.
;(()=>{
 const formOf=x=>x.closest?.('form[data-design]')
 const items=at=>all('[data-design-item]',at)
 const nameOf=item=>item.dataset.designItem
 let held=null,later=0,asked=0
 function designOf(form){
  const out={},order=[],hidden=[],names={},texts={}
  for(const at of all('[data-design-key]',form)){
   const use=at.dataset.designUse&&one(at.dataset.designUse,form)
   if(at.value&&(!use||use.checked))out[at.dataset.designKey]=at.value
  }
  for(const item of items(form)){
   const name=nameOf(item),shown=one('[data-design-shown]',item),words=one('[data-design-name]',item),text=one('[data-design-text]',item)
   order.push(name)
   if(shown&&!shown.checked)hidden.push(name)
   if(words?.value.trim())names[name]=words.value.trim()
   if(text)texts[name]=text.value
  }
  if(order.length)Object.assign(out,{order,hidden,names,texts})
  return out
 }
 // The first piece of a list cannot go up and the last cannot go down.
 function settle(form){
  for(const list of all('[data-design-list]',form)){
   const here=items(list)
   here.forEach((item,i)=>{
    for(const b of all('[data-design-move]',item))b.disabled=b.dataset.designMove==='up'?!i:i===here.length-1
    item.toggleAttribute('data-away',one('[data-design-shown]',item)?.checked===false)
   })
  }
  for(const at of all('[data-design-use]',form))at.disabled=!one(at.dataset.designUse,form)?.checked
 }
 function changed(form,wait=300){
  form.dataset.dirty=''
  settle(form)
  form.elements.design.value=JSON.stringify(designOf(form))
  clearTimeout(later)
  later=setTimeout(()=>preview(form),wait)
 }
 const said=(form,text)=>{const at=one('[data-design-said]',form);if(at)at.textContent=text}
 async function preview(form){
  const at=one('[data-design-preview]'),n=++asked
  if(!at)return
  const on=one('[data-design-on]')
  const answer=await fetch(service('/api/print-designs'),{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify({op:'preview',resource:form.elements.resource.value,design:designOf(form),on:on?.value||'',id:at.dataset.id||0})}).catch(()=>null)
  if(n!==asked||!at.isConnected)return
  if(!answer?.ok){said(form,answer?await refusal(answer).catch(()=>''):'');return}
  const x=await answer.json().catch(()=>null)
  if(n!==asked||!x)return
  said(form,'')
  draw(at,x)
 }
 // The paper has its own styles, so it stands in a tree of its own.
 function draw(at,x){
  at.toggleAttribute('data-none',!x.html)
  const root=at.shadowRoot||at.attachShadow({mode:'open'})
  if(!x.html){root.replaceChildren();return}
  const look=new CSSStyleSheet(),fit=new CSSStyleSheet()
  look.replaceSync(x.css)
  fit.replaceSync('.bk-sheet{max-width:none;margin:0;box-shadow:none}.bk-sheet a{pointer-events:none;color:inherit}.foot{font:8pt system-ui,sans-serif;color:#6b7080;margin-top:10mm}.bk-print{background:none}')
  root.adoptedStyleSheets=[look,fit]
  const page=new DOMParser().parseFromString('<div class="bk-print">'+x.html+'</div>','text/html').body.firstElementChild
  for(const img of all('img[src^="/"]',page))img.src=pageBase+img.getAttribute('src')
  const sheet=one('.bk-sheet',page)
  if(x.foot){const foot=document.createElement('div');foot.className='foot';foot.textContent=x.foot;sheet.append(foot)}
  root.replaceChildren(page)
  size(at)
 }
 function size(at){
  const sheet=at.shadowRoot&&one('.bk-sheet',at.shadowRoot)
  if(!sheet)return
  sheet.style.zoom=1
  sheet.style.zoom=Math.min(1,at.clientWidth/sheet.offsetWidth)
 }
 const label=item=>item.dataset.label||one('[data-design-name]',item)?.value||''
 function tell(form,item){
  const here=items(item.closest('[data-design-list]'))
  said(form,label(item)+': '+(here.indexOf(item)+1)+' / '+here.length)
 }
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('[data-design-move],[data-design-drop],[data-design-add]'),form=button&&formOf(button)
  if(!form)return
  const item=button.closest('[data-design-item]')
  if(button.matches('[data-design-add]')){
   const list=one('[data-design-list=parts]',form),taken=new Set(items(form).map(nameOf))
   let n=1;while(taken.has('text'+n))n++
   const fresh=one('template[data-design-new]',form).content.firstElementChild.cloneNode(true)
   fresh.dataset.designItem='text'+n
   list.append(fresh);one('[data-design-text]',fresh).focus()
  }else if(button.matches('[data-design-drop]')){
   const near=item.previousElementSibling||item.nextElementSibling
   item.remove();(near&&one('button:not(:disabled)',near)||one('[data-design-add]',form))?.focus()
  }else{
   const up=button.dataset.designMove==='up',next=up?item.previousElementSibling:item.nextElementSibling
   if(!next)return
   up?next.before(item):next.after(item)
   settle(form);tell(form,item)
   ;(button.disabled?all('[data-design-move]',item).find(b=>!b.disabled):button)?.focus()
  }
  changed(form)
 })
 document.addEventListener('input',e=>{const form=formOf(e.target);if(form&&!e.target.matches('[data-design-field]'))changed(form)})
 document.addEventListener('change',e=>{
  if(e.target.matches?.('[data-design-on]')){const form=one('form[data-design]');if(form)preview(form);return}
  const form=formOf(e.target)
  if(!form||!e.target.matches('[data-design-field]')||!e.target.value)return
  // A field goes where the cursor was.
  const text=one('[data-design-text]',e.target.closest('[data-design-item]'))
  text.setRangeText('{'+e.target.value+'}',text.selectionStart,text.selectionEnd,'end')
  e.target.value='';text.focus();changed(form)
 })
 document.addEventListener('dragstart',e=>{
  const item=e.target.closest?.('[data-design-item]')
  if(!item||!formOf(item))return
  if(e.target.matches?.('input,textarea')){e.preventDefault();return}
  held=item;e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',label(item))
  setTimeout(()=>item.setAttribute('data-held',''))
 })
 document.addEventListener('dragover',e=>{
  const over=held&&e.target.closest?.('[data-design-item]')
  if(!over||over.parentElement!==held.parentElement)return
  e.preventDefault();e.dataTransfer.dropEffect='move'
  if(over===held)return
  const box=over.getBoundingClientRect()
  e.clientY<box.top+box.height/2?over.before(held):over.after(held)
 })
 document.addEventListener('drop',e=>{if(held)e.preventDefault()})
 document.addEventListener('dragend',()=>{
  if(!held)return
  const form=formOf(held);held.removeAttribute('data-held');changed(form);tell(form,held);held=null
 })
 addEventListener('resize',()=>{const at=one('[data-design-preview]');if(at)size(at)})
 const start=()=>{for(const form of all('form[data-design]')){settle(form);form.elements.design.value=JSON.stringify(designOf(form));const at=one('[data-design-preview]');if(at&&(!at.shadowRoot||!form.hasAttribute('data-dirty')))preview(form)}}
 document.addEventListener('DOMContentLoaded',start)
 document.addEventListener('bk-refresh',start)
})()

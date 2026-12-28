// A form for a new record, filled in from a text or an email. The person looks
// at it before saving, and can take it back.
const fillStarted=new Set()
const fillForm=button=>{
 const near=button.closest('main,dialog,[data-region]')||document,route=button.dataset.fill
 return all('form[action]',near).find(f=>new URL(f.action).pathname.endsWith('/actions/'+route))
}
// What the form asks for. Lines are named with their list in front.
const fillAsks=form=>[...new Set(all('input[name],select[name],textarea[name]',form).concat(all('template',form).flatMap(t=>[...t.content.querySelectorAll('[name]')])).filter(x=>x.type!=='hidden'||x.closest('[data-picker]')).map(x=>x.name.replace(/^(\w+)\[\d+\]\[(\w+)\]$/,'$1.$2')))].filter(x=>/^[\w.]+$/.test(x))
// A value that somebody typed stays. One that the form came with gives way.
const fillFree=x=>x.localName==='select'?!x.value||(([...x.options].find(o=>o.defaultSelected)||x.options[0])?.value===x.value):!x.value||x.value===x.defaultValue
const fillSoon=()=>new Promise(done=>setTimeout(done))
const fillMark=x=>{const at=x.closest('td,label')||x;at.dataset.filled='';return at}
function fillSet(x,item){
 const box=x.closest('[data-picker]')
 if(box)box.dispatchEvent(new CustomEvent('bk-choose',{detail:{id:item.value,name:item.text}}))
 else{
  x.value=item.value
  if(x.value!==item.value)return false
  x.dispatchEvent(new Event('input',{bubbles:true}));x.dispatchEvent(new Event('change',{bubbles:true}))
 }
 const more=x.closest('details:not([open])');if(more)more.open=true
 fillMark(x)
 return true
}
async function fillIn(form,found){
 const before=new FormData(form),names=[],left=[...found.left]
 const marked=all('[data-filled]',form);for(const x of marked)delete x.dataset.filled
 // A customer brings terms and addresses along, so the links go first.
 const put=(at,items)=>{
  const list=items.map(item=>[at(item.name),item]).filter(([x])=>x).sort((a,b)=>b[1].ref-a[1].ref)
  for(const [x,item] of list){
   const label=x.closest('label')?.firstChild?.textContent?.trim()||x.getAttribute('aria-label')||item.name
   if(fillSet(x,item))names.push(label);else left.push({label,text:item.text})
  }
 }
 put(name=>{const x=form.elements.namedItem(name);return x&&'value' in x&&x.localName&&fillFree(x)?x:null},found.fields)
 for(const [route,rows] of Object.entries(found.lines)){
  const table=one('[data-lines="'+route+'"]',form);if(!table)continue
  for(const items of rows){
   const bare=row=>all('input:not([type=hidden]),select,[data-picker] input[name]',row).every(x=>!x.name||fillFree(x))
   const row=all('[data-line]',table).find(x=>!('filledRow' in x.dataset)&&bare(x))||addLine(table)
   row.dataset.filledRow='';await fillSoon()
   put(name=>one('[name$="['+name+']"]',row),items)
  }
  for(const row of all('[data-line]',table))delete row.dataset.filledRow
 }
 form.dataset.dirty=''
 one('.bk-left',form)?.remove()
 if(left.length){
  const p=make('div','bk-left');p.setAttribute('role','status');p.append(make('strong','',say('Look at this yourself')))
  const list=make('ul');for(const x of left)list.append(make('li','',x.label+': '+x.text));p.append(list);form.prepend(p)
 }
 return {names,undo:()=>{
  if(!form.isConnected)return
  restoreLines(form,before)
  for(const x of all('input:not([type=hidden]):not([type=file]),[data-picker] input[name],textarea,select',form)){
   if(!x.name||!before.has(x.name)||x.value===before.get(x.name))continue
   const box=x.closest('[data-picker]'),value=before.get(x.name)
   if(box)box.dispatchEvent(new CustomEvent('bk-choose',{detail:{id:value,name:''}}))
   else{x.value=value;x.dispatchEvent(new Event('change',{bubbles:true}))}
  }
  for(const x of all('[data-filled]',form))delete x.dataset.filled
  one('.bk-left',form)?.remove()
 }}
}
async function fillFrom(button,text,signal){
 const form=fillForm(button);if(!form)throw Error(say('The server did not answer. Try again.'))
 const response=await fetch(service('/api/assistant/fill'),{method:'POST',signal,headers:{Accept:'application/json'},body:new URLSearchParams({resource:button.dataset.fill,text:text||'',about:text===undefined?button.dataset.from:'',fields:fillAsks(form).join()})})
 if(!response.ok)throw Error(await refusal(response))
 const found=await response.json()
 if(!form.isConnected)return
 const {names,undo}=await fillIn(form,found)
 if(names.length)notice(say('Filled in. Look at it before you save.'),undo)
 else notice(say('The assistant found nothing in this text for this form.'))
 return true
}
// Coming from an email, the form fills itself once.
async function fillStart(button){
 const key=button.dataset.from+' '+button.dataset.fill
 if(fillStarted.has(key))return
 fillStarted.add(key)
 const url=new URL(location.href)
 if(url.searchParams.get('from')===button.dataset.from){url.searchParams.delete('from');history.replaceState(history.state,'',url)}
 const status=make('span','bk-filling',say('Reading the email…'));status.setAttribute('role','status')
 button.after(status);button.disabled=true
 try{await fillFrom(button)}catch(error){notice(error.message)}finally{status.remove();button.disabled=false}
}
const fillLook=el=>{if(el.nodeType===1)for(const b of [el,...el.querySelectorAll('[data-fill][data-from]')])if(b.matches('[data-fill][data-from]')&&b.dataset.from)setTimeout(()=>b.isConnected&&fillStart(b))}
fillLook(document.documentElement)
new MutationObserver(list=>{for(const x of list)for(const node of x.addedNodes)fillLook(node)}).observe(document.body,{subtree:true,childList:true})
document.addEventListener('input',e=>{const at=e.isTrusted&&e.target.closest?.('[data-filled]');if(at)delete at.dataset.filled})
document.addEventListener('click',e=>{
 const button=e.target.closest?.('[data-fill]');if(!button)return
 const box=make('div','bk-write bk-paste'),field=make('textarea'),status=make('p'),foot=make('footer'),go=make('button','bk-first',say('Fill in'))
 let ctl
 box.popover='auto';box.setAttribute('role','dialog');box.setAttribute('aria-label',say('Fill in from a text'))
 field.rows=8;field.maxLength=20000;field.placeholder=say('Paste an email, a signature or your notes here');field.setAttribute('aria-label',field.placeholder)
 status.setAttribute('role','status');status.textContent=say('Nothing is saved until you do it.');go.type='button'
 go.onclick=async()=>{
  if(!field.value.trim()){status.textContent=say('Paste a text first.');field.focus();return}
  const mine=ctl=new AbortController();go.disabled=true;box.setAttribute('aria-busy','true');status.textContent=say('Reading it…')
  try{await fillFrom(button,field.value,mine.signal);if(!mine.signal.aborted)box.hidePopover()}
  catch(error){if(!mine.signal.aborted)status.textContent=error.message}
  finally{go.disabled=false;box.removeAttribute('aria-busy')}
 }
 field.onkeydown=e=>{if(e.key==='Enter'&&(e.metaKey||e.ctrlKey)){e.preventDefault();go.click()}}
 box.addEventListener('toggle',e=>{if(e.newState==='closed'){ctl?.abort();box.remove()}})
 foot.append(go);box.append(field,status,foot);(dialog?.open?dialog:document.body).append(box);box.showPopover()
 if(innerWidth>760){
  const at=button.getBoundingClientRect()
  box.style.left=Math.max(12,Math.min(mirrored()?at.left:at.right-box.offsetWidth,innerWidth-box.offsetWidth-12))+'px'
  box.style.top=Math.max(12,Math.min(at.bottom+8,innerHeight-box.offsetHeight-12))+'px'
 }
 field.focus()
})

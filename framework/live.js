// Progressive enhancement only. Links and forms retain their native destinations.
const one=(selector,root=document)=>root.querySelector(selector)
const all=(selector,root=document)=>Array.from(root.querySelectorAll(selector))
const pageBase=document.currentScript.dataset.base||''
const homePath=document.currentScript.dataset.home||''
function logicalPage(path){return pageBase&&path.startsWith(pageBase+'/')?path.slice(pageBase.length):path}
let model=document.currentScript.dataset.model
let revision=Number(document.currentScript.dataset.revision),busy=false,pending,stack=[],index=-1,drag,returnTo
const dialog=one('[record] dialog'), outlet=dialog&&one('[outlet]',dialog)
const drafts=new Map()
document.documentElement.classList.add('enhanced')

// The server supplies a grouped select as the no-script fallback.
document.addEventListener('beforetoggle',event=>{
 const box=event.target
 if(event.newState!=='open'||!box.matches('[popover]'))return
 const form=one('[data-report]',box)
 if(!form||one('[data-level]',form))return
 const select=one('select[name=subject]',form)
 const groups=all('optgroup',select).filter(group=>group.children.length)
 const initial=select.selectedOptions[0].parentElement
 const label=document.createElement('label'),level=document.createElement('select')
 label.textContent='Feedback level'
 level.dataset.level=''
 label.append(level)
 select.closest('label').before(label)
 for(const group of groups){
  level.add(new Option(group.label,group.label,group===initial,group===initial))
 }
 function update(){
  const group=groups.find(g=>g.label===level.value)
  select.replaceChildren(group)
  const preferred=one('[selected]',group)
  select.value=(preferred||group.firstElementChild).value
 }
 level.onchange=update
 form.addEventListener('reset',()=>queueMicrotask(update))
 update()
},true)

function notice(text){
 let output=one(':scope > [data-status]',dialog?.open?dialog:document.body)
 if(!output){
  output=document.createElement('output')
  output.dataset.status=''
  output.setAttribute('role','status')
  ;(dialog?.open?dialog:document.body).append(output)
 }
 output.hidden=false
 output.textContent=text
 clearTimeout(output.timeout)
 output.timeout=setTimeout(()=>output.hidden=true,4500)
}
async function page(url,signal){
 const response=await fetch(url,{signal,headers:{Accept:'text/html'}})
 if(!response.ok)throw Error(await response.text())
 return new DOMParser().parseFromString(await response.text(),'text/html')
}
function records(){return all('[select] [data-key]').map(x=>x.matches('a')?x:one('a[href]',x)).filter(Boolean)}
// Keep independent drafts for forms that share a record action. Scoped to this tab and document.
const draftKey=form=>(form.id||Array.from(form.elements,e=>e.name).join('/'))+'@'+form.action
document.addEventListener('reset',e=>{
 const form=e.target
 if(form.querySelector)one("[data-compare]",form)?.remove()
 if(form.action){drafts.delete(draftKey(form));delete form.dataset.dirty}
})
function restoreDrafts(main){
 for(const form of all('form',main)){
  const values=drafts.get(draftKey(form))
  if(values&&form.dataset?.calculate)restoreLines(form,values)
  if(values)for(const token of all('input[type=hidden]',form)){
   if(!/(^|_)version$/.test(token.name)||!values.has(token.name)||values.get(token.name)===token.value)continue
   const review=document.createElement('fieldset'),confirm=document.createElement('input'),label=document.createElement('label')
   review.dataset.compare=''
   review.setAttribute('role','alert')
   review.append('This record changed since you started editing.')
   for(const input of all('input:not([type=hidden]),[data-picker] input[name],textarea,select',form)){
    if(!input.name||!values.has(input.name)||values.get(input.name)===input.value)continue
    const line=document.createElement('p')
    line.textContent=input.name+' now reads '+(input.selectedOptions?.[0]?.text||input.value||'(empty)')
    review.append(line)
   }
   confirm.type='checkbox';confirm.required=true
   label.append(confirm,' I compared this draft with the latest record')
   const reset=document.createElement('button')
   reset.type='reset';reset.textContent='Use latest record'
   review.append(label,reset);form.prepend(review)
  }
  if(values)for(const input of all('input:not([type=hidden]),[data-picker] input[name],textarea,select',form)){
   if(input.name&&values.has(input.name)){
    if(input.type==='checkbox'||input.type==='radio')input.checked=values.getAll(input.name).includes(input.value)
    else input.value=values.get(input.name);form.dataset.dirty=''}
  }
 }
}
function remember(){
 for(const form of all('form[data-dirty]',outlet)){
  if(!form.action)continue
  const key=draftKey(form),prior=drafts.get(key),data=new FormData(form)
  if(prior&&form.querySelector&&one('[data-compare]',form)){
   for(const token of all('input[type=hidden]',form)){
    if(/(^|_)version$/.test(token.name)&&prior.has(token.name))data.set(token.name,prior.get(token.name))
   }
  }
  drafts.set(key,data)
 }
}
async function show(url,push=true){
 pending?.abort()
 const controller=pending=new AbortController()
 try{
  const doc=await page(url,controller.signal)
  if(controller!==pending)return
  const main=one('main[record]',doc)
  if(!main){location.assign(url);return}
  remember()
  if(push&&stack.at(-1)!==url)stack.push(url)
  outlet.replaceChildren(main)
  hydrateLines(main)
  restoreDrafts(main);syncReferences(main)
  one('[data-direct]',dialog).href=url
  one('[data-back]',dialog).hidden=stack.length<2
  for(const b of all('[data-step]',dialog))b.disabled=index<0||!records()[index+Number(b.dataset.step)]
  const detail=new URL(url,location.href)
  if(/^\/[a-z][\w-]*\/[1-9][0-9]*$/.test(logicalPage(detail.pathname))){
   const hash='#record='+logicalPage(detail.pathname).slice(1)
   if(hash!==location.hash)history[dialog.open?'replaceState':'pushState'](null,'',hash)
  }
  if(!dialog.open)dialog.showModal()
  dialog.scrollTop=0
 }catch(error){if(!controller.signal.aborted)notice(error.message)}
}
function step(delta){
 const next=records()[index+delta]
 if(index<0||!next)return
 index+=delta;stack=[];returnTo=next;show(next.href)
}
if(dialog){
 dialog.onclose=()=>{
  pending?.abort();remember();outlet.replaceChildren();stack=[]
  if(location.hash.startsWith('#record='))history.replaceState(null,'',location.pathname+location.search)
  returnTo?.focus({preventScroll:true})
 }
 dialog.addEventListener('click',e=>{
  if(e.target!==dialog||one('[popover]:popover-open',dialog))return
  const rect=dialog.getBoundingClientRect()
  if(e.clientX<rect.left||e.clientX>rect.right||e.clientY<rect.top||e.clientY>rect.bottom)dialog.close()
 })
}
document.addEventListener('click',e=>{
 if(e.ctrlKey||e.metaKey||e.altKey||e.shiftKey)return
 const el=e.target
 if(el.closest('[popover]'))return
 if(el.closest('[data-back]')){stack.pop();show(stack.at(-1),false);return}
 const arrow=el.closest('[data-step]')
 if(arrow){step(Number(arrow.dataset.step));return}
 if(!dialog||el.closest('button,select,input,textarea,label'))return
 const row=el.closest('[select] [data-key]')
 const link=el.closest('a[data-open]')||(row&&(row.matches('a')?row:one('a[href]',row)))
 if(!link)return
 e.preventDefault()
 if(!dialog.open){returnTo=link;index=records().indexOf(link)}
 show(link.href)
})
document.addEventListener('keydown',e=>{
 if(e.target.closest('input,select,textarea,[contenteditable],[popover]'))return
 if(dialog?.open&&['j','k'].includes(e.key))step(e.key==='j'?1:-1)
})
// A standalone record uses native navigation, so warn before leaving an unfinished note.
window.addEventListener('beforeunload',event=>{
 if(one('body > main[record] .note[data-dirty] textarea')?.value||one('form[data-calculate][data-dirty]')){
  event.preventDefault()
  event.returnValue=true
 }
})
document.addEventListener('input',e=>e.target.closest('form')?.setAttribute('data-dirty',''))
document.addEventListener('change',e=>{if(e.target.matches('[data-submit]'))e.target.form.requestSubmit()})

// Refresh server-rendered regions. Leave focused or unsaved controls alone.
async function refresh(force=false){
 const response=await fetch('/api/revision?since='+revision)
 if(!response.ok)return
 const rev=await response.json(),version=response.headers.get('X-Catalog-Version')
 if(!force&&rev===revision&&version===model)return
 const changed=!force&&model===version?response.headers.get('X-Changed-Resources'):null
 const existing=all('main[live] [data-region]')
 if(existing.length&&existing.every(el=>!affected(el,changed))){revision=rev;return}
 const doc=await page(location.href)
 if(!force&&(dialog?.open||busy||drag))return
 const root=one('main[live]'),next=one('main[live]',doc)
 if(!root||!next)return
 const regions=all('[data-region]',root)
 let defer=false
 // A count in the navigation is outside the live part of a record page.
 const outside=all('[data-region]').filter(el=>!root.contains(el)&&!el.closest('dialog'))
 for(const current of [...regions.length?regions:[root],...outside]){
  if(!affected(current,changed))continue
  const fresh=current===root?next:one('[data-region="'+current.dataset.region+'"]',outside.includes(current)?doc:next)
  if(!fresh||current.isEqualNode(fresh))continue
  if(!force&&(one('[data-dirty],:focus,:popover-open',current)||all('input[type=checkbox]:checked',current).some(b=>!b.defaultChecked)||one('[data-filter]',current)?.value)){defer=true;continue}
  const x=current.scrollLeft,y=current.scrollTop
  const scroll=one('[data-scroll]',current)
  const offsets=scroll?[scroll.scrollLeft,scroll.scrollTop]:null
  current.replaceWith(fresh)
  fresh.scrollLeft=x;fresh.scrollTop=y
  if(offsets)one('[data-scroll]',fresh)?.scrollTo(...offsets)
 }
 if(!defer){revision=rev;model=version}
 document.dispatchEvent(new Event('bk-refresh'))
}
// Say what an action on several records did, and keep the refusals on screen.
function outcome(run){
 one('body > [data-outcome]')?.remove()
 const text=run.label+': '+run.done.length+' done'+(run.failed.length?', '+run.failed.length+' not done':'')
 if(!run.failed.length)return notice(text)
 const box=document.createElement('section'),title=document.createElement('strong'),list=document.createElement('ul'),close=document.createElement('button')
 box.dataset.outcome='';box.setAttribute('role','alert')
 title.textContent=text
 for(const item of run.failed){const line=document.createElement('li');line.textContent=item.title+': '+item.reason;list.append(line)}
 close.type='button';close.textContent='Close';close.onclick=()=>box.remove()
 box.append(title,list,close);document.body.append(box)
}
async function submit(url,body,form){
 if(busy)return
 busy=true
 if(form)form.inert=true
 try{
  const response=await fetch(url,{method:'POST',body,headers:{Accept:'application/json'}})
  if(!response.ok)throw Error(response.status===409?'This record changed. Reopen it and compare your draft before saving.':await response.text())
  if(form){if(form.querySelector)one('[data-error]',form)?.remove();delete form.dataset.dirty;drafts.delete(draftKey(form))}
  if(form?.matches('[data-report]')){
   form.reset()
   form.closest('[popover]')?.hidePopover()
   notice('Feedback submitted')
   return
  }
  if(form&&'each' in form.dataset){
   const run=await response.json()
   form.closest('[popover]')?.hidePopover()
   await refresh(true)
   outcome(run)
   return
  }
  if(form?.dataset.create==='yes'&&('then' in form.dataset||!dialog?.open)){
   const saved=await response.json(),id=Object.entries(saved).find(([key])=>/^[a-z]{3}_id$/.test(key))
   location.assign(pageBase+new URL(form.action).pathname.replace(/^.*\/actions/,'')+'/'+id[1])
   return
  }
  if(form?.dataset.create==='yes'&&dialog?.open){
   if(stack.length>1)stack.pop()
   else dialog.close()
  }
  if(dialog?.open&&stack.length){
   const current=new URL(stack.at(-1))
   if(current.searchParams.get('tab')==='edit'){current.searchParams.delete('tab');stack[stack.length-1]=current.href}
   await show(stack.at(-1),false)
  }
  await refresh(true)
  notice('Saved')
 }catch(error){
  if(form?.querySelector){
   const name=error.message.match(/\b[a-z]{3}_[a-zA-Z0-9_]+\b/)?.[0]
   const line=error.message.match(/\bline (\d+)\b/)?.[1]
   const control=name&&(line?one('[name$="['+(line-1)+']['+name+']"]',form):form.elements.namedItem(name))
   if(control?.focus){control.setAttribute('aria-invalid','true');control.addEventListener('input',()=>control.removeAttribute('aria-invalid'),{once:true})}
   const errorBox=one('[data-error]',form)||document.createElement('p')
   errorBox.dataset.error='';errorBox.setAttribute('role','alert');errorBox.textContent=error.message
   if(control?.closest('label'))control.closest('label').after(errorBox)
   else form.prepend(errorBox)
  }
  notice(error.message)
 }
 finally{if(form)form.inert=false;busy=false}
}
document.addEventListener('submit',e=>{
 const form=e.target
 if(form.method!=='post')return
 e.preventDefault()
 const body=new URLSearchParams(new FormData(form,e.submitter))
 if(form.dataset.each)for(const box of picked(form.closest('[data-collection]'),form.dataset.each))body.append('_rows',box.value)
 submit(form.action,body,form)
})
document.addEventListener('dragstart',e=>{
 drag=e.target.closest('[draggable=true][data-action]')
 if(drag)e.dataTransfer.setData('text/plain',drag.dataset.key)
})
document.addEventListener('dragover',e=>{
 const lane=e.target.closest('[data-lane]')
 if(!lane||!drag)return
 e.preventDefault()
 for(const x of all('.over'))x.classList.remove('over')
 lane.classList.add('over')
 const rail=lane.parentElement,box=rail.getBoundingClientRect()
 if(e.clientX>box.right-45)rail.scrollLeft+=28
 if(e.clientX<box.left+45)rail.scrollLeft-=28
})
document.addEventListener('drop',e=>{
 const lane=e.target.closest('[data-lane]')
 if(!drag||!lane)return
 e.preventDefault()
 if(!lane.contains(drag))submit(drag.dataset.action,new URLSearchParams({
  [drag.dataset.version]:drag.dataset.revision,[lane.dataset.field]:lane.dataset.lane
 }))
})
document.addEventListener('dragend',()=>{drag=null;for(const el of all('.over'))el.classList.remove('over')})
setInterval(()=>{if(!busy&&!drag&&!document.hidden&&!dialog?.open)refresh().catch(()=>{})},3000)

// Progressive collection controls. Each instance owns its filter and counts.
function syncCollection(root) {
 const search=one('[data-filter]',root)
 const term=search?.value.trim().toLocaleLowerCase()||''
 let visible=0
 for(const item of all('[data-item]',root)){
  item.hidden=!!term&&!item.textContent.toLocaleLowerCase().includes(term)
  if(!item.hidden)visible++
 }
 const count=one('[data-count]',root),empty=one('[data-empty]',root)
 if(count)count.textContent=String(visible)
 if(empty)empty.hidden=visible!==0
}
const picked=(root,action)=>all('[data-pick]:checked',root).filter(box=>!action||box.dataset.runs?.split(' ').includes(action))
let lastPick
// Shift and a click select every row in between.
document.addEventListener('click',e=>{
 const box=e.target
 if(!box.matches('[data-pick]'))return
 const boxes=all('[data-pick]:not(:disabled)',box.closest('[data-collection]')),from=boxes.indexOf(lastPick),to=boxes.indexOf(box)
 if(e.shiftKey&&from>=0)for(const b of boxes.slice(Math.min(from,to),Math.max(from,to)+1))b.checked=box.checked
 lastPick=box
})
function selection(root){
 const boxes=all('[data-pick]:not(:disabled)',root)
 const checked=boxes.filter(box=>box.checked).length
 const control=one('[data-pick-all]',root)
 if(control){control.checked=checked>0&&checked===boxes.length;control.indeterminate=checked>0&&checked<boxes.length}
 const count=one('[data-selected]',root)
 if(count)count.textContent=String(checked)
 for(const bar of all('[data-selection]',root))bar.hidden=!checked
 for(const box of all('[data-when]',root)){
  const fits=picked(root,box.dataset.when).length
  box.hidden=!fits
  for(const n of all('[data-fits]',box))n.textContent=String(fits)
 }
 for(const form of all('form[data-each]',root)){
  const fits=picked(root,form.dataset.each).length
  for(const n of all('[data-fits]',form))n.textContent=String(fits)
  for(const n of all('[data-misfits]',form))n.hidden=fits===checked
 }
 for(const sum of all('[data-sum]',root)){
  const n=picked(root).reduce((n,b)=>n+Number(b.dataset.amount||0),0)
  sum.textContent=sum.dataset.sum?new Intl.NumberFormat(document.documentElement.lang||'en',{style:'currency',currency:sum.dataset.sum}).format(n):String(n)
 }
 for(const link of all('a[data-export-picked]',root)){
  const url=new URL(link.href),rows=picked(root)
  url.searchParams.delete('where')
  for(const b of rows)url.searchParams.append('where',link.dataset.exportPicked+':eq:'+b.value.split(':')[0])
  link.href=url
 }
}
document.addEventListener('input',e=>{
 if(!e.target.matches('[data-filter]'))return
 const root=e.target.closest('[data-collection]')
 if(root)syncCollection(root)
})
document.addEventListener('change',e=>{
 const root=e.target.closest('[data-collection]')
 if(!root)return
 if(e.target.matches('[data-pick-all]'))for(const b of all('[data-pick]:not(:disabled)',root))b.checked=e.target.checked
 selection(root)
})
function hydrateCollections(){
 for(const root of all('[data-collection]')){syncCollection(root);selection(root)}
}
document.addEventListener('bk-refresh',hydrateCollections)
document.addEventListener('DOMContentLoaded',hydrateCollections)

// Named regions may opt into resource-level invalidation. Missing information
// always falls back to the ordinary refresh path.
function affected(node,changed){
 const keys=node.dataset.watch?.split(/\s+/)
 return !keys||!changed||changed==='*'||keys.some(k=>changed.split(',').includes(k))
}
function viewURL(href){
 const url=new URL(href,location.href)
 if(homePath&&(url.pathname===pageBase||url.pathname===pageBase+'/'))url.pathname=pageBase+homePath
 if(url.origin!==location.origin||!url.pathname.startsWith(pageBase+'/')||!/^\/[a-z][\w-]*$/.test(logicalPage(url.pathname)))return ''
 const kept=new URLSearchParams()
 for(const key of ['scope','mode','sort','dir','period']){
  const value=url.searchParams.get(key)
  if(value&&/^[\w-]{1,50}$/.test(value))kept.set(key,value)
 }
 return url.pathname+(kept.size?'?'+kept:'')
}
const viewStore='bk-views-'+document.currentScript.dataset.viewer+pageBase
function pinned(){
 try{return JSON.parse(localStorage.getItem(viewStore)||'[]').slice(0,30).filter(v=>typeof v==='string'&&viewURL(v)===v)}
 catch{return []}
}
function installCommands(){
 if(!one('[data-commands]'))return
 const reveal=()=>all('[data-commands]').forEach(b=>b.hidden=false)
 reveal();document.addEventListener('bk-refresh',reveal)
 const popup=document.createElement('dialog')
 popup.className='bk-commands'
 popup.setAttribute('aria-label','Go to a view or record')
 popup.innerHTML='<input type="search" aria-label="Find a view or record" placeholder="Search views and records…" autofocus><div class="bk-options"></div><footer>↑ ↓ Navigate · Enter Open · Esc Close</footer>'
 document.body.append(popup)
 const search=one('input',popup),options=one('.bk-options',popup)
 const spoken=document.createElement('span')
 spoken.setAttribute('role','status');spoken.className='bk-sr';popup.append(spoken)
 const globalSearch=one('a[data-commands][href]')
 let items=[],cursor=0,lookup
 function queryAll(){
  lookup?.abort()
  const q=search.value.trim()
  if(!q||!globalSearch)return
  const ctl=lookup=new AbortController()
  const url=new URL(globalSearch.href);url.searchParams.set('q',q)
  setTimeout(async()=>{
   if(ctl.signal.aborted||!popup.open)return
   try{
    const doc=await page(url.href,ctl.signal)
    if(ctl.signal.aborted||!popup.open)return
    const links=all('a[data-open].related',doc)
    const known=new Set(items.map(v=>v.href))
    const results=[]
    for(const link of links){
     const target=new URL(link.getAttribute('href'),location.href)
     if(target.origin!==location.origin||!target.pathname.startsWith(pageBase+'/')||known.has(target.href))continue
     const label=link.textContent.trim()+' · '+(one('h4',link.closest('section'))?.textContent||'')
     results.push({label,open:()=>location.assign(target.href)})
     if(results.length>=20)break
    }
    render(results)
   }catch{/* The full search link remains available. */}
  },160)
 }
 popup.addEventListener('close',()=>lookup?.abort())
 function move(i){
  cursor=Math.max(0,Math.min(i,options.children.length-1))
  Array.from(options.children).forEach((el,j)=>el.toggleAttribute('data-current',j===cursor))
  spoken.textContent=options.children[cursor]?options.children[cursor].textContent+' · '+(cursor+1)+' of '+options.children.length:'No matches'
  options.children[cursor]?.scrollIntoView({block:'nearest'})
 }
 function render(extra=[]){
  options.replaceChildren()
  const q=search.value.trim()
  const found=items.filter(x=>x.label.toLowerCase().includes(q.toLowerCase())).slice(0,40)
  found.push(...extra)
  if(q&&globalSearch)found.push({label:'Search all records for “'+q+'”',open:()=>{
   const url=new URL(globalSearch.href);url.searchParams.set('q',q);location.assign(url.href)
  }})
  for(const item of found){
   const b=document.createElement('button')
   b.type='button';b.textContent=item.label
   b.onclick=()=>{popup.close();item.open()}
   options.append(b)
  }
  if(!options.children.length)options.textContent='No matches'
  move(0)
 }
 function open(){
  search.value=''
  const list=pinned(),url=viewURL(location.href)
  items=[]
  if(url)items.push({label:(list.includes(url)?'Unpin':'Pin')+' this view · '+url,open:()=>{
   try{localStorage.setItem(viewStore,JSON.stringify(list.includes(url)?list.filter(x=>x!==url):[url,...list].slice(0,30)));notice('Saved on this device')}catch{notice('Local storage is unavailable')}
  }})
  for(const v of list)items.push({label:'Pinned · '+v,open:()=>location.assign(v)})
  const seen=new Set()
  for(const a of [...all('nav a[href],workspace-nav a[href]'),...records(),...all('[data-collection] [data-item] a[href],a[data-item][href],a.line[href]')]){
   if(a.matches('[data-commands]')||seen.has(a.href)||a.origin!==location.origin)continue
   seen.add(a.href)
   const label=(a.innerText||a.title||a.pathname).trim().replace(/\s+/g,' ')
   items.push({label,href:a.href,open:()=>a.click()})
  }
  const feedback=one('workspace-nav .report-link')
  if(feedback)items.push({label:'Feedback',open:()=>feedback.click()})
  for(const [label,path] of [['Operations','/platform'],['Definition graph','/studio']])if(!seen.has(location.origin+pageBase+path))items.push({label,open:()=>location.assign(pageBase+path)})
  document.dispatchEvent(new Event('bk-search'));popup.showModal();render();search.focus()
 }
 search.oninput=()=>{render();queryAll()}
 search.onkeydown=e=>{
  if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();move(cursor+(e.key==='ArrowDown'?1:-1))}
  if(e.key==='Enter'){e.preventDefault();options.children[cursor]?.click()}
 }
 popup.onclick=e=>{if(e.target===popup)popup.close()}
 document.addEventListener('click',e=>{if(e.target.closest('[data-commands]')&&!e.ctrlKey&&!e.metaKey){e.preventDefault();open()}})
 document.addEventListener('keydown',e=>{if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();if(popup.open)popup.close();else open()}})
}
function panelLocation(){
 if(!dialog)return
 const match=/^#record=([a-z][\w-]*\/[1-9][0-9]*)$/.exec(location.hash)
 if(!match){pending?.abort();if(dialog.open)dialog.close();return}
 const url=new URL(pageBase+'/'+match[1],location.href)
 if(stack.at(-1)===url.href&&dialog.open)return
 const links=records()
 index=links.findIndex(x=>x.pathname===url.pathname)
 returnTo=links[index];stack=[];show(url.href)
}
window.addEventListener('hashchange',panelLocation)
function syncReferences(root){
 for(const select of all('select[data-parent]',root)){
  const parent=select.form.elements.namedItem(select.dataset.parent)
  if(!parent)continue
  for(const option of select.options){
   const hide=!!option.value&&option.dataset.ref!==parent.value
   option.disabled=option.hidden=hide
   if(hide&&option.selected)select.value=''
  }
 }
}
document.addEventListener('change',e=>{if(e.target.form)syncReferences(e.target.form)})
document.addEventListener('DOMContentLoaded',()=>{installCommands();panelLocation();syncReferences(document)})

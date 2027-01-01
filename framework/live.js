// Progressive enhancement only. Links and forms retain their native destinations.
const one=(selector,root=document)=>root.querySelector(selector)
const all=(selector,root=document)=>Array.from(root.querySelectorAll(selector))
// The assistant beside another page is a page in a frame.
const helperIn=globalThis.self!==globalThis.top&&(()=>{try{return !!parent.bkPlace}catch{return false}})()
const helperButton=()=>one('[data-helper]:not([data-ask])')||one('[data-helper]')
const pageBase=document.currentScript.dataset.base||''
// The services of a company next to the first are below its own address.
const ownServices='own' in document.currentScript.dataset
const service=path=>ownServices?pageBase+path:path
const homePath=document.currentScript.dataset.home||''
function logicalPage(path){return pageBase&&path.startsWith(pageBase+'/')?path.slice(pageBase.length):path}
let model=document.currentScript.dataset.model
let revision=Number(document.currentScript.dataset.revision),busy=false,pending,stack=[],index=-1,drag,returnTo
// The arrows of the side panel. Without a number, data-step is a next step of a record.
const arrows='[data-step="1"],[data-step="-1"]'
const dialog=one('[record] dialog:has([outlet])'), outlet=dialog&&one('[outlet]',dialog)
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
 label.textContent=say('Feedback level')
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

// What this page did can be taken back, the last one first: with the button in
// the message, or with Command or Control and Z. With Shift it is done again.
const steps=[],undone=[]
function stepBack(run,list=steps){
 const i=list.indexOf(run)
 if(i>=0)list.splice(i,1)
 return run()
}
// The server says with a change how to take it back.
function wayBack(undo,to=steps){
 if(!undo)return
 const run=async()=>{
  if(busy)return void to.push(run)
  busy=true
  try{
   const response=await fetch(service('/api/'+undo.route+'/each'),{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json','X-Undo':'yes'},body:JSON.stringify({undo:undo.rows})})
   if(!response.ok)throw Error(await refusal(response))
   const result=await response.json(),other=to===steps?undone:steps
   if(dialog?.open&&stack.length){
    const top=dialog.scrollTop
    await show(stack.at(-1),false)
    dialog.scrollTop=top
   }
   await refresh(true)
   if(result.undo)other.push(wayBack(result.undo,other))
   if(result.failed.length)return undo.rows.length===1?notice(result.failed[0].reason):outcome({...result,undo:null})
   notice(to===steps?say('Undone'):say('Done again'))
  }catch(error){notice(error.message)}
  finally{busy=false}
 }
 return run
}
document.addEventListener('keydown',e=>{
 if(!(e.metaKey||e.ctrlKey)||e.altKey||e.defaultPrevented||e.isComposing||e.key.toLowerCase()!=='z')return
 if(e.target.closest?.('input:not([type=checkbox]),select,textarea,[contenteditable]'))return
 const list=e.shiftKey?undone:steps
 if(!list.length||busy)return
 e.preventDefault()
 const output=one(':scope > [data-status]',dialog?.open?dialog:document.body)
 if(output)output.hidden=true
 stepBack(list.at(-1),list)
})
function canUndo(run){steps.push(run);if(steps.length>30)steps.shift();undone.length=0}
function notice(text,undo){
 if(undo)canUndo(undo)
 let output=one(':scope > [data-status]',dialog?.open?dialog:document.body)
 if(!output){
  output=document.createElement('output')
  output.dataset.status=''
  output.setAttribute('role','status')
  ;(dialog?.open?dialog:document.body).append(output)
 }
 output.hidden=false
 output.textContent=text
 if(undo){
  const button=document.createElement('button')
  button.type='button';button.textContent=say('Undo');button.dataset.undo=''
  button.title=/Mac|iP/.test(globalThis.navigator?.platform)?'⌘ Z':'Ctrl Z'
  button.onclick=()=>{output.hidden=true;stepBack(undo)}
  output.append(' ',button)
 }
 clearTimeout(output.timeout)
 output.timeout=setTimeout(()=>output.hidden=true,undo?9000:4500)
}
// A page that looks for news by itself says so, because nobody may be there.
async function page(url,signal,alone){
 const response=await fetch(url,{signal,headers:{Accept:'text/html',...alone&&{'X-By-Itself':'1'}}})
 if(!response.ok)throw Error(response.status===404?say('This is gone, or you cannot open it.'):await refusal(response))
 return new DOMParser().parseFromString(await response.text(),'text/html')
}
// Some choices decide what a form asks next, and the server draws that. drawn
// gets the page again, and goes on trying when that fails. Without a word the
// form would look complete. last tells whether nobody chose again.
async function drawn(url,last){
 let told=''
 for(let wait=1000;last();wait=Math.min(wait*2,30000)){
  const response=await fetch(url,{headers:{Accept:'text/html'}}).catch(()=>null)
  if(!last())return null
  let why=''
  if(response?.ok&&!signedOut(response)){
   const text=await response.text().catch(()=>null)
   if(text!==null)return last()?new DOMParser().parseFromString(text,'text/html'):null
  }else if(response&&(signedOut(response)||response.status<=500))why=await refusal(response).catch(()=>'')
  // A refusal is told once. Signing in elsewhere can end it.
  if(why){if(why!==told)notice(told=why)}
  else if(wait>1000)notice(say('The next choices are not here yet. Trying again.'))
  await new Promise(done=>setTimeout(done,wait))
 }
 return null
}
// chosenSince tells whether a list has another choice than the server drew.
const chosenSince=at=>!!at?.options&&at.value!==(([...at.options].find(o=>o.defaultSelected)||at.options[0])?.value??'')
// cameBack tells that the browser fills in this page as it was before, beside
// choices that the server drew as at first.
const cameBack=()=>performance.getEntriesByType('navigation')[0]?.type==='back_forward'
const pageChanged=()=>notice(say('This page has changed. Load it again.'))
// drawing lets the part of a form wait that is drawn again. Afterwards the
// keyboard goes on from the choice, unless somebody is somewhere else by then.
function drawing(part,busy,box,focus){
 part.inert=busy;part.toggleAttribute('data-drawing',busy);part.setAttribute('aria-busy',String(busy))
 if(!busy&&focus&&(!document.activeElement||document.activeElement===document.body))one(focus,box)?.focus()
}
// Until the choices are there, the form shows less than it would send. Letters
// meant for it are no shortcuts of the page.
for(const kind of ['submit','click','keydown'])document.addEventListener(kind,e=>{
 if(kind==='keydown'){
  if(e.key.length>1||e.metaKey||e.ctrlKey||e.altKey||!document.activeElement||document.activeElement!==document.body||!one('[data-drawing]'))return
 }else{
  const form=kind==='submit'?e.target:e.target.closest?.('[data-rule-try]')?.form
  if(!form||!one('[data-drawing]',form))return
  notice(say('One moment, the next choices are on their way.'))
 }
 e.preventDefault();e.stopImmediatePropagation()
},true)
function records(){return all('[select] [data-key]').map(x=>x.matches('a')?x:one('a[href]',x)).filter(Boolean)}
// Keep independent drafts for forms that share a record action. Scoped to this tab and document.
const draftKey=form=>(form.getAttribute('id')||Array.from(form.elements,e=>e.name).join('/'))+'@'+form.action
document.addEventListener('reset',e=>{
 const form=e.target
 if(form.querySelector)one("[data-compare]",form)?.remove()
 if(form.action){drafts.delete(draftKey(form));delete form.dataset.dirty}
})
// A list of several choices is worth all of them.
const worth=x=>x.multiple?[...x.selectedOptions].map(o=>o.value).join():x.value
function restoreDrafts(main){
 for(const form of all('form',main)){
  const values=drafts.get(draftKey(form))
  if(values&&form.dataset?.calculate)restoreLines(form,values)
  if(values)for(const token of all('input[type=hidden]',form)){
   if(!/(^|_)version$/.test(token.name)||!values.has(token.name)||values.get(token.name)===token.value)continue
   const review=document.createElement('fieldset'),confirm=document.createElement('input'),label=document.createElement('label')
   review.dataset.compare=''
   review.setAttribute('role','alert')
   review.append(say('This record changed since you started editing.'))
   for(const input of all('input:not([type=hidden]),[data-picker] input[name],textarea,select',form)){
    if(!input.name||input.type==='file'||!values.has(input.name)||(input.multiple?values.getAll(input.name).filter(Boolean).join()===worth(input):values.get(input.name)===input.value))continue
    const line=document.createElement('p')
    line.textContent=say('{1} now reads {2}',input.labels?.[0]?.textContent.trim()||input.name,input.multiple&&[...input.selectedOptions].map(x=>x.text).join(', ')||input.selectedOptions?.[0]?.text||input.value||say('(empty)'))
    review.append(line)
   }
   confirm.type='checkbox';confirm.required=true
   label.append(confirm,' '+say('I compared this draft with the latest record'))
   const reset=document.createElement('button')
   reset.type='reset';reset.textContent=say('Use latest record')
   review.append(label,reset);form.prepend(review)
  }
  if(values)for(const input of all('input:not([type=hidden]),[data-picker] input[name],textarea,select',form)){
   if(input.name&&values.has(input.name)){
    if(input.type==='checkbox'||input.type==='radio')input.checked=values.getAll(input.name).includes(input.value)
    else if(input.type==='file')putFiles(input,values.getAll(input.name).filter(x=>x.name))
    else if(input.multiple){for(const o of input.options)o.selected=values.getAll(input.name).includes(o.value);input.dispatchEvent(new Event('bk-show'))}
    else input.value=values.get(input.name);form.dataset.dirty=''}
  }
 }
}
function remember(root=outlet){
 for(const form of all('form[data-dirty]',root)){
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
// A link can end at a part of the page, or at the form of an action.
function arrive(root,hash){
 let target
 try{target=one(hash,root)}catch{return}
 if(target?.matches('[popover]'))one('[popovertarget="'+target.getAttribute('id')+'"]',root)?.click()
 else target?.scrollIntoView()
}
document.addEventListener('DOMContentLoaded',()=>{if(/^#[a-z]\w*-\d+$/.test(location.hash))arrive(document,location.hash)})
// What the person fills in first: a field that shows and has no value yet.
const firstEmpty=form=>[...form.elements].find(x=>x.type!=='hidden'&&x.type!=='checkbox'&&!x.value&&!x.disabled&&x.matches('input,select,textarea')&&x.offsetParent)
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
  for(const b of all(arrows,dialog))b.disabled=index<0||!records()[index+Number(b.dataset.step)]
  const detail=new URL(url,location.href)
  if(/^\/[a-z][\w-]*\/[1-9][0-9]*$/.test(logicalPage(detail.pathname))){
   const hash='#record='+logicalPage(detail.pathname).slice(1)
   if(hash!==location.hash)history[dialog.open?'replaceState':'pushState'](null,'',hash)
  }
  if(!dialog.open)dialog.showModal()
  dialog.scrollTop=0
  if(detail.hash)arrive(outlet,detail.hash)
  shownRevision=revision
  document.dispatchEvent(new Event('bk-refresh'))
  // A form for a new record starts in its first empty field.
  const fresh=!detail.hash&&one('form[data-create="yes"]',main)
  if(fresh)firstEmpty(fresh)?.focus()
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
 const arrow=el.closest(arrows)
 if(arrow){step(Number(arrow.dataset.step));return}
 if(!dialog||el.closest('button,select,input,textarea,label,[data-folds]'))return
 const row=el.closest('[select] [data-key]')
 const link=el.closest('a[data-open]')||(row&&(row.matches('a')?row:one('a[href]',row)))
 if(!link)return
 e.preventDefault()
 if(!dialog.open){returnTo=link;index=records().indexOf(link)}
 show(link.href)
})
document.addEventListener('keydown',e=>{
 if(e.metaKey||e.ctrlKey||e.altKey||e.target.closest('input,select,textarea,[contenteditable],[popover]'))return
 if(dialog?.open&&['j','k'].includes(e.key))step(e.key==='j'?1:-1)
})
// A standalone record uses native navigation, so warn before leaving an unfinished note.
window.addEventListener('beforeunload',event=>{
 if(one('body > main[record] .note[data-dirty] textarea,form[data-dirty] textarea[data-mentions]')?.value||one('form:is([data-calculate],[data-letter],[data-week],[data-create])[data-dirty]:not([data-keep])')){
  event.preventDefault()
  event.returnValue=true
 }
})
// Files of a record go up at once, so nothing waits in their form.
document.addEventListener('input',e=>e.target.closest('form:not([data-files])')?.setAttribute('data-dirty',''))
// The browser points at a field it does not accept, so the field has to show.
document.addEventListener('invalid',e=>{for(let d=e.target.closest('details');d;d=d.parentElement.closest('details'))d.open=true},true)
// A choice that needs more than itself, such as a reason, opens the form that asks for it.
document.addEventListener('change',e=>{
 if(!e.target.matches('[data-submit]'))return
 const ask=e.target.selectedOptions?.[0]?.dataset.ask
 if(!ask)return e.target.form.requestSubmit()
 e.target.form.reset();e.target.form.removeAttribute('data-dirty')
 arrive(e.target.closest('main'),'#'+ask)
})

// A row link that has the focus gets it back after a refresh. Anything else waits.
// A link that opened another window does not hold back its part of this page.
document.addEventListener('click',e=>{
 const link=e.target.closest?.('a[target]:not([target=_self])')
 if(link)setTimeout(()=>link.blur())
})
const focused=node=>{const el=document.activeElement;return node.contains(el)&&!(el.matches('a[href]')&&el.closest('[data-key]')&&el===linkIn(el.closest('[data-key]')))}
// Parts marked data-fresh hold nothing a person edits, such as the messages above
// a draft. They change while the rest of the page waits, also in the side panel.
let shownRevision=0
function renew(root,next){
 for(const old of all('[data-fresh]',root)){
  const fresh=one('[data-fresh="'+old.dataset.fresh+'"]',next)
  if(fresh&&!old.isEqualNode(fresh)&&!one(':popover-open,:focus',old)){old.replaceWith(fresh);document.dispatchEvent(new Event('bk-refresh'))}
 }
}
async function refreshPanel(news){
 if(!one('[data-fresh]',outlet)){shownRevision=told;return}
 let rev=news?.rev
 if(!rev){
  const response=await fetch(service('/api/revision?since=')+shownRevision)
  rev=response.ok&&await response.json()
 }
 const url=stack.at(-1)
 if(!rev||rev===shownRevision)return
 shownRevision=rev
 const next=await page(url,undefined,true)
 if(dialog.open&&stack.at(-1)===url)renew(outlet,next)
}
// What somebody is writing stays on the page when a session ends. They sign in
// next to it and go on.
function signedOut(response){
 const at=response.headers.get('X-Sign-In')
 if(response.status!==401||!at)return false
 if(!one('body > [data-signin]')){
  const box=document.createElement('section'),text=document.createElement('p'),link=document.createElement('a')
  box.dataset.signin=box.dataset.outcome='';box.setAttribute('role','alert')
  text.textContent=say('You are signed out. What you were writing is still here.')
  link.href=at;link.target='_blank';link.textContent=say('Sign in')
  box.append(text,link);document.body.append(box)
 }
 return true
}
// Refresh server-rendered regions. Leave focused or unsaved controls alone.
async function refresh(force=false,news){
 let rev,version,changed
 if(news){
  rev=news.rev;version=String(news.model);changed=version===model&&heard?[...heard].join(','):null
 }else{
  const response=await fetch(service('/api/revision?since=')+revision)
  if(signedOut(response))return
  if(!response.ok)return
  one('body > [data-signin]')?.remove()
  rev=await response.json();version=response.headers.get('X-Catalog-Version')
  if(!force&&rev===revision&&version===model)return
  changed=!force&&model===version?response.headers.get('X-Changed-Resources'):null
 }
 if(rev<revision)return
 const known=heard
 // Parts beside the live one count too, such as a count in the navigation.
 const existing=all('main[live] [data-region]').length?all('[data-region]').filter(el=>!el.closest('dialog')):[]
 if(existing.length&&existing.every(el=>!affected(el,changed))){revision=rev;heard=new Set();return}
 const doc=await page(location.href,undefined,!force)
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
  if(!force&&(one('[data-dirty],:popover-open',current)||focused(current)||all('input[type=checkbox]:checked',current).some(b=>!b.defaultChecked)||one('[data-filter]',current)?.value)){defer=true;renew(current,fresh);continue}
  const x=current.scrollLeft,y=current.scrollTop
  const scroll=one('[data-scroll]',current)
  const offsets=scroll?[scroll.scrollLeft,scroll.scrollTop]:null
  // What somebody is still writing, such as a note, stays.
  if(force)remember(current)
  current.replaceWith(fresh)
  if(force){hydrateLines(fresh);restoreDrafts(fresh)}
  syncReferences(fresh)
  fresh.scrollLeft=x;fresh.scrollTop=y
  if(offsets)one('[data-scroll]',fresh)?.scrollTo(...offsets)
 }
 // What arrived while the page was on its way counts next time.
 if(!defer){revision=rev;model=version;if(known===heard&&told<=rev)heard=new Set()}
 document.dispatchEvent(new Event('bk-refresh'))
}
// Say what an action on several records did, and keep the refusals on screen.
function outcome(run){
 one('body > [data-outcome]')?.remove()
 const text=run.done.length+run.failed.length===1&&!run.failed[0]?.title&&run.failed.length?run.label:run.label+': '+say('{1} done',run.done.length)+(run.failed.length?', '+say('{1} not done',run.failed.length):'')
 const back=wayBack(run.undo)
 if(!run.failed.length)return notice(text,back)
 const box=document.createElement('section'),title=document.createElement('strong'),list=document.createElement('ul'),close=document.createElement('button')
 box.dataset.outcome='';box.setAttribute('role','alert')
 title.textContent=text
 for(const item of run.failed){const line=document.createElement('li');line.textContent=(item.title?item.title+': ':'')+item.reason;list.append(line)}
 close.type='button';close.textContent=say('Close');close.onclick=()=>box.remove()
 box.append(title,list,close)
 if(back){
  const undo=document.createElement('button')
  canUndo(back)
  undo.type='button';undo.textContent=say('Undo');undo.onclick=()=>{box.remove();stepBack(back)}
  box.append(' ',undo)
 }
 document.body.append(box)
}
// A form marked data-once can be sent again when no answer came. The server
// recognizes the key and does not save it a second time.
async function refusal(response){
 if(signedOut(response))return say('You are signed out. Sign in in another tab, then try this again.')
 const text=await response.text()
 // A whole page says what is wrong in its heading.
 if(/^text\/html/.test(response.headers?.get('Content-Type')))return one('main h1',new DOMParser().parseFromString(text,'text/html'))?.textContent.trim()||say('Something went wrong')
 return response.status===409&&/^revision conflict/.test(text)?say('This record changed. Reopen it and compare your draft before saving.'):text
}
async function send(url,body,form){
 const headers={Accept:'application/json','X-Undo':'yes'},once=form?.dataset&&'once' in form.dataset
 if(once)headers['Idempotency-Key']=form.sendKey||=Array.from(crypto.getRandomValues(new Uint32Array(4)),n=>n.toString(36)).join('-')
 for(let n=0;;n++){
  try{
   const response=await fetch(url,{method:'POST',body,headers})
   if(once&&response.status<500)delete form.sendKey
   return response
  }catch(error){
   if(!once)throw error
   if(n>2)throw Error(say('The server did not answer. Try again. It will not be saved twice.'))
   await new Promise(done=>setTimeout(done,500*2**n))
  }
 }
}
function inWords(text,name,label){
 text=text.trim();label=label||name.slice(4).replace(/_fk$/,'').replace(/_/g,' ')
 label=label[0].toUpperCase()+label.slice(1)
 const wrong=text.match(/^invalid [a-z][a-z0-9]{2}_\w+(?: on \w+ #\d+)?(?:: (.+?))?( on line \d+)?$/)
 if(wrong)return label+(wrong[2]||'')+' '+(wrong[1]||say('is not valid'))+'.'
 return text.replace(name,label).replace(/^./,x=>x.toUpperCase())
}
// The field that an error is about, and the error with the label of that field.
function about(form,text){
 const name=text.match(/\b[a-z][a-z0-9]{2}_[a-zA-Z0-9_]+\b/)?.[0]
 if(!name)return {said:text.replace(/^./,x=>x.toUpperCase())}
 const line=text.match(/\bline (\d+)\b/)?.[1]
 const control=line?one('[name$="['+(line-1)+']['+name+']"]',form):form.elements?.namedItem(name)
 return {control,said:inWords(text,name,(control?.getAttribute?.('aria-label')||control?.labels?.[0]?.firstChild?.textContent||'').trim())}
}
// Say what is wrong next to the field it is about.
function problem(form,error){
 let said=error.message.replace(/^(?![a-z][a-z0-9]{2}_)./,x=>x.toUpperCase())
 if(form?.querySelector){
  const {control,said:words}=about(form,error.message)
  said=words
  if(control?.focus){control.setAttribute('aria-invalid','true');control.addEventListener('input',()=>control.removeAttribute('aria-invalid'),{once:true})}
  const errorBox=one('[data-error]',form)||document.createElement('p')
  errorBox.dataset.error='';errorBox.setAttribute('role','alert');errorBox.textContent=said
  // In an open dialog the message belongs there, and not behind it.
  const place=one('dialog[open] [data-problem]',form)
  if(place){place.textContent=said;place.hidden=false}
  else if(control?.closest('label'))control.closest('label').after(errorBox)
  // Beside a value in a list it goes under what was typed, not over it.
  else if(form.classList?.contains('bk-inline'))form.append(errorBox)
  else form.prepend(errorBox)
 }
 notice(said)
}
// Forms with unsaved changes of the record that an action in the same place is
// about. The action would otherwise run on the record as it was.
const isAction=form=>/\/api\/actions\/[a-z_]+$/.test(form.action)&&!('each' in form.dataset)
const unsaved=form=>all('form:is([data-record],[data-week],[data-create=no])[data-dirty]',form.closest('main')||document).filter(f=>f!==form)
const shownAt=()=>dialog?.open&&stack.length?stack.at(-1):location.href
async function saveFirst(form,by){
 if(busy)return
 const edits=unsaved(form),wrong=edits.find(f=>!f.checkValidity())
 if(wrong){
  if(form.matches('[popover]:popover-open'))form.hidePopover()
  wrong.reportValidity()
  return notice(say('Finish your changes first. Nothing is saved yet.'))
 }
 busy=true;form.inert=true
 let at,version
 try{
  for(at of edits){
   const response=await send(at.action,new URLSearchParams(new FormData(at)),at)
   if(!response.ok)throw Error(await refusal(response))
   version=Object.entries(await response.json().catch(()=>({}))||{}).find(([key])=>/^[a-z][a-z0-9]{2}_version$/.test(key))?.[1]
   delete at.dataset.dirty;drafts.delete(draftKey(at))
  }
 }catch(error){
  if(form.matches('[popover]:popover-open'))form.hidePopover()
  return problem(at,error)
 }finally{form.inert=false;busy=false}
 try{
  // The record has a new version now. When the page offers the action no more,
  // the server says why.
  const id=form.elements.namedItem('id')?.value,next=all('form',await page(shownAt())).find(f=>f.getAttribute('action')===form.getAttribute('action')&&f.elements.namedItem('id')?.value===id)
  version=next?.elements.namedItem('version')?.value??version
  if(!next&&!version)throw Error(say('This is not possible for the record as it is now.'))
  const token=form.elements.namedItem('version')
  if(token&&version)token.value=version
 }catch(error){return keptEdits(form,error)}
 return submit(form.action,new URLSearchParams(new FormData(form,by)),form,by,true)
}
// The changes are saved and the action is refused. Show the saved record and
// keep the reason on the screen.
async function keptEdits(form,error){
 if(form.matches('[popover]:popover-open'))form.hidePopover()
 if(dialog?.open&&stack.length)await show(stack.at(-1),false)
 await refresh(true)
 outcome({label:say('Your changes are saved, but the next step was not done'),done:[],failed:[{title:'',reason:error.message}]})
}
document.addEventListener('beforetoggle',e=>{
 const form=e.target
 if(e.newState!=='open'||!form.matches('form[popover]')||!isAction(form))return
 let hint=one('[data-first]',form)
 const edits=unsaved(form).length
 if(edits&&!hint){
  hint=document.createElement('p');hint.dataset.first='';hint.setAttribute('role','status')
  let last=all('button',form).at(-1)
  while(last&&last.parentElement!==form)last=last.parentElement
  if(last)last.before(hint)
  else form.append(hint)
 }
 if(!hint)return
 hint.hidden=!edits
 hint.textContent=say('Your unsaved changes are saved first.')+('preview' in form.dataset?' '+say('The amounts here do not include them yet.'):'')
},true)
// A form marked data-flow is for one line after another, as in a chat. It is empty
// at once, so nobody waits for the server, and lines leave in the order they were
// written. A line that was refused comes back.
let sending=Promise.resolve()
function flow(url,body,form){
 const typed=all('textarea,input[type=text]',form).map(x=>[x,x.value]),files=chosen(form)
 one('[data-error]',form)?.remove()
 form.reset();delete form.dataset.dirty;drafts.delete(draftKey(form))
 const going=files.length&&onTheWay(form,files)
 sending=sending.then(async()=>{
  try{
   const response=await send(url,body,form)
   if(!response.ok)throw Error(await refusal(response))
   await refresh(true)
  }catch(error){
   for(const [x,value] of typed){x.value=value+(x.value?'\n'+x.value:'');x.dispatchEvent(new Event('input',{bubbles:true}))}
   if(files.length)pick(form,files)
   problem(form,error)
  }finally{going&&going.remove()}
 })
}
// What a form sent, with other values in some fields.
function undoing(url,body,change){
 const fields=new URLSearchParams([...body].filter(([,v])=>typeof v==='string'))
 for(const [k,v] of new URLSearchParams(change))fields.set(k,v)
 return{url,body:fields.toString()}
}
async function undoStep(back){
 try{
  const response=await send(back.url,new URLSearchParams(back.body))
  if(!response.ok)throw Error(await refusal(response))
  await refresh(true)
  notice(say('Taken back'))
 }catch(error){notice(error.message)}
}
async function submit(url,body,form,by,first){
 if(form&&'flow' in form.dataset)return flow(url,body,form)
 if(busy)return
 busy=true
 if(form)form.inert=true
 try{
  const response=await send(url,body,form)
  if(!response.ok)throw Error(await refusal(response))
  if(response.headers?.get('X-Offline'))return await keptHere(form,response)
  form?.closest?.('dialog.bk-ask')?.close()
  if(form?.matches?.('[popover]:popover-open'))form.hidePopover()
  if(form){if(form.querySelector)one('[data-error]',form)?.remove();delete form.dataset.dirty;drafts.delete(draftKey(form));if(form.dataset?.keep){clearTimeout(form.keeping);sessionStorage.removeItem(keepKey(form))}}
  if(form?.matches('[data-report]')){
   form.reset()
   form.closest('[popover]')?.hidePopover()
   notice(say('Feedback submitted'))
   return
  }
  if(form&&'each' in form.dataset){
   const run=await response.json()
   form.closest('[popover]')?.hidePopover()
   await refresh(true)
   outcome(run)
   return
  }
  // A new company has an address of its own.
  if(form&&'visit' in form.dataset){
   form.removeAttribute('data-dirty')
   location.assign((await response.json()).address+form.dataset.visit)
   return
  }
  // Signing in at a provider of mail goes on at the provider.
  if(form&&'away' in form.dataset){
   const {away}=await response.json()
   if(/^https?:\/\//.test(away)){form.removeAttribute('data-dirty');location.assign(away)}
   return
  }
  if(form&&'leave' in form.dataset){
   const saved=await response.json()
   if(form.dataset.said!=='')sessionStorage.setItem('bk-said',form.dataset.said||say('Saved'))
   form.removeAttribute('data-dirty')
   // The next page beside the work opens the same conversation, also when this
   // one is not there yet.
   if(helperIn&&helperKept()!==null)helperKeep(new URL(saved.href,location.href).searchParams.get('chat')||'')
   location.assign(pageBase+saved.href+(form.dataset.leave||''))
   return
  }
  // data-undo names the fields that take the step back.
  const back=form?.dataset?.undo&&(by?.dataset?.undo??form.dataset.undo)&&undoing(url,body,by?.dataset?.undo??form.dataset.undo)
  // A form can name the page that comes next, such as an empty one for the
  // following customer. {id} stands for the record.
  const next=by?.dataset?.next??form?.dataset?.next
  if(next!==undefined){
   const saved=await response.json(),id=Object.entries(saved).find(([key])=>/^[a-z][a-z0-9]{2}_id$/.test(key))
   forgetKept(form)
   const said=by?.dataset?.said??form?.dataset.said
   if(said)sessionStorage.setItem('bk-said',said)
   if(back)sessionStorage.setItem('bk-undo',JSON.stringify(back))
   location.assign(pageBase+next.replace('{id}',id?.[1]||''))
   return
  }
  if(form?.dataset.create==='yes'&&('then' in form.dataset||!dialog?.open)){
   const saved=await response.json(),id=Object.entries(saved).find(([key])=>/^[a-z][a-z0-9]{2}_id$/.test(key))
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
   const top=dialog.scrollTop
   await show(stack.at(-1),false)
   dialog.scrollTop=top
  }
  // The form is empty again for the next one, also when the cursor is in it.
  if(form&&'reset' in form.dataset){form.reset();if(form.contains(document.activeElement))document.activeElement.blur()}
  await refresh(true)
  // What just arrived in the same form can take the next line at once.
  if(form)form.inert=false
  if(form?.dataset.again)one('#'+CSS.escape(form.dataset.again)+' textarea',dialog?.open?dialog:document)?.focus({preventScroll:true})
  const way=back?()=>undoStep(back):wayBack((await response.json().catch(()=>null))?.undo)
  if(form?.dataset.said!=='')notice(by?.dataset?.said||form?.dataset.said||say('Saved'),way)
  else if(way)canUndo(way)
 }catch(error){
  if(first)return await keptEdits(form,error)
  problem(form,error)
 }
 finally{if(form)form.inert=false;busy=false}
}
// A form marked data-plain is sent by the browser itself, such as one with a password.
document.addEventListener('submit',e=>{
 const form=e.target
 if(form.method!=='post'||'plain' in form.dataset)return
 e.preventDefault()
 const body=form.enctype==='multipart/form-data'?new FormData(form,e.submitter):new URLSearchParams(new FormData(form,e.submitter))
 if(isAction(form)&&unsaved(form).length)return saveFirst(form,e.submitter)
 // The rows that somebody picked go along as well.
 if('picked' in form.dataset)for(const box of picked(form.closest('[data-collection]')||document))body.append('rows',box.value)
 if(form.dataset.each)for(const box of picked(form.closest('[data-collection]'),form.dataset.each))body.append('_rows',box.value)
 submit(form.action,body,form,e.submitter)
})
// A form marked data-keep survives a reload and a visit to another page. It
// stays in this tab.
const keepKey=form=>'bk-kept-'+form.dataset.keep+pageBase
function forgetKept(form){if(form?.dataset?.keep){clearTimeout(form.keeping);form.sent=true;sessionStorage.removeItem(keepKey(form))}}
document.addEventListener('input',e=>{
 const form=e.target.form
 if(!form?.dataset.keep)return
 clearTimeout(form.keeping)
 form.keeping=setTimeout(()=>keep(form),200)
})
function keep(form){
 if(form.sent||!form.isConnected)return
 const list=[]
 for(const input of form.elements)if(input.name&&!/(^|_)version$/.test(input.name)&&(!/checkbox|radio/.test(input.type)||input.checked)&&!/submit|file/.test(input.type)){
  const chosen=input.closest('[data-picker]')&&one('select',input.closest('[data-picker]'))
  list.push([input.name,input.value,chosen?.selectedOptions[0]?.text||''])
 }
 try{sessionStorage.setItem(keepKey(form),JSON.stringify(list))}catch{/* It stays on the page. */}
}
window.addEventListener('pagehide',()=>{for(const form of all('form[data-keep][data-dirty]'))keep(form)})
document.addEventListener('DOMContentLoaded',()=>{
 for(const form of all('form[data-keep]')){
  let list
  try{list=JSON.parse(sessionStorage.getItem(keepKey(form)))}catch{/* Start empty. */}
  if(!Array.isArray(list)||!list.length)continue
  const values=new FormData()
  for(const [name,value] of list)values.append(name,value)
  form.dataset.dirty=''
  restoreLines(form,values)
  for(const [name,value,text] of list){
   const input=form.elements.namedItem(name),box=input?.closest?.('[data-picker]')
   if(box)box.dispatchEvent(new CustomEvent('bk-choose',{detail:{id:value,name:text}}))
   else if(input&&/checkbox|radio/.test(input.type))input.checked=true
   else if(input&&'value' in input)input.value=value
  }
 }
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
 const rail=lane.closest('[data-rail]')||lane.parentElement,box=rail.getBoundingClientRect()
 if(e.clientX>box.right-45)rail.scrollLeft+=28
 if(e.clientX<box.left+45)rail.scrollLeft-=28
})
document.addEventListener('drop',e=>{
 const lane=e.target.closest('[data-lane]')
 if(!drag||!lane)return
 e.preventDefault()
 if(lane.contains(drag))return
 if(lane.dataset.ask){
  // A lane can name several steps. The first one that this record can take opens.
  const [form,...others]=lane.dataset.ask.split(' ').map(x=>'#'+x+'-'+drag.dataset.key)
  show(linkIn(drag).href+form).then(()=>{
   if(one(form,outlet))return
   const other=others.find(x=>one(x,outlet))
   if(other)arrive(outlet,other)
   else notice(say('This is not possible for this record now.'))
  })
 }
 else submit(drag.dataset.action,new URLSearchParams([[drag.dataset.version,drag.dataset.revision],[lane.dataset.field,lane.dataset.lane],...new URLSearchParams(lane.dataset.with||''),...new URLSearchParams(drag.dataset.also||'')]))
})
document.addEventListener('dragend',()=>{drag=null;for(const el of all('.over'))el.classList.remove('over')})

// One press answers every question of a form that has no answer yet. Those that
// somebody answered stay as they are.
document.addEventListener('click',e=>{
 const button=e.target.closest('[data-answers]')
 if(!button?.form)return
 const open=all('input[type=radio]',button.form).filter(x=>x.value===button.dataset.answers&&!x.disabled&&!all('input[type=radio]',button.form).some(y=>y.name===x.name&&y.checked))
 for(const x of open){
  x.checked=true
  for(const type of ['input','change'])x.dispatchEvent(new Event(type,{bubbles:true}))
 }
})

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
// A row can stand in more than one group, and counts once.
const once=boxes=>{const seen=new Set();return boxes.filter(b=>!b.value||!seen.has(b.value)&&seen.add(b.value))}
const picked=(root,action)=>once(all('[data-pick]:checked',root)).filter(box=>!action||box.dataset.runs?.split(' ').includes(action))
let lastPick
// Shift and a click select every row in between.
document.addEventListener('click',e=>{
 const box=e.target
 if(!box.matches('[data-pick]'))return
 const boxes=all('[data-pick]:not(:disabled)',box.closest('[data-collection]')).filter(b=>!b.closest('[data-folded]')),from=boxes.indexOf(lastPick),to=boxes.indexOf(box)
 if(e.shiftKey&&from>=0)for(const b of boxes.slice(Math.min(from,to),Math.max(from,to)+1))b.checked=box.checked
 lastPick=box
})
function selection(root){
 const boxes=once(all('[data-pick]:not(:disabled)',root))
 const checked=picked(root).length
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
 // A link that this person cannot open has no address.
 for(const link of all('a[data-rows][href]',root)){
  const url=new URL(link.href)
  url.searchParams.set('rows',picked(root).map(b=>b.value.split(':')[0]).join(','))
  link.href=url
 }
 for(const link of all('a[data-export-picked][href]',root)){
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
 if(e.target.matches('[data-pick-all]'))for(const b of all('[data-pick]:not(:disabled)',root))b.checked=e.target.checked&&!b.closest('[data-folded]')
 else if(e.target.matches('[data-pick]')){
  for(const b of all('[data-pick]:not(:disabled)',root))if(b.value===e.target.value&&!b.closest('[data-folded]'))b.checked=e.target.checked
 }
 selection(root)
})
// Groups of rows that somebody folded stay folded while they work on.
const foldKey=group=>'fold:'+location.pathname+'?'+new URLSearchParams(location.search).get('group')+'='+group.dataset.group
function fold(group,folded){
 group.toggleAttribute('data-folded',folded)
 one('[data-fold]',group)?.setAttribute('aria-expanded',String(!folded))
}
document.addEventListener('click',e=>{
 const group=e.target.closest('[data-fold]')?.closest('[data-group]')
 if(!group)return
 const folded=!group.hasAttribute('data-folded'),root=group.closest('[data-collection]')
 fold(group,folded)
 try{if(folded)sessionStorage.setItem(foldKey(group),'1');else sessionStorage.removeItem(foldKey(group))}catch{}
 // Nobody should change records that are out of sight.
 if(folded)for(const b of all('[data-pick]:checked',group))b.checked=false
 if(root)selection(root)
})
// Shift and a click on the head of a column keeps the other fields to sort by.
document.addEventListener('click',e=>{
 const also=e.shiftKey&&e.target.closest('a[data-also]')
 if(!also)return
 e.preventDefault();e.stopPropagation()
 location.assign(also.dataset.also)
},true)
// Type in a long menu to find an entry.
document.addEventListener('input',e=>{
 if(!e.target.matches('[data-narrow]'))return
 const words=plainWords(e.target.value),list=e.target.closest('[popover],dialog,form,[data-narrows]')
 for(const item of all('[data-entry]',list))item.hidden=!words.every(w=>plainWords(item.dataset.entry).join(' ').includes(w))
})
document.addEventListener('keydown',e=>{
 if(!e.target.matches?.('[data-narrow]'))return
 if(e.key==='Escape'){e.preventDefault();e.target.closest('[popover]')?.hidePopover()}
 if(e.key!=='Enter')return
 e.preventDefault()
 const first=all('[data-entry]',e.target.closest('[popover],dialog,form,[data-narrows]')).find(x=>!x.hidden)
 const go=first&&(first.matches('a,summary')?first:one('summary,a,input',first))
 if(first)go.click()
})
const plainWords=text=>text.toLowerCase().normalize('NFD').replace(/\p{M}/gu,'').split(/\s+/).filter(Boolean)
// A record can have many buttons. data-keep leaves the next step and that many
// others in sight, and puts the rest under More. Several buttons can be a next
// step. They all stay, and take the places of the others.
function gather(){
 for(const box of all('[data-keep]:not([data-gathered])')){
  box.dataset.gathered=''
  // Buttons can sit in components of their own.
  const flat=x=>x.localName.includes('-')?[...x.children].flatMap(flat):[x]
  const items=[...box.children].flatMap(flat).filter(x=>x.matches('a[href],button,form:not([popover])')&&!x.matches('[data-stay]')&&!x.hidden)
  const menu=one('[popover][data-more]',box),opener=menu&&items.find(x=>x.getAttribute('popovertarget')===menu.id)
  const steps=items.filter(x=>x.matches('.primary,[data-step],:has(.primary,[data-step])')),most=items.filter(x=>!steps.includes(x)&&x!==opener)
  // What is marked data-rare goes under More before the others do.
  const others=[...most.filter(x=>!x.matches('[data-rare]')),...most.filter(x=>x.matches('[data-rare]'))]
  const keep=Math.max(Number(box.dataset.keep)+1-steps.length,0),rest=others.slice(keep)
  if(!rest.length||rest.length<2&&!menu)continue
  let list=menu,button=opener
  if(!list){
   list=document.createElement('div');list.popover='auto';list.dataset.more='';list.className='actionbox moreacts'
   list.id='more-'+(gather.count=(gather.count||0)+1)
   button=document.createElement('button');button.type='button';button.className='outline';button.setAttribute('popovertarget',list.id)
   button.textContent=document.documentElement.dataset.more||say('More')
  }
  list.append(...rest)
  const last=items.filter(x=>others.includes(x)&&others.indexOf(x)<keep).at(-1)
  if(last)last.after(button);else box.append(button)
  button.after(list)
 }
}
// Light, dark or like the device: data-theme-choice sets it for this browser.
function dress(){
 const now=document.documentElement.dataset.theme||''
 for(const b of all('[data-theme-choice]'))b.setAttribute('aria-pressed',String(b.dataset.themeChoice===now))
}
document.addEventListener('click',e=>{
 const choice=e.target.closest('[data-theme-choice]')?.dataset.themeChoice
 if(choice===undefined)return
 document.cookie='bk_theme='+choice+';path=/;samesite=lax;max-age='+(choice?31536000:0)
 if(choice)document.documentElement.dataset.theme=choice;else delete document.documentElement.dataset.theme
 dress()
})
document.addEventListener('bk-refresh',dress)
document.addEventListener('DOMContentLoaded',dress)
document.addEventListener('bk-refresh',gather)
document.addEventListener('DOMContentLoaded',gather)
function hydrateCollections(){
 for(const group of all('[data-group]'))try{if(sessionStorage.getItem(foldKey(group)))fold(group,true)}catch{}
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
// The command menu lists what can be done with the record at hand, what can be
// created, where to go, and the records that match what is typed.
const ask=(path,signal)=>fetch(service('/api/commands?')+path,{signal,headers:{Accept:'application/json'}}).then(r=>r.ok?r.json():Promise.reject(Error(say('Unavailable'))))
function recordAt(href){
 const url=href&&new URL(href,location.href),m=url&&url.origin===location.origin&&/^\/([a-z][\w-]*)\/([1-9][0-9]*)$/.exec(logicalPage(url.pathname))
 return m&&{resource:m[1],id:Number(m[2]),href:url.pathname}
}
// The record in the side panel, on this page, or in the row the keys are on.
function atHand(){
 if(dialog?.open)return recordAt(stack.at(-1))
 return recordAt(location.href)||(place.row?.isConnected?recordAt(one('a[href]',place.row)?.href||place.row.href):null)
}
// Actions keep the form of their page. One without a form there gets a small one.
async function act(command,record){
 const find=()=>all('[popovertarget="'+command.name+'-'+record.id+'"]').find(b=>b.checkVisibility?.()??b.offsetParent)
 let button=find()
 const asks=command.own||command.event||command.fields.some(f=>f.type!=='hidden')
 if(!button&&asks&&dialog&&!recordAt(location.href)&&!(dialog.open&&recordAt(stack.at(-1))?.href===record.href)){
  await show(new URL(record.href,location.href).href)
  if(!dialog.open)return
  button=find()
 }
 // The form opens beside its button, which can be further down the page.
 if(button){button.scrollIntoView({block:'center'});return button.click()}
 if(command.own){location.assign(recordAt(location.href)?.href===record.href?pageBase+'/help?resource='+record.resource+'&id='+record.id:record.href+'?run='+command.name);return}
 const box=document.createElement('dialog'),form=document.createElement('form'),title=document.createElement('strong'),text=document.createElement('p')
 box.className='bk-ask';form.method='post';form.action=service('/api/actions/')+command.name
 title.textContent=command.label;text.textContent=command.description;form.append(title,text)
 const hidden=(name,value)=>{const input=document.createElement('input');input.type='hidden';input.name=name;input.value=value;form.append(input)}
 hidden('id',record.id);hidden('version',record.version)
 for(const field of [...command.fields,...command.event?[{name:'message',label:say('Details'),type:'text'}]:[]]){
  if(field.type==='hidden'){hidden(field.name,field.value);continue}
  const label=document.createElement('label'),input=document.createElement(field.choices?.length?'select':field.type==='text'?'textarea':'input')
  if(field.choices?.length)for(const c of field.choices)input.add(new Option(c,c))
  else if(field.type!=='text')input.type={number:'number',integer:'number',date:'date'}[field.type]||'text'
  if(field.type==='number')input.step='any'
  input.name=field.name;input.required=!field.optional
  if(field.value)input.value=field.value
  label.append(field.label,input);form.append(label)
 }
 const foot=document.createElement('footer'),back=document.createElement('button'),go=document.createElement('button')
 back.type='button';back.textContent=say('Not now');back.onclick=()=>box.close();go.textContent=command.label;go.dataset.go=''
 foot.append(back,go);form.append(foot);box.append(form);document.body.append(box)
 box.onclose=()=>box.remove()
 box.showModal()
 if(!one('label',form))go.focus()
}
// A link can open the form of an action: /orders/9?run=release_order
async function runFromAddress(){
 const url=new URL(location.href),name=url.searchParams.get('run'),record=recordAt(location.href)
 if(!name||!record)return
 url.searchParams.delete('run');history.replaceState(null,'',url)
 try{
  const found=await ask('resource='+record.resource+'&id='+record.id),command=found.actions.find(x=>x.name===name)
  if(!command)return
  if(command.reason)notice(command.label+': '+command.reason)
  else act(command,{...found.record,href:record.href})
 }catch{/* The page still shows its own buttons. */}
}
function installCommands(){
 if(!one('[data-commands]'))return
 const reveal=()=>all('[data-commands]').forEach(b=>b.hidden=false)
 reveal();document.addEventListener('bk-refresh',reveal)
 const popup=document.createElement('dialog')
 popup.className='bk-commands'
 popup.setAttribute('aria-label',say('Commands and search'))
 popup.innerHTML='<input type="search" role="combobox" aria-expanded="true" aria-controls="bk-options" autofocus autocomplete="off"><div class="bk-options" id="bk-options" role="listbox"></div><footer><span></span><span></span><span></span></footer>'
 document.body.append(popup)
 const search=one('input',popup),options=one('.bk-options',popup)
 search.ariaLabel=say('Type a command, a number or a name');search.placeholder=search.ariaLabel+'…'
 all('footer span',popup).forEach((b,i)=>b.textContent=[say('↑↓ to move'),say('Enter to choose'),say('Esc to close')][i])
 const spoken=document.createElement('span')
 spoken.setAttribute('role','status');spoken.className='bk-sr';popup.append(spoken)
 const globalSearch=one('a[data-commands][href]')
 let items=[],remote=[],created=[],record=null,actions=[],cursor=0,lookup,shown=[],opened=0,making=false
 function queryAll(){
  lookup?.abort()
  const q=search.value.trim()
  if(!q){remote=[];return}
  const ctl=lookup=new AbortController()
  setTimeout(async()=>{
   if(ctl.signal.aborted||!popup.open)return
   try{
    const found=await ask('q='+encodeURIComponent(q),ctl.signal)
    if(ctl.signal.aborted||!popup.open)return
    const known=new Set(found.records.map(x=>x.resource+x.id))
    const said=(found.messages||[]).filter(x=>x.href).map(x=>({group:say('In messages'),label:x.text,hint:x.name+' · '+x.title,href:new URL(pageBase+x.href,location.href).href,open:()=>location.assign(pageBase+x.href)}))
    const mails=(found.mails||[]).filter(x=>x.href).map(x=>({group:say('In emails'),label:x.title,hint:x.name+' · '+x.text,href:new URL(pageBase+x.href,location.href).href,open:()=>location.assign(pageBase+x.href)}))
    const within=(found.texts||[]).filter(x=>x.href&&!known.has(x.resource+x.id)).map(x=>({group:say('In the text'),label:x.title,hint:x.text,href:new URL(pageBase+x.href,location.href).href,open:()=>location.assign(pageBase+x.href)}))
    remote=found.records.filter(x=>x.href).map(x=>({group:say('Records'),label:x.title===x.noun+' #'+x.id?x.noun:x.title,hint:[x.number,x.noun,x.party].filter(Boolean).join(' · '),href:new URL(pageBase+x.href,location.href).href,open:()=>location.assign(pageBase+x.href)})).concat(within,said,mails)
    render()
   }catch{/* The full search link remains available. */}
  },120)
 }
 popup.addEventListener('close',()=>lookup?.abort())
 function move(i){
  cursor=Math.max(0,Math.min(i,shown.length-1))
  shown.forEach((el,j)=>{el.toggleAttribute('data-current',j===cursor);el.setAttribute('aria-selected',String(j===cursor))})
  const now=shown[cursor]
  if(now)search.setAttribute('aria-activedescendant',now.id)
  else search.removeAttribute('aria-activedescendant')
  spoken.textContent=now?now.textContent+' · '+(cursor+1)+' of '+shown.length:say('No matches')
  if(cursor===0)options.scrollTop=0
  now?.scrollIntoView({block:'nearest'})
 }
 // Every typed word has to occur. A label that starts with the words comes first.
 function fits(item,words){
  const text=(item.label+' '+(item.hint||'')+' '+(item.also||'')).toLowerCase()
  if(!words.every(w=>text.includes(w)))return 0
  return item.label.toLowerCase().startsWith(words.join(' '))?2:1
 }
 function render(){
  options.replaceChildren();shown=[]
  const q=search.value.trim(),words=q.toLowerCase().split(/\s+/).filter(Boolean)
  const mine=actions.filter(x=>q?fits(x,words):!x.reason).map(x=>({...x,group:record.number+(record.title.endsWith('#'+record.id)?'':' · '+record.title)}))
  const chosen=all('[data-when]').filter(b=>!b.hidden&&b.closest('[data-selection]')&&!b.closest('[data-selection]').hidden).map(b=>({group:say('Selected rows'),label:b.textContent.trim().replace(/\s+/g,' '),open:()=>b.click()}))
  let found=making&&!q?created:[...chosen,...mine,...items,...q?created:created.slice(0,6)]
  const known=new Set(remote.map(x=>x.href))
  if(q)found=found.filter(x=>fits(x,words)&&!known.has(x.href)).sort((x,y)=>(x.reason?1:0)-(y.reason?1:0)||fits(y,words)-fits(x,words))
  // Best matches first, but one heading for each group.
  const groups=[...new Set(found.map(x=>x.group))]
  found=groups.flatMap(g=>found.filter(x=>x.group===g).slice(0,q?12:40))
  const at=found.findIndex(x=>x.group===say('Go to'))
  found.splice(at<0||/\d/.test(q)?0:found.length,0,...remote)
  if(q&&helperButton())found.push({group:say('Assistant'),label:say('Ask the assistant: “{1}”',q),open:()=>helperAsk(q)})
  if(q&&globalSearch)found.push({group:say('Search'),label:say('Search all records for “{1}”',q),open:()=>{
   const url=new URL(globalSearch.href);url.searchParams.set('q',q);location.assign(url.href)
  }})
  let group
  for(const item of found){
   if(item.group!==group){const h=document.createElement('div');h.className='bk-group';h.setAttribute('role','presentation');h.textContent=group=item.group;options.append(h)}
   const b=document.createElement('button'),name=document.createElement('span')
   b.type='button';b.id='bk-option-'+shown.length;b.tabIndex=-1;b.setAttribute('role','option');name.textContent=item.label;b.append(name)
   if(item.reason||item.hint){const hint=document.createElement('small');hint.textContent=item.reason||item.hint;b.append(hint)}
   if(item.reason)b.setAttribute('aria-disabled','true')
   b.onclick=()=>{if(item.reason)return;popup.close();item.open()}
   options.append(b);shown.push(b)
  }
  if(!shown.length)options.textContent=making&&!q?say('One moment…'):say('No matches')
  move(0)
 }
 async function load(turn,at){
  try{
   const found=await ask(at?'resource='+at.resource+'&id='+at.id:'')
   if(turn!==opened||!popup.open)return
   record=found.record?{...found.record,href:at.href}:null
   actions=found.actions.map(x=>({...x,open:()=>act(x,record)}))
   created=found.create.map(x=>({group:say('Create'),label:x.label,open:()=>location.assign(pageBase+x.href)}))
   render()
   if(making&&!created.length){making=false;render()}
  }catch{making=false;render()}
 }
 function open(create){
  making=create===true;search.value='';remote=[];actions=[];record=null
  const list=pinned(),url=viewURL(location.href),at=atHand()
  const about=subjects()
  items=(about?.keys||[]).map(k=>({group:about.ids.length>1?say('Change {1} records',about.ids.length):say('Change'),label:say('Change {1}…',k.label.toLowerCase()),hint:k.key.toUpperCase(),open:()=>pickFor(about,k)}))
  const seen=new Set()
  if(url)seen.add(new URL(url,location.href).href)
  for(const v of list)items.push({group:say('Go to'),label:v,hint:say('Pinned'),open:()=>location.assign(v)})
  for(const a of [...all('nav a[href],workspace-nav a[href]'),...records(),...all('[data-collection] [data-item] a[href],a[data-item][href],a.line[href]')]){
   if(a.matches('[data-commands]')||a.closest('dialog')||seen.has(a.href)||a.origin!==location.origin)continue
   seen.add(a.href)
   const count=one('b',a)?.textContent.trim(),label=(a.innerText||a.title||a.pathname).trim().replace(/\s+/g,' ')
   const onPage=!!a.closest('[data-key],[data-item]')||a.matches('a.line')
   items.push({group:onPage?say('On this page'):say('Go to'),label:count&&label.endsWith(count)?label.slice(0,-count.length).trim():label,hint:count,also:a.title,open:()=>a.click()})
  }
  const feedback=one('workspace-nav .report-link')
  if(feedback)items.push({group:say('More'),label:say('Feedback'),open:()=>feedback.click()})
  for(const [label,path] of [[say('Operations'),'/platform'],[say('Definition graph'),'/studio']])if(!seen.has(location.origin+pageBase+path))items.push({group:say('More'),label,open:()=>location.assign(pageBase+path)})
  if(url)items.push({group:say('More'),label:list.includes(url)?say('Unpin this view'):say('Pin this view'),hint:url,open:()=>{
   try{localStorage.setItem(viewStore,JSON.stringify(list.includes(url)?list.filter(x=>x!==url):[url,...list].slice(0,30)));notice(say('Saved on this device'))}catch{notice(say('Local storage is unavailable'))}
  }})
  if(helperButton())items.push({group:say('More'),label:say('Assistant beside the page'),hint:'⌘ J',open:()=>helperOpen()})
  items.push({group:say('More'),label:say('Keyboard shortcuts'),hint:'?',open:shortcuts})
  document.dispatchEvent(new Event('bk-search'));popup.showModal();render();search.focus()
  load(++opened,at)
 }
 search.oninput=()=>{render();queryAll()}
 search.onkeydown=e=>{
  if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();move(cursor+(e.key==='ArrowDown'?1:-1))}
  if(e.key==='Enter'){e.preventDefault();shown[cursor]?.click()}
  if(e.key==='Escape'){e.preventDefault();popup.close()}
 }
 popup.onclick=e=>{if(e.target===popup)popup.close()}
 document.addEventListener('click',e=>{if(e.target.closest('[data-commands]')&&!e.ctrlKey&&!e.metaKey){e.preventDefault();open()}})
 document.addEventListener('keydown',e=>{if((e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();if(popup.open)popup.close();else open()}})
 // C on a page without a button for it asks what to make.
 document.addEventListener('bk-create',()=>open(true))
}

// Keys in a list. The row at hand is the one whose link has the focus, so
// Enter, screen readers and the side panel need nothing else.
const place={row:null,key:'',index:0}
const rowsAt=()=>all('[data-collection] [data-key],[select] [data-key]').filter(x=>!x.closest('dialog')&&x.offsetParent&&(x.matches('a[href]')||one('a[href]',x)))
const linkIn=row=>row.matches('a[href]')?row:one('a[href]',row)
function settle(row){
 place.row=row;place.key=row.dataset.key;place.index=rowsAt().indexOf(row)
}
document.addEventListener('focusin',e=>{
 const row=e.target.closest?.('[data-key]')
 if(row&&!row.closest('dialog'))settle(row)
})
function stand(row){
 if(!row)return
 settle(row);linkIn(row).focus({preventScroll:true});row.scrollIntoView({block:'nearest'})
}
// A refresh replaces the rows. Stay on the record, or on the one that took its place.
document.addEventListener('bk-refresh',()=>{
 if(!place.key||place.row?.isConnected||dialog?.open||document.activeElement!==document.body)return
 const rows=rowsAt()
 stand(rows.find(x=>x.dataset.key===place.key)||rows[Math.min(place.index,rows.length-1)])
})
function shortcuts(){
 const box=document.createElement('dialog'),title=document.createElement('strong'),list=document.createElement('dl'),close=document.createElement('button')
 box.className='bk-ask bk-keys';title.textContent=say('Keyboard shortcuts')
 const rows=rowsAt().length>0,own=new Map(all('[data-hotkey]').filter(x=>!x.closest('dialog')).map(x=>[x.dataset.hotkey,x.getAttribute('aria-label')||x.title||x.textContent.trim()]))
 const pressed=new Map(all('[data-press]').filter(x=>x.offsetParent&&!x.closest('dialog,[popover]')).map(x=>[x.dataset.press,x.title||x.getAttribute('aria-label')||x.textContent.trim()]))
 for(const [key,text] of [['⌘ K',say('Commands and search')],...helperButton()?[['⌘ J',say('Assistant beside the page')]]:[],...rows?[['J K',say('Next and previous row')],['Enter',say('Open the row')]]:[],...one('[data-pick]')?[['X',say('Select the row')]]:[],...one('[data-key][data-edits]:not([data-edits=""])')?[['E',say('Edit the row, and Tab to the next field')],['← →',say('Go from value to value, Enter edits')]]:[],...(subjects()?.keys||[]).map(k=>[k.key,say('Change: {1}',k.label)]),...own,...pressed,...quickSearch()?[['/',say('Search this list')]]:[],...createLink()||one('[data-commands]')&&!pressed.has('c')&&!own.has('c')?[['C',say('Create a record')]]:[],...dialog?[['J K',say('Next and previous record in the side panel')]]:[],[say('Esc'),say('Close')],['?',say('This list')]]){
  const line=document.createElement('div'),dt=document.createElement('dt'),dd=document.createElement('dd')
  for(const k of key.split(' ')){const kbd=document.createElement('kbd');kbd.textContent=k.length===1?k.toUpperCase():k;dt.append(kbd)}
  dd.textContent=text;line.append(dt,dd);list.append(line)
 }
 close.type='button';close.textContent=say('Close');close.onclick=()=>box.close()
 box.append(title,list,close);document.body.append(box);box.onclose=()=>box.remove()
 box.onclick=e=>{if(e.target===box)box.close()}
 box.showModal()
}
const quickSearch=()=>all('main input[type=search],main [data-filter]').find(x=>x.offsetParent&&!x.closest('dialog,[popover]'))
const createLink=()=>all('a[href*="/create?"],a[href*="?new=yes"],a[href*="&new=yes"]').find(x=>x.offsetParent&&!x.closest('dialog,[popover]'))
// A box that a key opens takes the focus, so that the keyboard goes on in it.
const pressed=button=>{
 button.click()
 const box=button.popoverTargetElement
 if(box?.matches(':popover-open')&&!box.contains(document.activeElement))all('input:not([type=hidden]),select,textarea,button,a[href]',box).find(x=>x.offsetParent&&!x.disabled)?.focus()
}
document.addEventListener('keydown',e=>{
 if(e.ctrlKey||e.metaKey||e.altKey||e.defaultPrevented||e.isComposing)return
 if(e.target.closest?.('input:not([type=checkbox]),select,textarea,[contenteditable],[popover]')||one('dialog[open]')||one(':popover-open'))return
 const key=e.key.length===1?e.key.toLowerCase():e.key,rows=rowsAt(),row=place.row?.isConnected?place.row:null
 const done=run=>{e.preventDefault();run()}
 if(key==='?')return done(shortcuts)
 if(key==='/'&&quickSearch())return done(()=>quickSearch().select())
 if(key==='c'&&createLink())return done(()=>createLink().click())
 if((key==='j'||key==='k')&&rows.length){
  const at=row?rows.indexOf(row):-1
  return done(()=>stand(rows[at<0?0:Math.max(0,Math.min(rows.length-1,at+(key==='j'?1:-1)))]))
 }
 // A letter of the page itself. A row at hand that knows the letter goes first.
 const press=!row||!one('[data-hotkey="'+key+'"]',row)?all('[data-press]').find(x=>x.dataset.press===key&&x.offsetParent&&!x.disabled&&!x.closest('dialog,[popover]')):null
 if(press)return done(()=>press.matches('textarea,input,[contenteditable]')?press.focus():pressed(press))
 if(key==='c'&&!(row&&one('[data-hotkey=c]',row))&&one('[data-commands]'))return done(()=>document.dispatchEvent(new Event('bk-create')))
 if(!row)return
 if(key==='x'){
  const box=one('[data-pick]:not(:disabled)',row)
  if(box)done(()=>{box.checked=!box.checked;box.dispatchEvent(new Event('change',{bubbles:true}))})
  return
 }
 const own=/^[a-z]$/.test(key)&&one('[data-hotkey="'+key+'"]',row)
 if(own)done(()=>own.click())
})
// A button beside a record that starts one of its actions.
document.addEventListener('click',async e=>{
 const button=e.target.closest('[data-run]')
 if(!button)return
 const [resource,id]=button.dataset.for.split('/')
 try{
  const found=await ask('resource='+resource+'&id='+id),command=found.actions.find(x=>x.name===button.dataset.run)
  if(!command||command.reason)return notice(command?.reason||say('Not available'))
  const link=button.closest('[data-key]')&&linkIn(button.closest('[data-key]'))
  if(link)returnTo=link
  // An item can lead to another page than that of its record.
  act(command,{...found.record,href:link?new URL(link.href).pathname:pageBase+found.record.href})
 }catch(error){notice(error.message)}
})
// Opening an item of the inbox marks it as read.
document.addEventListener('click',e=>{
 const row=e.target.closest('[data-unread]')
 if(!row||e.target.closest('button,form,[popover]')||!e.target.closest('a[href],[data-key]'))return
 // A discussion is read when its messages were on screen.
 if(row.dataset.key.startsWith('discussions/'))return
 row.removeAttribute('data-unread')
 fetch(service('/api/inbox'),{method:'POST',keepalive:true,headers:{Accept:'application/json'},body:new URLSearchParams({do:'read',item:row.dataset.key})}).catch(()=>{})
},true)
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
  // A link to something out of sight stays until its parent changes.
  select.dataset.was??=parent.value
  for(const option of select.options){
   const hide=!!option.value&&('kept' in option.dataset?select.dataset.was:option.dataset.ref)!==parent.value
   option.disabled=option.hidden=hide
   if(hide&&option.selected)select.value=''
  }
 }
}
document.addEventListener('change',e=>{if(e.target.form)syncReferences(e.target.form)})
document.addEventListener('DOMContentLoaded',()=>{installCommands();runFromAddress();panelLocation();syncReferences(document);begin()})
// So does a page that is one form for a new record.
function begin(){
 const form=logicalPage(location.pathname)==='/create'&&!location.hash&&one('form[data-create="yes"]')
 if(form&&(!document.activeElement||document.activeElement===document.body))firstEmpty(form)?.focus()
}

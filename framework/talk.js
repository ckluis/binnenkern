// Discussions. Without this script a message is an ordinary form.
document.addEventListener('keydown',e=>{
 if(e.key==='Enter'&&(e.metaKey||e.ctrlKey)&&e.target.matches?.('textarea:is([data-mentions],[data-send])')){e.preventDefault();e.target.form.requestSubmit()}
})
// In a chat Enter sends, and Shift with Enter starts a new line. A phone has no
// second key for it, so there Enter stays a new line.
document.addEventListener('keydown',e=>{
 if(e.key!=='Enter'||e.shiftKey||e.metaKey||e.ctrlKey||e.altKey||e.isComposing||e.defaultPrevented||!e.target.matches?.('textarea[data-enter]')||matchMedia('(pointer:coarse)').matches)return
 e.preventDefault()
 if(e.target.value.trim()||chosen(e.target.form).length)e.target.form.requestSubmit(one('button[value=post]',e.target.form))
})
// A list of messages marked data-stick shows its end, and stays there when
// something is added, unless somebody has scrolled up to read.
const stuck=new Map()
document.addEventListener('scroll',e=>{
 const box=e.target
 if(box.dataset?.stick!==undefined)stuck.set(box.dataset.stick,box.scrollHeight-box.scrollTop-box.clientHeight<60)
},true)
function stick(){
 for(const box of all('[data-stick]')){
  const key=box.dataset.stick,first=!stuck.has(key)
  if(first){
   const goal=location.hash.startsWith('#message-')&&box.contains(document.getElementById(location.hash.slice(1)))&&document.getElementById(location.hash.slice(1))||one('.newline',box)
   stuck.set(key,!goal)
   if(goal){goal.scrollIntoView({block:location.hash?'start':'center'});continue}
  }
  if(stuck.get(key))box.scrollTop=box.scrollHeight
 }
}
document.addEventListener('bk-refresh',stick);document.addEventListener('bk-grew',stick)
document.addEventListener('DOMContentLoaded',stick)
// From here on the listener above hears Enter. What early.js kept goes now,
// and the scripts hear of every choice that was made without them.
if(globalThis.bkEarly){
 const early=globalThis.bkEarly;early.over=true
 document.addEventListener('DOMContentLoaded',()=>{
  for(const x of early.chosen)if(x.isConnected)for(const kind of ['input','change'])x.dispatchEvent(new Event(kind,{bubbles:true}))
  early.chosen.clear()
  const [form,button]=early.saved||[];early.saved=null;if(form?.isConnected)form.requestSubmit(button?.isConnected?button:undefined)
  const area=early.held;early.held=null;if(area?.isConnected&&area.value.trim())area.form.requestSubmit(one('button[value=post]',area.form))
 })
}
// Typing @ lists colleagues and # lists records. Choosing one writes the name or
// the number, so the text stays readable everywhere.
const suggest={box:null,field:null,items:[],at:0,turn:0,ask:null}
function closeSuggestions(){
 suggest.turn++;suggest.ask?.abort();suggest.box?.remove()
 suggest.field?.removeAttribute('aria-activedescendant');suggest.field?.setAttribute('aria-expanded','false')
 suggest.box=null;suggest.items=[]
}
function typedWord(field){
 const m=/(?:^|[\s(])([@#])([^@#\n]{0,40})$/.exec(field.value.slice(0,field.selectionStart))
 return m&&field.selectionStart===field.selectionEnd&&{sign:m[1],text:m[2]}
}
// matching finds the colleagues after @ and the records after #.
async function matching(word,about,signal){
 const q=encodeURIComponent(word.text.trim())
 const response=await fetch(word.sign==='@'?service('/api/discussions?about=')+encodeURIComponent(about)+'&people='+q:service('/api/commands?q=')+q,{signal,headers:{Accept:'application/json'}})
 if(!response.ok)return []
 const found=await response.json()
 return word.sign==='@'?found.map(x=>({text:'@'+x.name,label:x.name,hint:x.reads?'':say('Cannot open this record'),off:!x.reads})):found.records.map(x=>({text:x.number,label:x.title,hint:x.number+' · '+x.noun}))
}
async function suggestFor(field){
 const word=typedWord(field)
 if(!word||word.sign==='#'&&!word.text.trim()||word.text.split(' ').length>4)return closeSuggestions()
 suggest.ask?.abort()
 const turn=++suggest.turn,ask=suggest.ask=new AbortController()
 try{
  await new Promise(done=>setTimeout(done,word.sign==='@'?40:140))
  if(turn!==suggest.turn)return
  const items=await matching(word,field.dataset.mentions,ask.signal)
  if(turn!==suggest.turn)return
  if(!items.length)return closeSuggestions()
  showSuggestions(field,items,word)
 }catch{/* The text can be typed in full. */}
}
function showSuggestions(field,items,word){
 suggest.box?.remove()
 const box=document.createElement('div')
 box.className='bk-suggest';box.id='bk-suggest';box.setAttribute('role','listbox');box.setAttribute('aria-label',word.sign==='@'?say('Colleagues'):say('Records'))
 items.forEach((item,i)=>{
  const row=document.createElement('button'),name=document.createElement('span'),hint=document.createElement('small')
  row.type='button';row.tabIndex=-1;row.id='bk-suggest-'+i;row.setAttribute('role','option')
  name.textContent=item.label;hint.textContent=item.hint;row.append(name,hint)
  if(item.off)row.dataset.off=''
  row.onmousedown=e=>{e.preventDefault();choose(i)}
  box.append(row)
 })
 // On top of everything, so that no panel or edge cuts it off.
 box.popover='manual';field.after(box);box.showPopover();placeSuggestions(box,field)
 Object.assign(suggest,{box,field,items,at:0,word})
 field.setAttribute('aria-controls','bk-suggest');field.setAttribute('aria-expanded','true')
 point(0)
}
// placeSuggestions puts the list under the field, or over it when there is more room.
function placeSuggestions(box,field){
 const at=field.getBoundingClientRect(),under=innerHeight-at.bottom-12,over=at.top-12,up=under<Math.min(box.scrollHeight,260)&&over>under
 const width=Math.min(Math.max(at.width,240),innerWidth-16)
 box.style.width=width+'px';box.style.maxHeight=Math.max(90,Math.min(260,up?over:under))+'px'
 box.style.left=Math.max(8,Math.min(mirrored()?at.right-width:at.left,innerWidth-width-8))+'px'
 box.style.top=(up?Math.max(4,at.top-box.offsetHeight-4):Math.min(at.bottom+4,innerHeight-box.offsetHeight-4))+'px'
}
for(const type of ['scroll','resize'])window.addEventListener(type,e=>{if(suggest.box&&!suggest.box.contains(e.target))placeSuggestions(suggest.box,suggest.field)},true)
function point(i){
 suggest.at=(i+suggest.items.length)%suggest.items.length
 all('button',suggest.box).forEach((b,j)=>b.setAttribute('aria-selected',String(j===suggest.at)))
 suggest.field.setAttribute('aria-activedescendant','bk-suggest-'+suggest.at)
 suggest.box.children[suggest.at].scrollIntoView({block:'nearest'})
}
function choose(i){
 const {field,items,word}=suggest,end=field.selectionStart,start=end-word.text.length-1,text=items[i].text+' '
 field.setRangeText(text,start,end,'end')
 closeSuggestions()
 field.dispatchEvent(new Event('input',{bubbles:true}))
 if(items[i].off)notice(say('{1} cannot open this record and will not be told.',items[i].label))
}
document.addEventListener('input',e=>{
 if(!e.target.matches('textarea[data-mentions]'))return
 suggestFor(e.target)
})
document.addEventListener('keydown',e=>{
 if(!suggest.box||e.target!==suggest.field||e.isComposing)return
 if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();point(suggest.at+(e.key==='ArrowDown'?1:-1))}
 else if((e.key==='Enter'||e.key==='Tab')&&!e.metaKey&&!e.ctrlKey){e.preventDefault();choose(suggest.at)}
 else if(e.key==='Escape'){e.preventDefault();e.stopPropagation();closeSuggestions()}
},true)
document.addEventListener('focusout',e=>{if(e.target===suggest.field)closeSuggestions()})
// The buttons under a message type the sign for people who do not know it.
document.addEventListener('click',e=>{
 const button=e.target.closest('[data-type]'),field=button&&one('textarea',button.form)
 if(!field)return
 const before=field.value.slice(0,field.selectionStart)
 field.setRangeText((before&&!/\s$/.test(before)?' ':'')+button.dataset.type,field.selectionStart,field.selectionEnd,'end')
 field.focus();field.dispatchEvent(new Event('input',{bubbles:true}))
})

// New messages count as read once they were on screen for a moment.
const readTimers=new WeakMap()
const watcher=new IntersectionObserver(list=>{
 for(const {target,isIntersecting} of list){
  clearTimeout(readTimers.get(target))
  if(!isIntersecting)continue
  readTimers.set(target,setTimeout(()=>{
   if(document.hidden||!target.isConnected)return
   watcher.unobserve(target)
   fetch(service('/api/discussions'),{method:'POST',headers:{Accept:'application/json'},body:new URLSearchParams({do:'seen',about:target.dataset.seen,id:target.dataset.last})}).catch(()=>{})
  },2000))
 }
},{threshold:.2})
// Whoever opens a conversation of a mailbox has read it.
function opened(){
 for(const x of all('[data-opened]')){
  if(document.hidden)return
  const id=x.dataset.opened
  x.removeAttribute('data-opened')
  fetch(service('/api/mailbox'),{method:'POST',headers:{Accept:'application/json'},body:new URLSearchParams({do:'read',id})}).catch(()=>{})
 }
}
for(const when of ['DOMContentLoaded','bk-refresh','visibilitychange'])document.addEventListener(when,opened)
const watchRead=()=>all('[data-seen]').forEach(x=>watcher.observe(x))
document.addEventListener('bk-refresh',watchRead)
document.addEventListener('DOMContentLoaded',watchRead)

// The assistant beside the work. The panel is a page of its own in a frame, so
// it stays while the page changes, and it knows what is on the screen.
const helperKey='bk-helper'+pageBase
let helper,helperFrame,helperTold=''
function placeNow(){
 const url=new URL(dialog?.open&&stack.length?stack.at(-1):location.href,location.href)
 return (logicalPage(url.pathname)+url.search).slice(0,500)
}
const helperPage=chat=>{
 const url=new URL(pageBase+helperButton().dataset.helper,location.href)
 if(chat)url.searchParams.set('chat',chat)
 url.searchParams.set('at',helperTold=placeNow())
 return url.href
}
const helperKept=()=>{try{return sessionStorage.getItem(helperKey)}catch{return null}}
const helperKeep=v=>{try{if(v===null)sessionStorage.removeItem(helperKey);else sessionStorage.setItem(helperKey,v)}catch{}}
// What is outside an open side panel cannot be used, so the assistant goes in.
function helperHome(){
 const home=dialog?.open?dialog:document.body
 if(helper&&helper.parentElement!==home){helperFrame.src=helperPage(helperKept());home.append(helper)}
}
function helperOpen(quiet){
 if(!helperButton())return false
 if(!helper){
  helper=make('aside','bk-helper');helper.setAttribute('aria-label',say('Assistant'))
  helperFrame=make('iframe');helperFrame.title=say('Assistant')
  helperFrame.addEventListener('load',()=>{
   try{
    const url=new URL(helperFrame.contentWindow.location.href)
    if(url.origin!==location.origin)return
    helperKeep(url.searchParams.get('chat')||'')
    if(!url.searchParams.has('at')){helperTold=placeNow();helperFrame.contentDocument.dispatchEvent(new CustomEvent('bk-place',{detail:helperTold}))}
    helperFrame.contentWindow.addEventListener('keydown',helperKeys)
    if(!quiet)one('textarea',helperFrame.contentDocument)?.focus()
    quiet=false
   }catch{/* It is being replaced. */}
  })
  const head=make('header'),name=make('strong','',say('Assistant')),full=make('button','',say('Full page')),close=make('button','','×')
  full.type=close.type='button';close.setAttribute('aria-label',say('Close'));close.title=say('Close')+' '+(/Mac|iP/.test(navigator.platform)?'⌘ J':'Ctrl J')
  full.onclick=()=>{const chat=helperKept(),to=helperButton().dataset.full;helperClose();location.assign(pageBase+to+(chat?'?chat='+chat:''))}
  full.hidden=!helperButton().dataset.full
  close.onclick=helperClose
  head.append(name,full,close);helper.append(head,helperFrame)
  helperFrame.src=helperPage(helperKept());(dialog?.open?dialog:document.body).append(helper)
 }else{helperHome();if(!quiet)one('textarea',helperFrame.contentDocument||document.createElement('div'))?.focus()}
 document.documentElement.dataset.helping=''
 if(helperKept()===null)helperKeep('')
 return true
}
function helperClose(){
 helper?.remove();helper=helperFrame=undefined;helperKeep(null)
 delete document.documentElement.dataset.helping
 if(!dialog?.open)helperButton()?.focus({preventScroll:true})
}
// A question from elsewhere on the page starts a new conversation.
async function helperAsk(text){
 if(!helperButton())return
 try{
  const response=await send(service('/api/assistant'),new URLSearchParams({text,at:placeNow(),panel:'1'}))
  if(!response.ok)throw Error(await refusal(response))
  const chat=(await response.json()).id
  helperKeep(String(chat))
  if(helper){helperHome();helperFrame.src=helperPage(chat)}
  helperOpen()
 }catch(error){notice(error.message)}
}
function helperKeys(e){
 if(e.view!==window&&(e.metaKey||e.ctrlKey)&&e.key.toLowerCase()==='k'){e.preventDefault();focus();document.dispatchEvent(new KeyboardEvent('keydown',{key:'k',metaKey:true}));return}
 if((e.metaKey||e.ctrlKey)&&!e.shiftKey&&!e.altKey&&e.key.toLowerCase()==='j'){e.preventDefault();if(helper)helperClose();else helperOpen()}
 else if(e.key==='Escape'&&helper&&e.view!==window&&!e.defaultPrevented)helperClose()
}
function helperMoved(){
 if(!helper)return
 helperHome()
 const at=placeNow()
 if(at!==helperTold){helperTold=at;helperFrame.contentDocument?.dispatchEvent(new CustomEvent('bk-place',{detail:at}))}
}
if(helperIn){
 // In the panel: news comes through the page around it, and links open there.
 document.documentElement.dataset.inside=''
 const put=at=>{
  const url=new URL(location.href);url.searchParams.set('at',at);history.replaceState(null,'',url)
  for(const x of all('input[name=at]'))x.value=at
 }
 document.addEventListener('bk-place',e=>{put(e.detail);refresh(true)})
 document.addEventListener('bk-refresh',()=>{const at=new URLSearchParams(location.search).get('at');if(at)for(const x of all('input[name=at]'))x.value=at})
 document.addEventListener('bk-told',e=>{const x=e.detail;if(x.start||!x.lists)return;if(x.more)heard=null;else for(const list of x.lists.split(','))heard?.add(list);catchUp(x)})
 document.addEventListener('submit',()=>put(parent.bkPlace()),true)
 document.addEventListener('click',e=>{
  const a=e.target.closest?.('a[href]')
  if(!a||e.metaKey||e.ctrlKey||a.target==='_blank'||new URL(a.href).pathname===location.pathname)return
  e.preventDefault();e.stopPropagation();parent.location.assign(a.href)
 },true)
}else{
 window.bkPlace=placeNow
 document.addEventListener('keydown',helperKeys)
 document.addEventListener('bk-news',e=>helperFrame?.contentDocument?.dispatchEvent(new CustomEvent('bk-told',{detail:e.detail})))
 document.addEventListener('bk-answer',e=>helperFrame?.contentDocument?.dispatchEvent(new CustomEvent('bk-answer',{detail:e.detail})))
 document.addEventListener('bk-refresh',helperMoved)
 dialog?.addEventListener('close',()=>setTimeout(helperMoved))
 document.addEventListener('click',e=>{
  const b=e.target.closest?.('[data-helper]')
  if(!b||e.metaKey||e.ctrlKey)return
  e.preventDefault()
  if(b.dataset.ask)helperAsk(b.dataset.ask)
  else if(helper)helperClose()
  else helperOpen()
 })
 if(helperButton()&&helperKept()!==null&&innerWidth>760)helperOpen(true)
}

// An answer grows while the model writes it. When it is whole the page fetches
// it as it was saved.
document.addEventListener('bk-answer',e=>{
 for(const box of all('[data-answering="'+e.detail.chat+'"]')){box.innerHTML=e.detail.html;box.hidden=false}
 document.dispatchEvent(new Event('bk-grew'))
})

// Help with a text in a form. The person reads what the assistant wrote before
// it goes into the form, and can take it back.
// writeAsk gives the whole text, and before that what there is of it so far.
async function writeAsk(asks,signal,grows){
 const response=await fetch(service('/api/assistant/write'),{method:'POST',signal,headers:{Accept:'text/event-stream'},body:new URLSearchParams(asks)})
 if(!response.ok)throw Error(await refusal(response))
 if(!response.headers.get('Content-Type')?.startsWith('text/event-stream'))return (await response.json()).text
 const reader=response.body.pipeThrough(new TextDecoderStream()).getReader()
 let rest='',so=''
 for(;;){
  const {done,value}=await reader.read()
  if(done)throw Error(say('The server did not answer. Try again.'))
  const parts=(rest+value).split('\n\n');rest=parts.pop()
  for(const part of parts){
   const x=JSON.parse(part.replace(/^data: /,''))
   if(x.error)throw Error(x.error)
   if(x.text!==undefined)return x.text
   so+=x.more;grows(so.trimStart())
  }
 }
}
const writeWays=[['draft',say('Write a draft')],['shorter',say('Shorter')],['friendlier',say('Friendlier')],['formal',say('More formal')],['correct',say('Correct mistakes')],['translate',say('Translate')]]
document.addEventListener('click',e=>{
 const button=e.target.closest?.('[data-write]')
 if(!button||!button.form)return
 const area=one(button.dataset.for?'[name="'+button.dataset.for+'"]':'textarea[name]:not([name=styled])',button.form)
 if(!area)return
 const old=area.value,shape=button.form.elements.namedItem('styled'),shaped=shape?.value
 const fill=(text,styled)=>{area.value=text;area.dispatchEvent(new Event('input',{bubbles:true}));if(styled&&shape)shape.value=styled}
 writeBox({at:()=>button.getBoundingClientRect(),about:button.dataset.write,text:()=>area.value,use:text=>{
  fill(text);area.focus()
  notice(say('The text is in the form. Nothing is sent yet.'),()=>{if(area.isConnected)fill(old,shaped)})
 }})
})
// writeBox asks for a text and shows it. It knows where the text is, where the
// new one goes, and which record it is about.
function writeBox({at:place,about,text,use:put,more={}}){
 const box=make('div','bk-write'),wish=make('input'),ways=make('div','bk-ways'),told=make('div','bk-wrote'),foot=make('footer'),use=make('button','',say('Use this text')),again=make('button','',say('Try again')),status=make('p')
 box.popover='auto';box.setAttribute('role','dialog');box.setAttribute('aria-label',say('Help with writing'))
 wish.type='text';wish.maxLength=500;wish.autocomplete='off';wish.placeholder=say('What should it say?');wish.setAttribute('aria-label',say('What should it say?'))
 status.setAttribute('role','status');told.hidden=foot.hidden=true;told.tabIndex=0
 use.type=again.type='button';use.className='bk-first'
 let result='',last='draft',ctl
 const run=async way=>{
  if(way==='translate'&&!wish.value.trim()){status.textContent=say('Say in which language.');wish.placeholder=say('Which language?');wish.focus();return}
  last=way;ctl?.abort();const mine=ctl=new AbortController()
  for(const b of all('button',box))b.disabled=true
  status.textContent=say('Writing…');box.setAttribute('aria-busy','true')
  try{
   const whole=await writeAsk({do:way,about,text:text(),wish:wish.value,...more},mine.signal,so=>{
    const low=told.scrollHeight-told.scrollTop-told.clientHeight<30
    told.textContent=so;told.hidden=false;if(low)told.scrollTop=told.scrollHeight
    set()
   })
   if(mine.signal.aborted)return
   result=whole;told.textContent=result;told.hidden=foot.hidden=false;status.textContent=say('Read it before you use it. Nothing is sent.')
  }catch(error){if(mine.signal.aborted)return;status.textContent=error.message}
  finally{if(ctl===mine){box.removeAttribute('aria-busy');for(const b of all('button',box))b.disabled=false;for(const b of all('[data-way]',ways))b.disabled=b.dataset.way!=='draft'&&!text().trim();set();if(!foot.hidden)use.focus()}}
 }
 for(const [way,name] of writeWays){
  const b=make('button','',name);b.type='button';b.dataset.way=way;b.disabled=way!=='draft'&&!text().trim();b.onclick=()=>run(way);ways.append(b)
 }
 wish.onkeydown=e=>{if(e.key==='Enter'&&!e.isComposing){e.preventDefault();run('draft')}}
 again.onclick=()=>run(last)
 use.onclick=()=>{box.hidePopover();put(result)}
 // Above its button when there is room, and inside the window in any case.
 const set=()=>{
  if(innerWidth<=760)return box.removeAttribute('style')
  const at=place(),h=box.offsetHeight,w=box.offsetWidth
  box.style.left=Math.max(12,Math.min(mirrored()?at.right-w:at.left,innerWidth-w-12))+'px'
  box.style.top=Math.max(12,at.top-h-8>12?at.top-h-8:Math.min(at.bottom+8,innerHeight-h-12))+'px'
 }
 box.addEventListener('toggle',e=>{if(e.newState==='closed'){ctl?.abort();box.remove()}})
 foot.append(again,use);box.append(wish,ways,status,told,foot)
 ;(dialog?.open?dialog:document.body).append(box);box.showPopover();set();wish.focus()
}

// In a document the assistant writes at the caret, or changes the words that
// are selected.
function writeInText(text){
 const h=text.held();if(!h||text.owner)return
 const keys=text.chosen(h),was=keys.map(k=>text.now.get(k)),words=h.single?'':text.spelled(h)
 const mark=h.single?text.block(h.from.key):getSelection().getRangeAt(0)
 const rect=mark.getBoundingClientRect(),still=()=>keys.every((k,i)=>text.now.get(k)?.text===was[i].text)
 writeBox({at:()=>rect,about:text.root.dataset.write,text:()=>words,more:{shape:'document'},use:result=>{
  if(!still())return notice(say('Somebody changed this part meanwhile. Try it again.'))
  text.root.focus();text.quiet(()=>text.hold(h));text.paste(linesOf(result))
  notice(say('The text is in the document.'),()=>text.undo(text.past,text.future))
 }})
}
document.addEventListener('bk-text-bar',e=>{
 const {text,bar}=e.detail;if(text.owner||!text.root.dataset.write)return
 const b=make('button','',say('Rewrite'));b.type='button';b.onpointerdown=x=>x.preventDefault()
 b.onclick=()=>{const h=text.held();if(!h)return;if(text.chosen(h).some(k=>closedKinds.includes(text.now.get(k).kind)))return notice(say('Select only text for this.'));writeInText(text)}
 bar.append(b)
})

// The calendar. The server draws it, and without this script links and forms
// do all of it. With it, a meeting can be dragged, stretched and drawn, and
// every change can be taken back.
const quarters=96
const clockText=q=>String(Math.floor(q/4)).padStart(2,'0')+':'+String(q%4*15).padStart(2,'0')
// A day and a quarter of an hour, where the last one belongs to the next day.
const momentAt=(day,q)=>q>=quarters?dayShift(day,Math.floor(q/quarters))+'T'+clockText(q%quarters):q<0?dayShift(day,-1)+'T'+clockText(q+quarters):day+'T'+clockText(q)
const calendarOf=el=>el?.closest?.('[data-calendar]')
async function calendarSend(body){
 const response=await fetch(service('/api/calendar'),{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify(body)})
 if(!response.ok)throw Error(await refusal(response))
 return response.json()
}
// One change, its message, and the way back.
async function calendarDo(body){
 if(busy)return
 busy=true
 try{
  const said=await calendarSend(body)
  if(dialog?.open&&stack.length){
   if(body.do==='cancel')dialog.close()
   else await show(stack.at(-1),false)
  }
  await refresh(true)
  notice(said.said,said.undo&&(()=>calendarBack(said.undo)))
  return said
 }catch(error){notice(error.message);await refresh(true).catch(()=>{})}
 finally{busy=false}
}
async function calendarBack(undo){
 try{await calendarSend(undo);if(dialog?.open&&stack.length)await show(stack.at(-1),false);await refresh(true);notice(say('Undone'))}
 catch(error){notice(error.message)}
}
// A series asks what a change is for. Escape leaves everything as it was.
function calendarScope(title){
 return new Promise(done=>{
  const box=document.createElement('dialog'),head=document.createElement('strong'),text=document.createElement('p'),foot=document.createElement('footer')
  box.className='bk-ask';head.textContent=title;text.textContent=say('This meeting repeats.')
  let choice=null
  for(const [name,label] of [['one',say('Only this one')],['following',say('This and later ones')],['all',say('All of them')]]){
   const button=document.createElement('button')
   button.type='button';button.textContent=label
   if(name==='one')button.dataset.go=''
   button.onclick=()=>{choice=name;box.close()}
   foot.append(button)
  }
  box.append(head,text,foot);document.body.append(box)
  box.onclose=()=>{box.remove();done(choice)}
  box.showModal()
 })
}
async function calendarMove(item,start,end){
 const body={do:'move',id:Number(item.dataset.id),version:Number(item.dataset.version),start,end,zone:calendarOf(item).dataset.zone}
 // Whole days have no clock and so no zone.
 if(item.dataset.whole)delete body.zone
 if(item.dataset.was){
  body.was=item.dataset.was
  body.scope=await calendarScope(say('Move “{1}”',item.dataset.called))
  if(!body.scope)return refresh(true)
 }
 const key=item.dataset.key
 await calendarDo(body)
 all('[data-key]').find(x=>x.dataset.key===key)?.focus({preventScroll:true})
}

// Dragging works with a mouse or a pen. A finger scrolls, and moves a meeting
// with the form.
let grip,gripped=false
const dayUnder=(root,x)=>all('[data-day]',root).find(d=>{const r=d.getBoundingClientRect();return x>=r.left&&x<r.right})
const cellUnder=(x,y)=>document.elementsFromPoint(x,y).map(e=>e.closest?.('[data-cell]')).find(Boolean)
const quarterAt=(day,y)=>{const r=day.getBoundingClientRect();return Math.max(0,Math.min(quarters,(y-r.top)/r.height*quarters))}
document.addEventListener('pointerdown',e=>{
 if(e.button||busy||e.pointerType==='touch')return
 const item=e.target.closest?.('[data-steers]'),root=calendarOf(e.target)
 if(!root)return
 if(item){
  const cell=item.closest('[data-cell]')
  if(cell)grip={kind:'cell',root,item,from:cell}
  else if(item.dataset.from!==undefined){
   const day=item.closest('[data-day]')
   grip={kind:e.target.closest('[data-stretch]')?'stretch':'move',root,item,day,from:Number(item.dataset.from),long:Number(item.dataset.long),at:quarterAt(day,e.clientY),to:day}
   grip.q=grip.from;grip.n=grip.long
  }else return
 }else{
  const day=e.target.closest?.('[data-day]')
  if(!day||!root.dataset.plans||e.target.closest('a,button'))return
  const q=Math.floor(quarterAt(day,e.clientY)/2)*2
  grip={kind:'draw',root,day,to:day,start:q,q,n:2}
 }
 grip.x=e.clientX;grip.y=e.clientY;grip.moved=false;grip.id=e.pointerId
 drag=grip.item||grip.day
})
document.addEventListener('pointermove',e=>{
 if(!grip||e.pointerId!==grip.id)return
 if(!grip.moved){
  if(Math.hypot(e.clientX-grip.x,e.clientY-grip.y)<5)return
  grip.moved=true
  grip.root.dataset.dragging=grip.kind
  if(grip.kind!=='cell'){
   grip.ghost=document.createElement('div');grip.ghost.className='bk-ghost';grip.ghost.setAttribute('aria-hidden','true')
   grip.item?.setAttribute('data-lifted','')
  }
 }
 e.preventDefault()
 if(grip.kind==='cell'){
  const cell=cellUnder(e.clientX,e.clientY)
  if(cell!==grip.to){grip.to?.removeAttribute('data-drop');cell?.setAttribute('data-drop','');grip.to=cell}
  return
 }
 const day=grip.kind==='move'&&grip.root.dataset.people!=='several'?dayUnder(grip.root,e.clientX)||grip.to:grip.day
 const y=quarterAt(day,e.clientY)
 if(grip.kind==='move')grip.q=Math.max(0,Math.min(quarters-1,grip.from+Math.round(y-grip.at)))
 else if(grip.kind==='stretch')grip.n=Math.max(1,Math.round(y)-grip.from)
 else{
  const a=Math.min(grip.start,Math.floor(y)),b=Math.max(grip.start+1,Math.ceil(y))
  grip.q=a;grip.n=b-a
 }
 grip.to=day
 grip.ghost.dataset.from=grip.q;grip.ghost.dataset.long=Math.min(grip.n,quarters-grip.q)
 grip.ghost.textContent=clockText(grip.q)+' to '+clockText((grip.q+grip.n)%quarters)
 if(grip.ghost.parentElement!==day)day.append(grip.ghost)
})
function letGo(e){
 if(!grip||e.pointerId!==grip.id)return
 const g=grip
 grip=null;drag=null
 delete g.root.dataset.dragging
 g.ghost?.remove();g.item?.removeAttribute('data-lifted');g.to?.removeAttribute?.('data-drop')
 if(!g.moved||e.type==='pointercancel')return
 gripped=true
 setTimeout(()=>gripped=false)
 if(g.kind==='draw')return calendarNew(g.root,{date:g.to.dataset.day,from:g.q,long:g.n,person:g.to.dataset.person})
 if(g.kind==='cell'){
  if(!g.to||g.to===g.from)return
  const days=Math.round((Date.parse(g.to.dataset.cell)-Date.parse(g.from.dataset.cell))/864e5),x=g.item.dataset
  return x.whole?calendarMove(g.item,dayShift(x.date,days),dayShift(x.lastDate,days)):calendarMove(g.item,dayShift(x.date,days)+'T'+x.start,dayShift(x.lastDate,days)+'T'+x.end)
 }
 if(g.kind==='move'&&g.to===g.day&&g.q===g.from||g.kind==='stretch'&&g.n===g.long)return
 calendarShift(g.item,g.kind==='move'?g.q-g.from:0,g.kind==='move'?Math.round((Date.parse(g.to.dataset.day)-Date.parse(g.day.dataset.day))/864e5):0,g.kind==='stretch'?g.n-g.long:0)
}
document.addEventListener('pointerup',letGo)
document.addEventListener('pointercancel',letGo)
// The click after a drag opens nothing.
document.addEventListener('click',e=>{if(gripped){e.preventDefault();e.stopPropagation();gripped=false}},true)
document.addEventListener('dragstart',e=>{if(e.target.closest?.('[data-calendar] [data-key]'))e.preventDefault()})

// Times on the clock on the wall, moved by quarters and days.
function shifted(date,clock,q,days){
 const [h,m]=clock.split(':').map(Number),at=new Date(date+'T00:00:00Z')
 at.setUTCMinutes(h*60+m+q*15);at.setUTCDate(at.getUTCDate()+days)
 return at.toISOString().slice(0,16)
}
function calendarShift(item,q,days,longer){
 const x=item.dataset
 if(x.whole)return calendarMove(item,dayShift(x.date,days),dayShift(x.lastDate,days))
 return calendarMove(item,shifted(x.date,x.start,q,days),shifted(x.lastDate,x.end,q+longer,days))
}
// Shift and an arrow move the meeting that has the focus. With Alt as well, up
// and down change its end. The change is sent when the keys rest.
let nudge
document.addEventListener('keydown',e=>{
 const item=e.target.closest?.('[data-calendar] [data-steers]')
 if(!item||!e.shiftKey||e.ctrlKey||e.metaKey||!/^Arrow/.test(e.key))return
 e.preventDefault()
 if(!nudge||nudge.item!==item)nudge={item,q:0,days:0,longer:0}
 const side={ArrowLeft:-1,ArrowRight:1}[e.key],n={ArrowUp:-1,ArrowDown:1}[e.key]
 if(side)nudge.days+=document.dir==='rtl'?-side:side
 else if(item.dataset.whole||item.closest('[data-cell]'))nudge.days+=7*n
 else if(e.altKey)nudge.longer=Math.max(1-Number(item.dataset.long),nudge.longer+n)
 else nudge.q+=n
 const x=item.dataset,when=x.whole?dayShift(x.date,nudge.days):shifted(x.date,x.start,nudge.q,nudge.days).replace('T',' ')+' to '+shifted(x.lastDate,x.end,nudge.q+nudge.longer,nudge.days).slice(11)
 notice(x.called+': '+when)
 clearTimeout(nudge.timer)
 nudge.timer=setTimeout(()=>{
  const {q,days,longer}=nudge
  nudge=null
  if(item.isConnected&&(q||days||longer))calendarShift(item,q,days,longer)
 },700)
})

// A new meeting: drawn, with C, or with the button.
function calendarNew(root,at={},box=one('dialog[data-new-meeting]')){
 const form=box&&one('form',box)
 if(!form)return
 if(!form.dataset.dirty||at.date){
  const set=(name,value)=>{const input=form.elements.namedItem(name);if(input&&value!==undefined)input.value=value}
  if(at.date){
   set('date',at.date);set('from',clockText(at.from))
   const end=momentAt(at.date,at.from+at.long);set('lastDate',end.slice(0,10));set('until',end.slice(11))
  }
  for(const person of all('input[name=people]',form))if(at.person&&person.value===at.person)person.checked=true
 }
 calendarForm(form)
 box.showModal()
 form.elements.namedItem('title').focus()
}
document.addEventListener('click',e=>{
 const open=e.target.closest?.('[data-plan-meeting]')
 // A side panel has a form of its own, about its own record.
 const near=open&&(one('dialog[data-new-meeting]',open.closest('[data-meetings-of]')||document))
 if(near){e.preventDefault();return calendarNew(calendarOf(open),{},near)}
 if(e.target.closest?.('[data-close]'))e.target.closest('dialog').close()
})
document.addEventListener('keydown',e=>{
 if(e.key.toLowerCase()!=='c'||e.ctrlKey||e.metaKey||e.altKey||e.shiftKey||one('dialog[open]')||one(':popover-open')||e.target.closest?.('input:not([type=checkbox]),select,textarea,[contenteditable]'))return
 if(!one('[data-calendar][data-plans]')||!one('dialog[data-new-meeting]'))return
 e.preventDefault();e.stopImmediatePropagation();calendarNew(one('[data-calendar]'))
},true)

// The form of a meeting, new or not.
function calendarForm(form){
 const whole=form.elements.namedItem('whole')?.checked
 for(const x of all('[data-clock]',form))x.hidden=whole
 for(const x of all('[data-clock] input',form))x.disabled=whole
 const every=form.elements.namedItem('every'),custom=one('[data-custom]',form)
 if(custom&&every){
  custom.hidden=every.value===''
  one('[data-weekdays]',custom).hidden=every.value!=='WEEKLY'
  const by=form.elements.namedItem('monthly'),day=form.elements.namedItem('date').value
  by.closest('label').hidden=every.value!=='MONTHLY'
  one('[data-each]',custom).textContent={DAILY:'days',WEEKLY:'weeks',MONTHLY:'months',YEARLY:'years'}[every.value]||''
  // The second Tuesday goes along with the day somebody chooses.
  const nth=one('option[data-nth]',by),date=new Date(day+'T00:00:00Z')
  if(nth&&!isNaN(date)){
   const code=['SU','MO','TU','WE','TH','FR','SA'][date.getUTCDay()],last=dayShift(day,7).slice(0,7)!==day.slice(0,7)
   let n=Math.ceil(date.getUTCDate()/7)
   if(n===5||last&&nth.value==='BYDAY=-1'+code)n=-1
   nth.value='BYDAY='+n+code
   nth.textContent=say('On the {1} {2}',n<0?say('last'):[say('first'),say('second'),say('third'),say('fourth')][n-1],date.toLocaleDateString(document.documentElement.lang||'en',{weekday:'long',timeZone:'UTC'}))
  }
 }
}
document.addEventListener('focusin',e=>{const form=e.target.form;if(form?.matches?.('[data-meeting-form]')&&!form.dataset.ready){form.dataset.ready='yes';calendarForm(form)}})
document.addEventListener('change',e=>{
 const form=e.target.form
 if(!form?.matches?.('[data-meeting-form]'))return
 calendarForm(form)
 const field=name=>form.elements.namedItem(name),was=x=>x.dataset.was??x.defaultValue
 // The end goes along with the start, so a meeting stays as long as it was.
 if(['date','from'].includes(e.target.name)&&field('date').value&&field('from')?.value){
  const old=was(field('date'))+'T'+was(field('from')),now=field('date').value+'T'+field('from').value
  const moved=Date.parse(now+'Z')-Date.parse(old+'Z'),end=new Date(Date.parse(field('lastDate').value+'T'+field('until').value+'Z')+moved)
  if(!isNaN(end)){field('lastDate').value=end.toISOString().slice(0,10);field('until').value=end.toISOString().slice(11,16)}
 }
 for(const name of ['date','from'])if(field(name))field(name).dataset.was=field(name).value
})
// The fields of a repeating meeting make one rule.
function calendarRule(form){
 const value=name=>form.elements.namedItem(name)?.value||'',every=value('every')
 if(!every)return ''
 const parts=['FREQ='+every]
 if(Number(value('interval'))>1)parts.push('INTERVAL='+Number(value('interval')))
 const days=all('input[name=weekday]:checked',form).map(x=>x.value)
 if(every==='WEEKLY'&&days.length)parts.push('BYDAY='+days.join(','))
 if(every==='MONTHLY'&&value('monthly'))parts.push(value('monthly'))
 if(value('ends'))parts.push('UNTIL='+value('ends').replaceAll('-',''))
 else if(Number(value('times')))parts.push('COUNT='+Number(value('times')))
 return parts.join(';')
}
function calendarBody(form){
 const data=new FormData(form),text=name=>String(data.get(name)??'')
 const body={do:text('do')}
 if(text('id')){body.id=Number(text('id'));if(text('version'))body.version=Number(text('version'))}
 for(const name of ['was','scope','answer'])if(text(name))body[name]=text(name)
 if(!form.matches('[data-meeting-form]'))return body
 for(const name of ['title','place','text','about'])if(data.has(name))body[name]=text(name)
 for(const name of ['whole','private','free'])body[name]=data.has(name)
 if(form.elements.namedItem('online'))body.online=data.has('online')
 if(text('zone')&&!body.whole)body.zone=text('zone')
 body.start=text('date');body.end=text('lastDate')||text('date')
 if(!body.whole){body.start+='T'+text('from');body.end+='T'+text('until')}
 if(form.elements.namedItem('every'))body.repeat=calendarRule(form)
 body.people=[...data.getAll('people').map(Number),...data.getAll('contacts').map(id=>({contact:Number(id)})),...all('input[name=addresses]',form).filter(x=>x.type!=='checkbox'||x.checked).flatMap(x=>x.type==='checkbox'?[x.value]:x.value.split(/[,;]/)).map(x=>x.trim()).filter(Boolean).map(address=>({address}))]
 return body
}
document.addEventListener('submit',async e=>{
 const form=e.target
 if(!form.matches?.('[data-meeting-form],[data-meeting-do]'))return
 e.preventDefault();e.stopImmediatePropagation()
 if(busy)return
 const body=calendarBody(form)
 if(e.submitter?.name)body[e.submitter.name]=e.submitter.value
 // Of one day of a series only the time changes.
 if(body.do==='change'&&body.scope==='one'){
  for(const name of ['title','place','text','about','whole','private','free','online','repeat','people'])delete body[name]
  body.do='move'
 }
 busy=true;form.inert=true
 let said
 try{
  said=await calendarSend(body)
  one('[data-error]',form)?.remove();delete form.dataset.dirty;drafts.delete(draftKey(form))
 }catch(error){problem(form,error);return}
 finally{form.inert=false;busy=false}
 const box=form.closest('dialog[data-new-meeting]')
 if(box){box.close();form.reset();delete form.dataset.ready}
 try{
  if(dialog?.open&&stack.length){
   if(body.do==='cancel'&&body.scope!=='one')dialog.close()
   else{
    const url=new URL(stack.at(-1),location.href)
    url.searchParams.delete('edit')
    if(said.id!==body.id){url.pathname=url.pathname.replace(/\d+$/,said.id);url.searchParams.delete('was')}
    stack[stack.length-1]=url.href
    await show(url.href,false)
   }
  }
  await refresh(true)
 }catch(error){return notice(error.message)}
 notice(said.said,said.undo&&(()=>calendarBack(said.undo)))
},true)

// People: colleagues, the contacts the caller reads, and any address.
let guestLookup
function addGuest(form,x){
 const list=one('[data-guests]',form),name=x.user?'people':x.contact?'contacts':'addresses',value=String(x.user||x.contact||x.address)
 const known=all('input[name='+name+']',form).find(i=>i.value===value)
 if(known){known.checked=true}
 else{
  const label=document.createElement('label'),box=document.createElement('input'),text=document.createElement('span')
  box.type='checkbox';box.name=name;box.value=value;box.checked=true
  text.textContent=x.name||x.address
  if(x.detail){const more=document.createElement('small');more.textContent=x.detail;text.append(' ',more)}
  label.append(box,text);list.append(label)
 }
 form.dataset.dirty=''
}
document.addEventListener('input',e=>{
 const input=e.target
 if(!input.matches?.('[data-find-guest]'))return
 clearTimeout(guestLookup)
 const list=one('[data-found]',input.closest('[data-people]')),q=input.value.trim()
 if(!q){list.hidden=true;return}
 guestLookup=setTimeout(async()=>{
  try{
   const response=await fetch(service('/api/calendar/people?q=')+encodeURIComponent(q),{headers:{Accept:'application/json'}})
   if(!response.ok||input.value.trim()!==q)return
   const found=(await response.json()).people
   if(/^[^\s@,;]+@[^\s@,;]+\.[^\s@,;]+$/.test(q))found.push({address:q,name:q,detail:say('Invite by email')})
   list.replaceChildren(...found.map(x=>{
    const item=document.createElement('li'),button=document.createElement('button'),more=document.createElement('small')
    button.type='button';button.textContent=x.name;more.textContent=x.detail||'';button.append(' ',more)
    button.onclick=()=>{addGuest(input.form,x);input.value='';list.hidden=true;input.focus()}
    item.append(button);return item
   }))
   if(!found.length)list.textContent=say('Nobody found. You can type an email address.')
   list.hidden=false
  }catch{/* The boxes with names stay. */}
 },150)
})
document.addEventListener('keydown',e=>{
 const box=e.target.closest?.('[data-people]')
 if(!box)return
 const buttons=all('[data-found] button',box),search=one('[data-find-guest]',box),at=buttons.indexOf(e.target)
 if(e.target===search&&e.key==='Enter'){
  e.preventDefault()
  if(buttons.length&&!one('[data-found]',box).hidden)buttons[0].click()
 }else if(e.key==='ArrowDown'&&buttons.length&&(at>=0||e.target===search)){e.preventDefault();buttons[Math.min(at+1,buttons.length-1)].focus()}
 else if(e.key==='ArrowUp'&&at>=0){e.preventDefault();(at?buttons[at-1]:search).focus()}
 else if(e.key==='Escape'&&!one('[data-found]',box)?.hidden){e.preventDefault();e.stopPropagation();one('[data-found]',box).hidden=true;search.focus()}
})
// Suggest times when all colleagues in the form are free.
document.addEventListener('click',async e=>{
 const button=e.target.closest?.('[data-find-time]')
 if(!button)return
 const form=button.form||button.closest('form'),field=name=>form.elements.namedItem(name),list=one('[data-times]',form)
 const start=Date.parse(field('date').value+'T'+(field('from').value||'09:00')+'Z'),end=Date.parse(field('lastDate').value+'T'+(field('until').value||'10:00')+'Z')
 const minutes=Math.min(720,Math.max(15,(end-start)/6e4||30)),people=[form.dataset.me,...all('input[name=people]:checked',form).map(x=>x.value)]
 button.disabled=true
 try{
  const response=await fetch(service('/api/calendar/free?')+new URLSearchParams({people:people.join(),minutes,from:field('date').value,days:14,not:field('id')?.value||0}),{headers:{Accept:'application/json'}})
  if(!response.ok)throw Error(await refusal(response))
  const times=(await response.json()).times
  list.replaceChildren(...times.map(x=>{
   const pick=document.createElement('button')
   pick.type='button';pick.textContent=x.text
   pick.onclick=()=>{for(const [name,value] of [['date',x.date],['from',x.from],['lastDate',x.lastDate],['until',x.until]]){field(name).value=value;field(name).dataset.was=value}form.dataset.dirty='';list.replaceChildren();field('from').focus()}
   return pick
  }))
  if(!times.length)list.textContent=say('Nobody finds a free time in these two weeks. Choose a later day.')
 }catch(error){notice(error.message)}
 finally{button.disabled=false}
})
document.addEventListener('change',e=>{
 if(!e.target.matches?.('select[data-zone-choice]'))return
 document.cookie='bk-zone='+encodeURIComponent(e.target.value)+';path=/;max-age=31536000;samesite=lax'
 refresh(true)
})
// Copying the private address, which shows once.
document.addEventListener('click',async e=>{
 const button=e.target.closest?.('[data-feed]')
 if(!button)return
 try{
  const response=await fetch(service('/api/calendar/feed'),{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify({do:button.dataset.feed})})
  if(!response.ok)throw Error(await refusal(response))
  const said=await response.json(),box=button.closest('[data-feeds]'),out=one('[data-address]',box)
  one('[data-off]',box).hidden=!said.on
  out.hidden=!said.path
  if(said.path){const input=one('input',out);input.value=location.origin+said.path;input.focus();input.select()}
  else notice(say('The address is off'))
 }catch(error){notice(error.message)}
})
// Calendars from elsewhere. A worker reads them, so the page looks again until
// it is done.
const outsideAsk=async body=>{
 const response=await fetch(service('/api/calendar/outside'),body?{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify(body)}:{headers:{Accept:'application/json'}})
 if(!response.ok)throw Error(await refusal(response))
 return response.json()
}
// The settings stay open meanwhile, and the days behind them follow when they
// close.
const outsideShow=async()=>{
 const now=one('[data-outside-calendars]'),panel=now?.closest('[popover]:popover-open')
 if(!panel)return refresh(true)
 const next=one('[data-outside-calendars]',await page(location.href))
 if(next)now.replaceWith(next)
 if(!panel.dataset.stale){panel.dataset.stale='yes';panel.addEventListener('toggle',()=>refresh(true),{once:true})}
}
let outsideWaits
const outsideLook=(left=40)=>{
 clearTimeout(outsideWaits)
 if(!one('[data-outside-calendars] [data-reading]')||!left)return
 outsideWaits=setTimeout(async()=>{
  try{if((await outsideAsk()).list.some(x=>x.reading))return outsideLook(left-1);await outsideShow()}catch(_){outsideLook(left-1)}
 },1500)
}
document.addEventListener('submit',async e=>{
 const form=e.target
 if(!form.matches?.('[data-outside-add]'))return
 e.preventDefault()
 const button=one('button',form)
 button.disabled=true
 try{await outsideAsk({do:'add',address:form.elements.address.value,name:form.elements.name.value});form.reset();await outsideShow();outsideLook()}
 catch(error){notice(error.message)}
 finally{button.disabled=false}
})
document.addEventListener('click',async e=>{
 const button=e.target.closest?.('[data-outside-remove]')
 if(!button)return
 button.disabled=true
 try{await outsideAsk({do:'remove',id:Number(button.dataset.outsideRemove)});await outsideShow()}
 catch(error){notice(error.message);button.disabled=false}
})
document.addEventListener('DOMContentLoaded',()=>outsideLook())
// Start at the hours people work, and keep the line of now in its place.
const startOfDay=()=>{const box=one('[data-calendar] [data-scroll]');if(box&&!box.dataset.placed){box.dataset.placed='yes';box.scrollTop=box.scrollHeight*Number(box.dataset.scroll||28)/quarters}}
document.addEventListener('DOMContentLoaded',startOfDay)
document.addEventListener('bk-refresh',startOfDay)
setInterval(()=>{
 const line=one('[data-calendar] [data-now]')
 if(line)try{
  const [h,m]=new Intl.DateTimeFormat('en-GB',{hour:'2-digit',minute:'2-digit',timeZone:calendarOf(line).dataset.zone}).format(new Date()).split(':').map(Number)
  if(document.body.dataset.still===undefined)line.dataset.from=Math.floor((h*60+m)/15)
 }catch{/* An unknown zone keeps the line of the server. */}
},60000)
// The whole address of a booking page, to send to somebody.
document.addEventListener('click',async e=>{
 const button=e.target.closest?.('[data-copy-link]')
 if(!button)return
 try{await navigator.clipboard.writeText(new URL(button.dataset.copyLink,location.origin).href);notice(say('Copied'))}
 catch{notice(new URL(button.dataset.copyLink,location.origin).href)}
})

// Quick entry: add lines to a document by scanning, typing a code, searching or
// touching a tile, and take payments for it. The form is an ordinary document
// form, and the server still makes every calculation.
;(()=>{
 const entry=()=>one('form[data-entry]')
 const table=(form,name)=>one('[data-lines="'+name+'"]',form)
 const cell=(row,name)=>one('[name$="['+name+']"]',row)
 const field=()=>one('[data-enter]')
 const round=n=>Math.round(n*1e6)/1e6
 const fine=matchMedia('(pointer:fine)').matches
 function told(form){
  form.dataset.dirty=''
  const input=one('[data-line] [name]',form)||form.elements[0]
  input?.dispatchEvent(new Event('input',{bubbles:true}))
 }
 const back=()=>{if(fine&&!one('dialog[open]'))field()?.focus({preventScroll:true})}
 function mark(row){
  for(const other of all('[data-latest]',row.closest('form')))delete other.dataset.latest
  row.dataset.latest='';row.scrollIntoView({block:'nearest'})
 }
 const packed=(row,pack)=>{const unit=cell(row,entry().dataset.packed);return !unit||(Number(unit.value)||0)===(pack?.id||0)}
 // The same item counts up, unless its line was given something of its own.
 const plain=row=>all('[data-own]',row).every(x=>!x.value||x.value==='0')&&!lead(row)
 // A line that starts with a field of its own, such as what a gift card is worth.
 const lead=row=>row.dataset.kind===undefined?null:one('[data-lead="'+row.dataset.kind+'"]',row)
 // With a number, such as a serial number, the line is for exactly that one. A
 // pack is another unit of the item, such as a box, and has a line of its own.
 function put(id,title,count=1,number='',pack){
  const form=entry(),name=form?.dataset.entry,lines=form&&table(form,name)
  if(!lines||!id)return
  let row=all('[data-line]',lines).find(x=>cell(x,form.dataset.item)?.value===String(id)&&packed(x,pack)&&(number?cell(x,form.dataset.numbered)?.value===number:plain(x)))
  if(row&&number&&row.dataset.mark==='Serial')return notice(say('{1} is in the list already.',number))
  if(row){
   const amount=cell(row,form.dataset.amount)
   amount.value=round(Number(amount.value||0)+count)
  }else{
   row=all('[data-line]',lines).find(x=>!cell(x,form.dataset.item)?.value)||addLine(lines)
   cell(row,form.dataset.item).value=id
   cell(row,form.dataset.amount).value=round(count)
   if(number)cell(row,form.dataset.numbered).value=number
   const unit=cell(row,form.dataset.packed)
   if(unit&&pack){unit.replaceChildren(new Option(pack.title,pack.id));unit.value=pack.id}
   const text=one('[data-title]',row);if(text)text.textContent=title||''
  }
  mark(row);told(form)
 }
 function step(row,by){
  const form=row.closest('form'),amount=cell(row,form.dataset.amount),next=round(Number(amount.value||0)+by)
  if(by>0&&row.dataset.mark==='Serial'&&cell(row,form.dataset.numbered)?.value)return notice(say('Scan the next one.'))
  if(next<=0){dropLine(row);return told(form)}
  amount.value=next;mark(row);told(form)
 }

 // Codes wait for each other, so a fast scanner never loses one.
 let turn=Promise.resolve()
 window.enterCode=text=>{
  text=text.trim()
  if(!text)return turn
  return turn=turn.then(async()=>{
   const many=/^(\d+(?:[.,]\d+)?)\s*[*×x]\s*(.+)$/i.exec(text),count=many?Number(many[1].replace(',','.')):1,code=many?many[2]:text
   const form=entry(),from=form?.dataset.from
   try{
    const response=await fetch(service('/api/codes?code=')+encodeURIComponent(code))
    const all=response.ok?await response.json():[],found=all.filter(x=>x.route===from)
    const pack=!found.length&&form.dataset.packed&&all.filter(x=>x.route===form.dataset.packs)
    if(pack&&pack.length===1){beep(true);return put(pack[0].of,pack[0].about,count,'',pack[0])}
    const number=!found.length&&form.dataset.numbered&&all.filter(x=>x.ofRoute===from&&x.route!==form.dataset.packs)
    if(number&&number.length===1){beep(true);return put(number[0].of,number[0].about,count,number[0].title)}
    // The card of a customer chooses that customer.
    const who=!found.length&&form.dataset.party&&all.find(x=>x.ofRoute===form.dataset.parties),box=who&&form.elements.namedItem(form.dataset.party)
    if(box){beep(true);return (box.closest('[data-picker]')||box).dispatchEvent(new CustomEvent('bk-choose',{detail:{id:who.of,name:who.about}}))}
    // A code of another document, such as a receipt, opens that document.
    const other=!found.length&&all.find(x=>(' '+(form.dataset.opens||'')+' ').includes(' '+x.route+' '))
    if(other){beep(true);return location.assign(pageBase+other.href)}
    if(found.length===1){beep(true);return put(found[0].id,found[0].title,count)}
    const tiles=await search(code)
    if(tiles.length===1){beep(true);put(tiles[0].dataset.take,tiles[0].dataset.title,count);return search('')}
    beep(false)
    if(field()&&tiles.length)field().value=text
    notice(tiles.length?say('{1} items fit. Choose one.',tiles.length):say('Nothing found for {1}.',code))
   }catch{notice(say('The server did not answer. Scan it again.'))}
  })
 }
 let sound
 function beep(good){
  navigator.vibrate?.(good?20:[60,40,60])
  if(good||!('sounds' in (entry()?.dataset||{})))return
  try{
   sound||=new AudioContext()
   const tone=sound.createOscillator(),level=sound.createGain()
   tone.frequency.value=220;level.gain.value=.08;tone.connect(level).connect(sound.destination)
   tone.start();tone.stop(sound.currentTime+.18)
  }catch{/* The message says it as well. */}
 }

 // The list of items comes from the server, so it can be of any length.
 let asked=0,wait
 async function search(q,extra){
  const box=one('[data-results]'),mine=++asked
  if(!box)return []
  const url=new URL(extra||location.href)
  url.searchParams.set('q',q)
  const doc=await page(url.href)
  if(mine===asked){
   one('[data-results]').replaceWith(one('[data-results]',doc))
   for(const old of all('[data-groups]')){const next=one('[data-groups]',doc);if(next)old.replaceWith(next)}
  }
  return all('[data-take]',one('[data-results]',doc)||doc).concat(all('[data-results] [data-take]')).filter((x,i,list)=>list.findIndex(y=>y.dataset.take===x.dataset.take)===i&&x.isConnected)
 }

 const due=form=>Number(one('[data-due]',form)?.dataset.value||0)
 const paying=form=>form.dataset.payments&&table(form,form.dataset.payments)
 // Pay with one way, for what is still open or for a given amount.
 function pay(form,id,title,amount,asks,upto){
  const lines=paying(form)
  // The usual way was only a suggestion, so another way takes its place.
  for(const old of all('[data-line][data-suggested]',lines))if(cell(old,form.dataset.tender).value!==String(id))dropLine(old)
  // A way that asks for a number, such as a gift card, has a line for each card.
  const free=x=>!asks||!cell(x,asks)?.value
  const row=all('[data-line]',lines).find(x=>cell(x,form.dataset.tender).value===String(id)&&free(x))
  const others=all('[data-line]',lines).filter(x=>x!==row).reduce((n,x)=>n+Number(cell(x,form.dataset.paid).value||0),0)
  const open=Math.max(0,round(Number(one('[data-total]',form)?.dataset.value||0)-others))
  delete row?.dataset.suggested
  const line=row||all('[data-line]',lines).find(x=>!cell(x,form.dataset.tender).value)||addLine(lines)
  cell(line,form.dataset.tender).value=id
  const input=cell(line,form.dataset.paid)
  // How much a card can pay is known when its number is.
  const limit=upto&&one('[data-show="'+upto+'"]',form),most=limit?Number(limit.dataset.value||0):open
  input.value=asks?'':(amount??Math.min(open,most)).toFixed(2)
  if(asks)line.dataset.asks=asks;else delete line.dataset.asks
  const text=one('[data-title]',line);if(text)text.textContent=title||''
  told(form)
  return asks?cell(line,asks):input
 }
 // The number of a card says what is on it. That pays for what is still open.
 function cards(form,lines){
  const table=paying(form)
  if(!table||!form.dataset.holds)return
  all('[data-line]',table).forEach((row,i)=>{
   const code=row.dataset.asks&&cell(row,row.dataset.asks)?.value||'',has=Number(lines?.[form.dataset.payments]?.find(x=>x._row===i)?.[form.dataset.holds]?.input||0)
   if(!code||row.dataset.card===code||!(has>0))return
   row.dataset.card=code
   const others=all('[data-line]',table).filter(x=>x!==row).reduce((n,x)=>n+Number(cell(x,form.dataset.paid).value||0),0)
   const open=Math.max(0,round(Number(one('[data-total]',form)?.dataset.value||0)-others)),input=cell(row,form.dataset.paid)
   if(!Number(input.value)&&open){input.value=Math.min(open,has).toFixed(2);told(form)}
  })
 }
 // The notes a customer is likely to hand over for an amount.
 function notes(amount){
  const out=[amount]
  for(const note of [1,5,10,20,50,100]){
   const up=Math.ceil(round(amount/note))*note
   if(up>amount&&!out.includes(up))out.push(up)
  }
  return out.slice(0,5)
 }
 let shownFor
 function offer(form){
  const box=one('[data-notes]',form)
  if(!box)return
  const id=box.dataset.notes,row=all('[data-line]',paying(form)).find(x=>cell(x,form.dataset.tender).value===id)
  const others=all('[data-line]',paying(form)).filter(x=>x!==row).reduce((n,x)=>n+Number(cell(x,form.dataset.paid).value||0),0)
  const open=round(Number(one('[data-total]',form)?.dataset.value||0)-others),key=open+'/'+box.childElementCount
  if(key===shownFor)return
  const money=new Intl.NumberFormat(document.documentElement.lang||'en',{style:'currency',currency:box.dataset.unit||'USD'})
  box.replaceChildren(...open>0?notes(open).map((n,i)=>{
   const b=document.createElement('button')
   b.type='button';b.dataset.note=n.toFixed(2);b.textContent=i?money.format(n).replace(/[.,]00$/,''):say('Exact')
   return b
  }):[])
  shownFor=open+'/'+box.childElementCount
 }
 const fresh=box=>{for(const x of all('dialog [data-problem]',box))x.hidden=true}
 document.addEventListener('bk-calculated',e=>{
  const form=e.target
  if(!form.matches('[data-entry]'))return
  fresh(form)
  const left=due(form),lines=all('[data-line]',table(form,form.dataset.entry)).length
  // An empty field of a line says what the document gives it.
  all('[data-line]',table(form,form.dataset.entry)).forEach((row,i)=>{
   const line=e.detail?.lines?.[form.dataset.entry]?.find(x=>x._row===i)
   for(const x of all('[data-own]',row)){const v=line?.[/\[(\w+)\]$/.exec(x.name)?.[1]];if(v)x.placeholder=v.input}
   const kind=form.dataset.mark&&line?.[form.dataset.mark]?.input
   if(kind)row.dataset.mark=kind
   // A line of another kind, such as a gift card, starts with its own field.
   const sort=form.dataset.kind&&line?.[form.dataset.kind]?.input
   if(sort!==undefined&&sort!==''&&row.dataset.kind!==String(sort)){
    const first=row.dataset.kind===undefined&&one('[data-lead="'+sort+'"]',row)
    row.dataset.kind=sort
    if(first&&!first.value)first.focus()
   }
   // How many pieces one of this line holds, for the numbers it needs.
   if(form.dataset.packsize)row.dataset.each=line?.[form.dataset.packsize]?.input||1
  })
  form.dataset.state=!lines?'empty':left>0?'open':'covered'
  for(const b of all('[data-needs]')){
   const on=b.dataset.needs==='lines'?lines>0:b.dataset.needs==='paid'?lines>0&&left<=0:true
   b.disabled=!on
  }
  for(const x of all('[data-mirror]')){const from=one('[data-show="'+x.dataset.mirror+'"]:not([data-line] *)',form);if(from)x.textContent=from.textContent}
  for(const x of all('[data-units]'))x.textContent=String(round(all('[data-line]',table(form,form.dataset.entry)).reduce((n,row)=>n+Number(cell(row,form.dataset.amount)?.value||0),0)))
  offer(form);cards(form,e.detail?.lines)
  if('asking' in form.dataset)askNumber(form,true)
 })
 // Every piece with a serial number needs its own before anyone pays. Asking for
 // it afterwards would keep the customer waiting with the money on the counter.
 function unnumbered(form){
  for(const row of form.dataset.numbered?all('[data-line]',table(form,form.dataset.entry)):[]){
   const text=cell(row,form.dataset.numbered)?.value||''
   if(row.dataset.mark!=='Serial'||text.includes('..'))continue
   const wanted=Number(cell(row,form.dataset.amount)?.value||0)*(Number(row.dataset.each)||1),given=text.split(/[,;\n]/).filter(x=>x.trim()).length
   if(given!==wanted)return {row,wanted,given}
  }
 }
 function askNumber(form,again){
  const open=unnumbered(form)
  if(!open){delete form.dataset.asking;return false}
  const input=cell(open.row,form.dataset.numbered),left=open.wanted-open.given,title=one('[data-title]',open.row)?.textContent.trim()||say('This line')
  const box=all('[data-problem]',form).find(x=>!x.closest('dialog'))
  const text=left<0?say('{1} has more serial numbers than pieces.',title):left===1?open.given?say('{1} needs 1 more serial number. Scan or type it first.',title):say('{1} needs 1 serial number. Scan or type it first.',title):open.given?say('{1} needs {2} more serial numbers. Scan or type them first.',title,left):say('{1} needs {2} serial numbers. Scan or type them first.',title,open.wanted)
  if(box){box.textContent=text;box.hidden=false}else if(!again)notice(text)
  form.dataset.asking=''
  if(again)return true
  mark(open.row);beep(false);input.focus()
  return true
 }
 document.addEventListener('click',e=>{
  const form=entry(),at=x=>e.target.closest?.(x)
  if(!form)return
  let b
  if(b=at('[data-take]')){put(b.dataset.take,b.dataset.title);back()}
  else if(b=at('[data-by]')){step(b.closest('[data-line]'),Number(b.dataset.by));back()}
  else if(b=at('[data-group]')){
   e.preventDefault()
   const url=new URL(b.href);history.replaceState(null,'',url)
   search(field()?.value||'',url.href).catch(()=>notice(say('The server did not answer.')));back()
  }else if(b=at('[data-tender]:not(form)')){
   const input=pay(form,b.dataset.tender,b.dataset.title,undefined,b.dataset.asks,b.dataset.upto)
   input.focus();input.select()
  }else if(b=at('[data-note]')){
   const box=b.closest('[data-notes]')
   pay(form,box.dataset.notes,box.dataset.title,Number(b.dataset.note)).focus()
  }else if(b=at('[data-show-dialog]')){
   if('pay' in b.dataset&&askNumber(form))return
   const box=document.getElementById(b.dataset.showDialog)
   if(box&&!box.open){box.showModal();box.dispatchEvent(new Event('bk-open',{bubbles:true}))}
  }else if(b=at('[data-close]'))b.closest('dialog')?.close()
  else if(b=at('[data-empty]:is(button)')){
   for(const row of all('[data-line]',form))dropLine(row)
   form.reset();forgetKept(form);form.sent=false;delete form.dataset.dirty
   location.assign(pageBase+(b.dataset.empty||location.pathname))
  }
 })
 // Opening the payment suggests the usual way for the whole amount.
 document.addEventListener('bk-open',e=>{
  const form=entry(),first=one('[data-first]',e.target)
  if(form)fresh(form)
  if(!form||!first||!paying(form))return
  const input=all('[data-line]',paying(form)).length?null:pay(form,first.dataset.tender,first.dataset.title)
  if(input){input.closest('[data-line]').dataset.suggested='';if(fine){input.focus();input.select()}}
  offer(form)
 })
 document.addEventListener('close',e=>{if(e.target.matches?.('dialog'))back()},true)
 document.addEventListener('input',e=>{
  if(e.isTrusted)delete e.target.closest?.('[data-suggested]')?.dataset.suggested
  if(!e.target.matches?.('[data-enter]'))return
  clearTimeout(wait)
  // A code from a scanner is complete before this runs.
  wait=setTimeout(()=>search(e.target.value.replace(/^\d+(?:[.,]\d+)?\s*[*×x]\s*/i,'')).catch(()=>{}),180)
 })
 document.addEventListener('keydown',e=>{
  const form=entry(),input=field()
  if(!form||e.ctrlKey||e.metaKey||e.altKey||e.isComposing)return
  if(e.target===input){
   const latest=one('[data-latest]',form)||all('[data-line]',table(form,form.dataset.entry)).at(-1)
   if(e.key==='Enter'){
    e.preventDefault();clearTimeout(wait);asked++
    const text=input.value;input.value=''
    if(text.trim())enterCode(text)
    else one('[data-pay]:not(:disabled)')?.click()
   }else if(e.key==='Escape'&&input.value){input.value='';search('').catch(()=>{})}
   else if(!input.value&&latest&&(e.key==='+'||e.key==='-')){e.preventDefault();step(latest,e.key==='+'?1:-1)}
   return
  }
  if(e.key==='Enter'&&form.contains(e.target)&&e.target.matches('input:not([type=checkbox])')&&e.target.closest('[data-line]')){
   // lines.js would start another line. Here the line is done.
   e.preventDefault();e.stopImmediatePropagation()
   if(e.target.closest('[data-lines]')===paying(form))one('[data-finish]',form)?.click()
   else back()
   return
  }
  // Typing or scanning anywhere on the page goes to the entry field.
  if(input&&e.key.length===1&&e.key!==' '&&!one('dialog[open]')&&!e.target.closest('input,select,textarea,button,[contenteditable],[popover]:popover-open'))input.focus()
  if(e.key==='Enter'&&!one('dialog[open]')&&e.target===document.body)one('[data-pay]:not(:disabled)')?.click()
 },true)

 // A page after the sale, with data-then="/till", takes the next code as well.
 let typed='',last=0
 document.addEventListener('keydown',e=>{
  const next=one('[data-then]')
  if(entry()||!next||e.ctrlKey||e.metaKey||e.altKey||e.target.closest('input,select,textarea'))return
  if(e.timeStamp-last>300)typed=''
  last=e.timeStamp
  if(e.key.length===1&&e.key!==' ')typed+=e.key
  else if(e.key==='Enter'&&typed.length>2){
   e.preventDefault();location.assign(pageBase+next.dataset.then+'?enter='+encodeURIComponent(typed))
  }
 },true)

 // A number that goes along with another one of its line, such as how much of
 // what comes back can be sold again, until somebody changes it.
 document.addEventListener('input',e=>{
  if('with' in (e.target.dataset||{}))return void(e.target.dataset.apart=e.target.value===''?'':'yes')
  for(const x of all('[data-with]',entry()||document))if(x.dataset.apart!=='yes'){const from=cell(x.closest('[data-line]')||document,x.dataset.with);if(from)x.value=from.value}
 },true)

 // Count notes and coins: the pieces add up to the amount.
 document.addEventListener('input',e=>{
  const box=e.target.closest?.('[data-pieces]')
  if(!box||!e.target.dataset.worth)return
  const sum=all('[data-worth]',box).reduce((n,x)=>n+Math.round(Number(x.dataset.worth)*100)*Math.max(0,Math.floor(Number(x.value)||0)),0)/100
  const total=one('[name="'+box.dataset.pieces+'"]',box.closest('form'))
  if(!total)return
  total.value=sum.toFixed(2)
  total.dispatchEvent(new Event('input',{bubbles:true}))
 })
 document.addEventListener('DOMContentLoaded',()=>{
  const form=entry()
  if(form){
   // Lines that are there already, from a saved document, count from the start.
   const clean=!('dirty' in form.dataset)
   if(one('[data-line]',form)){told(form);if(clean)delete form.dataset.dirty}
   back()
   const url=new URL(location.href),code=url.searchParams.get('enter')
   if(code){url.searchParams.delete('enter');history.replaceState(null,'',url);enterCode(code)}
  }
  one('[data-focus]')?.focus()
 })
})()

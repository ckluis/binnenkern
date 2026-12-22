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
 // The same item counts up, unless its line was given something of its own.
 const plain=row=>all('[data-own]',row).every(x=>!x.value||x.value==='0')
 function put(id,title,count=1){
  const form=entry(),name=form?.dataset.entry,lines=form&&table(form,name)
  if(!lines||!id)return
  let row=all('[data-line]',lines).find(x=>cell(x,form.dataset.item)?.value===String(id)&&plain(x))
  if(row){
   const amount=cell(row,form.dataset.amount)
   amount.value=round(Number(amount.value||0)+count)
  }else{
   row=all('[data-line]',lines).find(x=>!cell(x,form.dataset.item)?.value)||addLine(lines)
   cell(row,form.dataset.item).value=id
   cell(row,form.dataset.amount).value=round(count)
   const text=one('[data-title]',row);if(text)text.textContent=title||''
  }
  mark(row);told(form)
 }
 function step(row,by){
  const form=row.closest('form'),amount=cell(row,form.dataset.amount),next=round(Number(amount.value||0)+by)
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
    const response=await fetch('/api/codes?code='+encodeURIComponent(code))
    const found=response.ok?(await response.json()).filter(x=>x.route===from):[]
    if(found.length===1){beep(true);return put(found[0].id,found[0].title,count)}
    const tiles=await search(code)
    if(tiles.length===1){beep(true);put(tiles[0].dataset.put,tiles[0].dataset.title,count);return search('')}
    beep(false)
    if(field()&&tiles.length)field().value=text
    notice(tiles.length?tiles.length+' items fit. Choose one.':'Nothing found for '+code+'.')
   }catch{notice('The server did not answer. Scan it again.')}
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
  return all('[data-put]',one('[data-results]',doc)||doc).concat(all('[data-results] [data-put]')).filter((x,i,list)=>list.findIndex(y=>y.dataset.put===x.dataset.put)===i&&x.isConnected)
 }

 const due=form=>Number(one('[data-due]',form)?.dataset.value||0)
 const paying=form=>form.dataset.payments&&table(form,form.dataset.payments)
 // Pay with one way, for what is still open or for a given amount.
 function pay(form,id,title,amount){
  const lines=paying(form),row=all('[data-line]',lines).find(x=>cell(x,form.dataset.tender).value===String(id))
  const mine=row?Number(cell(row,form.dataset.paid).value||0):0,open=round(due(form)+mine)
  const line=row||all('[data-line]',lines).find(x=>!cell(x,form.dataset.tender).value)||addLine(lines)
  cell(line,form.dataset.tender).value=id
  const input=cell(line,form.dataset.paid)
  input.value=(amount??open).toFixed(2)
  const text=one('[data-title]',line);if(text)text.textContent=title||''
  told(form)
  return input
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
   b.type='button';b.dataset.note=n.toFixed(2);b.textContent=i?money.format(n).replace(/[.,]00$/,''):'Exact'
   return b
  }):[])
  shownFor=open+'/'+box.childElementCount
 }
 document.addEventListener('bk-calculated',e=>{
  const form=e.target
  if(!form.matches('[data-entry]'))return
  const left=due(form),lines=all('[data-line]',table(form,form.dataset.entry)).length
  form.dataset.state=!lines?'empty':left>0?'open':'covered'
  for(const b of all('[data-needs]')){
   const on=b.dataset.needs==='lines'?lines>0:b.dataset.needs==='paid'?lines>0&&left<=0:true
   b.disabled=!on
  }
  for(const x of all('[data-mirror]')){const from=one('[data-show="'+x.dataset.mirror+'"]:not([data-line] *)',form);if(from)x.textContent=from.textContent}
  for(const x of all('[data-units]'))x.textContent=String(round(all('[data-line]',table(form,form.dataset.entry)).reduce((n,row)=>n+Number(cell(row,form.dataset.amount)?.value||0),0)))
  offer(form)
 })
 document.addEventListener('click',e=>{
  const form=entry(),at=x=>e.target.closest?.(x)
  if(!form)return
  let b
  if(b=at('[data-put]')){put(b.dataset.put,b.dataset.title);back()}
  else if(b=at('[data-by]')){step(b.closest('[data-line]'),Number(b.dataset.by));back()}
  else if(b=at('[data-group]')){
   e.preventDefault()
   const url=new URL(b.href);history.replaceState(null,'',url)
   search(field()?.value||'',url.href).catch(()=>notice('The server did not answer.'));back()
  }else if(b=at('[data-tender]:not(form)')){
   const input=pay(form,b.dataset.tender,b.dataset.title)
   input.focus();input.select()
  }else if(b=at('[data-note]')){
   const box=b.closest('[data-notes]')
   pay(form,box.dataset.notes,box.dataset.title,Number(b.dataset.note)).focus()
  }else if(b=at('[data-show-dialog]')){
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
  if(!form||!first||!paying(form))return
  const input=all('[data-line]',paying(form)).length?null:pay(form,first.dataset.tender,first.dataset.title)
  if(input&&fine){input.focus();input.select()}
  offer(form)
 })
 document.addEventListener('close',e=>{if(e.target.matches?.('dialog'))back()},true)
 document.addEventListener('input',e=>{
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
  if(entry())back()
  one('[data-focus]')?.focus()
 })
})()

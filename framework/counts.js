// Count along a list, such as the goods to pick or to unpack. A scan counts one
// up, and a touch or the keyboard does the same. The form saves as any other.
;(()=>{
 const round=n=>Math.round(n*1e6)/1e6,same=(x,y)=>x.toLowerCase()===y.toLowerCase()
 const lines=form=>all('[data-line]',form).filter(row=>one('[data-count]',row))
 const wanted=row=>Number(one('[data-count]',row).max)||0,has=row=>Number(one('[data-count]',row).value)||0
 function show(form){
  let done=0
  const rows=lines(form)
  for(const row of rows){
   const n=has(row),of=wanted(row)
   row.dataset.counted=n>=of?'all':n>0?'part':'none'
   if(n>=of)done++
  }
  for(const x of all('[data-counted-lines]',form))x.textContent=done
  for(const x of all('progress[data-counted-bar]',form)){x.max=rows.length||1;x.value=done}
  form.dataset.counted=done===rows.length?'all':rows.some(row=>has(row))?'part':'none'
 }
 const numbers=row=>one('[data-count-numbers],[data-list-of]',row),size=row=>Number(row.dataset.each)||1
 const fire=input=>input.dispatchEvent(new Event('input',{bubbles:true}))
 // What a line counts more or less belongs to the batch that was scanned last.
 function set(row,n,name){
  const input=one('[data-count]',row),of=wanted(row),was=has(row),field=numbers(row)
  if(n>of&&was>=of){notice(say('You have all {1} of these.',of));return false}
  n=round(Math.min(Math.max(n,0),of));input.value=n
  if(field&&row.dataset.mark==='Batch'){
   const list=read(field.value)
   if(name&&!list.some(x=>same(x.name,name)))list.push({name,n:0})
   else if(name)list.push(...list.splice(list.findIndex(x=>same(x.name,name)),1))
   let more=(list.length===1?n:n-was)*size(row)
   if(list.length===1)list[0].n=0
   while(list.length&&more){
    const last=list.at(-1),left=last.n+more
    if(left>0){last.n=left;more=0}else{list.pop();more=left}
   }
   field.value=list.map(x=>x.name+' x '+round(x.n)).join(', ');fire(field)
  }
  if(field&&row.dataset.mark==='Serial'){
   const list=read(field.value).map(x=>x.name),most=Math.round(n*size(row))
   if(list.length>most){field.value=list.slice(0,most).join(', ');fire(field)}
  }
  fire(input)
  return true
 }
 function mark(row){
  for(const x of all('[data-latest]',row.closest('form')))delete x.dataset.latest
  row.dataset.latest='';row.scrollIntoView({block:'center',behavior:'smooth'})
 }
 // "B-12 x 10, B-13" as a list.
 const read=text=>text.split(/[,;\n]/).map(x=>/^\s*(.+?)(?:\s*[x×*]\s*(\d+(?:\.\d+)?))?\s*$/i.exec(x)).filter(Boolean).map(x=>({name:x[1],n:Number(x[2]||1)}))
 let turn=Promise.resolve()
 // A list to tick off, such as assets to look for. The code of a row sends the
 // form in it. What is not in the list opens on the page that data-ticks names.
 function tick(list,code){
  const row=all('[data-tick]',list).find(row=>row.dataset.tick.split('\n').some(x=>x.trim()&&same(x.trim(),code)))
  if(!row){wrong();if(typed)try{sessionStorage.setItem('bk-typed',typed)}catch{};if(list.dataset.ticks)location.assign(pageBase+list.dataset.ticks+encodeURIComponent(code));else notice(say('{1} is not on this list.',code));return}
  if(Date.now()-Number(row.dataset.ticked||0)<5000){wrong();return notice(say('{1} is counted already.',code))}
  good();row.dataset.ticked=Date.now();one('form',row).requestSubmit()
 }
 window.countCode=text=>{
  text=text.trim()
  const form=one('form[data-counts]'),list=form?null:one('[data-ticks]')
  if(text&&list){tick(list,text);return turn}
  if(!text||!form)return turn
  return turn=turn.then(async()=>{
   const many=/^(\d+(?:[.,]\d+)?)\s*[*×x]\s*(.+)$/i.exec(text),times=many?Number(many[1].replace(',','.')):1,code=(many?many[2]:text).trim()
   const codes=row=>Object.fromEntries((row.dataset.codes||'').split('\n').filter(x=>x.trim()).map(x=>{const at=/^(.*?)(?:\s+x\s+(\d+(?:\.\d+)?))?$/.exec(x.trim());return [at[1],Number(at[2]||1)]}))
   // The line that still needs some goes first.
   const pick=list=>list.find(row=>has(row)<wanted(row))||list[0]
   let row=pick(lines(form).filter(row=>Object.keys(codes(row)).some(x=>same(x,code))))
   if(row){
    if(row.dataset.mark==='Serial'&&numbers(row)){wrong();mark(row);return notice(say('Scan the serial number of this one.'))}
    const by=Number(codes(row)[Object.keys(codes(row)).find(x=>same(x,code))])||1
    if(set(row,has(row)+by*times)){good();mark(row)}else wrong()
    return
   }
   try{
    const response=await fetch(service('/api/codes?code=')+encodeURIComponent(code)),found=response.ok?await response.json():[]
    for(const x of found){
     row=pick(lines(form).filter(row=>row.dataset.item===String(x.of)&&numbers(row)))
     if(!row)continue
     // The numbers in this place are known once the field has loaded them.
     const offer=numbers(row).closest?.('[data-numbers]')?.offer
     if(offer&&!offer.numbers.some(y=>same(y.name,x.title)&&!y.held)){wrong();mark(row);return notice(say('{1} is not in stock here.',x.title))}
     if(row.dataset.mark==='Serial'){
      const field=numbers(row),list=read(field.value).map(y=>y.name)
      if(list.some(y=>same(y,x.title))){wrong();return notice(say('{1} is counted already.',x.title))}
      if(!set(row,has(row)+1/size(row)))return wrong()
      field.value=[...list,x.title].join(', ');fire(field)
     }else{
      // Scanned after counting, the batch belongs to what is counted.
      const names=has(row)>0&&!numbers(row).value.trim()
      if(!set(row,has(row)+(names?0:times),x.title))return wrong()
     }
     good();return mark(row)
    }
    wrong();notice(found.length?say('{1} is not on this list.',found[0].title):say('Nothing found for {1}.',code))
   }catch{notice(say('The server did not answer. Scan it again.'))}
  })
 }
 const good=()=>navigator.vibrate?.(20),wrong=()=>navigator.vibrate?.([60,40,60])
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('form[data-counts] :is([data-count-by],[data-count-all])')
  if(!button)return
  const row=button.closest('[data-line]')
  if(!row){for(const x of lines(button.form))set(x,wanted(x));return}
  if('countAll' in button.dataset)set(row,has(row)>=wanted(row)?0:wanted(row));else set(row,has(row)+Number(button.dataset.countBy))
  mark(row)
 })
 document.addEventListener('input',e=>{const form=e.target.closest?.('form[data-counts]');if(form)show(form)})
 document.addEventListener('keydown',e=>{
  if(e.key!=='Enter'||!e.target.matches?.('[data-count-code]')||e.isComposing)return
  e.preventDefault()
  const text=e.target.value
  typed=Date.now();e.target.value='';window.countCode(text)
 })
 // A scanner that types goes on typing after the page has changed.
 let typed=0
 const back=()=>{if(typed&&Date.now()-typed<5000&&(!document.activeElement||document.activeElement===document.body))one('[data-count-code]')?.focus()}
 const start=()=>{back();for(const form of all('form[data-counts]:not([data-counted])'))show(form)}
 new MutationObserver(start).observe(document.documentElement,{childList:true,subtree:true})
 document.addEventListener('DOMContentLoaded',()=>{try{typed=Number(sessionStorage.getItem('bk-typed'))||0;sessionStorage.removeItem('bk-typed')}catch{};start()})
 document.addEventListener('reset',e=>{if(e.target.matches('form[data-counts]'))queueMicrotask(()=>show(e.target))})
})()

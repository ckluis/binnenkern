// Batches and serial numbers: choose them from what is in stock, type them or
// scan them. The text field holds the answer, so all of it works without this.
;(()=>{
 const round=n=>Math.round(n*1e6)/1e6
 const read=text=>text.split(/[,;\n]/).map(x=>x.trim().replace(/\s+/g,' ')).filter(Boolean).map(x=>{
  const m=/^(.+?)(?:\s+[x×*]\s*([\d.]+))?(?:\s+(?:exp\.?|expires|until)\s+(\S+))?$/i.exec(x)
  const run=/^(.*?)(\d+)\s*\.\.\s*(.*?)(\d+)$/.exec(m[1])
  return {name:m[1],quantity:m[2]?Number(m[2]):null,more:m[3]?' exp '+m[3]:'',count:run?Math.max(1,Number(run[4])-Number(run[2])+1):1}
 })
 const same=(x,y)=>x.toLowerCase()===y.toLowerCase()
 const input=box=>one('[data-list-of]',box)
 const amount=box=>one('[name="'+CSS.escape(box.dataset.amount||'')+'"]',box.closest('form'))
 // One unit of the amount can hold several, such as a box with twelve pieces.
 const each=box=>Number(box.dataset.each)||1
 const wanted=box=>round(Number(amount(box)?.value||box.dataset.quantity||0)*each(box))
 const serial=box=>box.dataset.kind==='Serial'
 function write(box,list){
  const field=input(box)
  field.value=list.map(x=>x.name+(serial(box)||x.quantity===null?'':' x '+round(x.quantity))+x.more).join(', ')
  field.dispatchEvent(new Event('input',{bubbles:true}))
 }
 // A place can depend on another field, such as the warehouse of a count.
 function placeOf(box){
  const by=box.dataset.placeBy&&one('[name="'+box.dataset.placeBy+'"]',box.closest('form'))
  return by?JSON.parse(box.dataset.places||'{}')[by.value]||'':box.dataset.place||''
 }
 async function load(box){
  const q=new URLSearchParams({item:box.dataset.item,place:placeOf(box),quantity:wanted(box),way:box.dataset.way||'out',with:box.dataset.with||'',among:box.dataset.among||''})
  const key=q.toString()
  if(box.dataset.loaded===key)return draw(box)
  box.dataset.loaded=key
  try{
   const response=await fetch(service('/api/numbers/')+box.dataset.numbers+'?'+q)
   if(!response.ok||box.dataset.loaded!==key)return
   box.offer=await response.json()
  }catch{delete box.dataset.loaded;return}
  draw(box)
 }
 // What cannot leave from here is told at once, not after saving. The number
 // somebody is still typing waits until they are done with the field.
 function offAt(box,list){
  const known=box.offer?.numbers
  if(!known||box.dataset.way==='in'||box.dataset.with||!placeOf(box)||known.some(x=>x.open))return ''
  for(const x of document.activeElement===input(box)?list.slice(0,-1):list){
   if(x.count>1)continue
   const here=known.find(y=>same(y.name,x.name))
   if(!here)return say('{1} is not in stock here.',x.name)
   if(here.held)return say('{1} cannot be used now.',here.name)
  }
  return ''
 }
 function draw(box){
  const list=read(input(box).value),offer=box.offer,out=one('[data-offer]',box),told=one('[data-said]',box),want=wanted(box)
  const fresh=box.dataset.way==='in'&&!box.dataset.with
  if(offer&&out){
   out.replaceChildren()
   for(const x of offer.numbers.slice(0,60)){
    const mine=list.find(y=>same(y.name,x.name)),chip=document.createElement('button')
    chip.type='button';chip.className='lot';chip.dataset.lot=x.name;chip.setAttribute('aria-pressed',String(!!mine))
    chip.disabled=!!x.held&&!mine
    const name=document.createElement('span'),more=document.createElement('small')
    name.textContent=x.name
    more.textContent=[serial(box)?'':(mine?round(mine.quantity??x.quantity)+' of '+x.quantity:x.quantity),x.held||(x.expiry?'until '+x.expiry:'')].filter(Boolean).join(' · ')
    chip.append(name);if(more.textContent)chip.append(more)
    out.append(chip)
   }
   out.hidden=!offer.numbers.length
   if(offer.numbers.length>60){const more=document.createElement('small');more.textContent=say('{1} more. Type or scan the number.',offer.numbers.length-60);out.append(more)}
  }
  if(!told)return
  const off=offAt(box,list)
  if(off){told.classList.toggle('short',true);told.textContent=off;return}
  const known=list.reduce((sum,x)=>sum+(x.quantity??(serial(box)?x.count:0)),0),loose=!serial(box)&&list.some(x=>x.quantity===null)
  told.classList.toggle('short',list.length>0&&!loose&&round(known)!==round(want))
  told.textContent=list.length?(loose?'':say('{1} of {2} numbered',round(known),round(want))):want?offer?.suggestion&&!(box.dataset.named&&offer.numbers.filter(x=>!x.held).length>1)?say('Takes {1}',offer.suggestion):fresh?box.dataset.auto||'':serial(box)||box.dataset.named?say('Choose {1}',round(want)):'':''
 }
 function toggle(box,name){
  const list=read(input(box).value),at=list.findIndex(x=>same(x.name,name)),x=box.offer?.numbers.find(x=>same(x.name,name))
  if(at>=0)list.splice(at,1)
  else{
   const left=wanted(box)-list.reduce((sum,x)=>sum+(x.quantity??1),0)
   list.push({name,quantity:serial(box)?null:Math.max(0,Math.min(left,x?.quantity??left))||x?.quantity||1,more:''})
  }
  const field=amount(box)
  if(field&&field.value===''&&at<0){field.value=round(list.reduce((sum,x)=>sum+(x.quantity??1),0)/each(box));field.dispatchEvent(new Event('input',{bubbles:true}))}
  write(box,list)
 }
 // A scanned number joins the list. Scanning a batch again counts one more.
 function scanned(box,code){
  const list=read(input(box).value),x=list.find(x=>same(x.name,code))
  if(x&&serial(box)){notice(say('{1} is on the list already.',code));return}
  if(x)x.quantity=(x.quantity??1)+1
  else list.push({name:code.replace(/[,;\n]/g,' '),quantity:serial(box)?null:1,more:''})
  const field=amount(box),count=list.reduce((sum,x)=>sum+(x.quantity??x.count),0)
  if(field&&count>round(Number(field.value)*each(box))&&(!field.max||count<=round(Number(field.max)*each(box)))){field.value=round(count/each(box));field.dispatchEvent(new Event('input',{bubbles:true}))}
  write(box,list)
 }
 document.addEventListener('toggle',e=>{
  if(e.newState==='open'||e.target.open)for(const box of all('[data-numbers]',e.target))load(box)
 },true)
 const boxes=()=>{for(const box of all('[data-numbers]'))if(!box.closest('[popover]')&&!box.closest('details:not([open])'))load(box)}
 document.addEventListener('bk-refresh',boxes)
 boxes()
 const waits=new WeakMap()
 document.addEventListener('input',e=>{
  if(!e.target.form)return
  for(const box of all('[data-numbers]',e.target.form)){
   if(e.target===input(box))draw(box)
   else if(e.target===amount(box)||e.target.name===box.dataset.placeBy){clearTimeout(waits.get(box));waits.set(box,setTimeout(()=>load(box),160))}
  }
 })
 document.addEventListener('focusout',e=>{if(e.target.matches?.('[data-list-of]'))setTimeout(()=>{const box=e.target.closest('[data-numbers]');if(box)draw(box)})})
 document.addEventListener('click',e=>{
  const chip=e.target.closest?.('[data-lot]')
  if(chip)toggle(chip.closest('[data-numbers]'),chip.dataset.lot)
 })
 // A hand scanner types the code and presses Enter. That must not save yet.
 document.addEventListener('keydown',e=>{
  if(e.key!=='Enter'||!e.target.matches?.('[data-list-of]')||e.metaKey||e.ctrlKey)return
  e.preventDefault()
  const field=e.target,parts=field.value.split(/[,;\n]/),code=parts.pop().trim()
  if(!code)return
  field.value=parts.join(',')
  const m=read(code)[0]
  if(m.quantity!==null||m.count>1||m.more)write(field.closest('[data-numbers]'),[...read(field.value),m])
  else scanned(field.closest('[data-numbers]'),code)
 })

 // The camera of a phone reads bar codes where the browser knows how.
 const able='BarcodeDetector' in window&&!!navigator.mediaDevices?.getUserMedia
 if(able)document.documentElement.classList.add('camera')
 let stream,running
 async function look(found,near){
  const view=document.createElement('dialog');view.className='scanner'
  const video=document.createElement('video'),said=document.createElement('p'),close=document.createElement('button')
  video.playsInline=true;video.muted=true;said.setAttribute('role','status');said.textContent=say('Hold a code in front of the camera.')
  close.type='button';close.className='outline';close.textContent=say('Done')
  close.addEventListener('click',()=>view.close())
  view.append(video,said,close)
  // Inside an open form, because a dialog elsewhere would close it.
  ;(near.closest('[popover]')||document.body).append(view);view.showModal()
  view.addEventListener('close',()=>{running=false;stream?.getTracks().forEach(x=>x.stop());view.remove()})
  try{stream=await navigator.mediaDevices.getUserMedia({video:{facingMode:'environment'}})}
  catch{said.textContent=say('The camera is not available. Allow it in your browser, or type the code.');return}
  if(!view.open){stream.getTracks().forEach(x=>x.stop());return}
  video.srcObject=stream;await video.play()
  const detector=new BarcodeDetector();let last='',at=0
  running=true
  while(running){
   try{
    const code=(await detector.detect(video))[0]?.rawValue?.trim()
    // The same code in view counts once.
    if(code&&(code!==last||Date.now()-at>2500)){last=code;at=Date.now();said.textContent=code;navigator.vibrate?.(60);if(await found(code)===true)view.close()}
   }catch{}
   await new Promise(done=>setTimeout(done,180))
  }
 }
 async function find(code){
  const response=await fetch(service('/api/codes?code=')+encodeURIComponent(code))
  const list=response.ok?await response.json():[]
  location.assign(pageBase+(list.length===1&&list[0].href||'/search?q='+encodeURIComponent(code)))
  return true
 }
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('[data-scan]')
  if(!button)return
  e.preventDefault()
  const box=button.closest('[data-numbers]')
  if(!box&&button.dataset.scan==='enter'){look(enterCode,button);return}
  if(!box&&button.dataset.scan==='count'){look(countCode,button);return}
  look(box?code=>{scanned(box,code)}:find,button)
 })
})()

// Timelines: drag a bar to move it, or an end of it to make it longer or shorter.
let span,spun=false
const dayShift=(day,n)=>{const d=new Date(day+'T00:00:00Z');d.setUTCDate(d.getUTCDate()+n);return d.toISOString().slice(0,10)}
function spanSaved(bar,first,last){
 const plan=bar.closest('[data-plan]')
 if(!first&&!last)return
 const from=dayShift(bar.dataset.from,first),until=dayShift(bar.dataset.until,last)
 if(from>until)return notice(say('The start cannot be after the end.'))
 return submit(bar.dataset.action,new URLSearchParams([[bar.dataset.version,bar.dataset.revision],[plan.dataset.start,from],[plan.dataset.end,until]]))
}
function drawSpan(bar,first,last,day){
 const x=Number(bar.dataset.x),wide=Number(bar.dataset.width)
 const box=one('[data-bar]',bar)
 box.setAttribute('x',x+first*day);box.setAttribute('width',Math.max(day,wide+(last-first)*day))
 for(const edge of all('[data-edge]',bar))edge.setAttribute('x',edge.dataset.edge==='from'?x+first*day:x+wide+last*day-8)
 for(const text of all('text',bar))text.setAttribute('x',Number(text.dataset.x)+(text.dataset.at==='end'?last:first)*day)
}
document.addEventListener('pointerdown',e=>{
 const bar=e.target.closest?.('[data-span]')
 if(!bar||e.button||busy)return
 span={bar,at:e.clientX,edge:bar.dataset.free?e.target.closest('[data-edge]')?.dataset.edge||'both':'',day:Number(bar.closest('[data-plan]').dataset.day),n:0,moved:false}
 if(!span.edge||e.pointerType==='touch'&&!bar.matches(':focus'))span.edge=''
 else{e.preventDefault();bar.focus({preventScroll:true});bar.setPointerCapture(e.pointerId);drag=bar}
})
document.addEventListener('pointermove',e=>{
 if(!span?.edge)return
 const n=Math.round((e.clientX-span.at)/span.day)
 if(Math.abs(e.clientX-span.at)>4)span.moved=true
 if(n===span.n)return
 const length=Number(span.bar.dataset.length)
 span.n=span.edge==='from'?Math.min(n,length-1):span.edge==='until'?Math.max(n,1-length):n
 const first=span.edge==='until'?0:span.n,last=span.edge==='from'?0:span.n
 drawSpan(span.bar,first,last,span.day)
 const tip=one('[data-spanning]',span.bar.closest('[data-plan]'))
 if(tip)tip.textContent=span.bar.dataset.title+': '+dayShift(span.bar.dataset.from,first)+' to '+dayShift(span.bar.dataset.until,last)
})
function endSpan(e){
 if(!span)return
 const {bar,edge,n,moved,day}=span
 span=null;if(drag===bar)drag=null
 if(!edge||e.type==='pointercancel')return edge&&drawSpan(bar,0,0,day)
 if(!moved)return
 spun=true
 const first=edge==='until'?0:n,last=edge==='from'?0:n
 spanSaved(bar,first,last)?.then(()=>{if(bar.isConnected)drawSpan(bar,0,0,day)})
}
document.addEventListener('pointerup',endSpan)
document.addEventListener('pointercancel',endSpan)
function openSpan(bar){one('a[data-key="'+bar.dataset.key+'"]',bar.closest('[data-plan]'))?.click()}
document.addEventListener('click',e=>{const bar=e.target.closest?.('[data-span]');if(bar&&!spun)openSpan(bar);spun=false})
// Arrow keys move a bar by a day, with Shift only its end.
document.addEventListener('keydown',e=>{
 const bar=e.target.closest?.('[data-span]')
 if(!bar||e.metaKey||e.ctrlKey||e.altKey)return
 if(e.key==='Enter'){e.preventDefault();return openSpan(bar)}
 const n={ArrowLeft:-1,ArrowRight:1}[e.key]
 if(!n||!bar.dataset.free)return
 e.preventDefault()
 const key=bar.dataset.key
 spanSaved(bar,e.shiftKey?0:n,n)?.then(()=>one('[data-span][data-key="'+key+'"]')?.focus({preventScroll:true}))
})
// Show today when a long timeline opens.
function planStart(root=document){
 for(const box of all('[data-plan-scroll]',root)){
  if('ready' in box.dataset)continue
  box.dataset.ready=''
  box.scrollLeft=Math.max(0,Number(box.dataset.planScroll)-box.clientWidth/3)
 }
}
document.addEventListener('DOMContentLoaded',()=>planStart())
document.addEventListener('bk-refresh',()=>planStart())

// A week of hours: totals follow while someone types, and arrow keys move.
const readHours=text=>{
 const v=text.trim().replace(',','.'),m=v.match(/^(\d*):([0-5]\d)$/)
 return m?Number(m[1]||0)+Math.round(Number(m[2])/60*100)/100:Number(v||0)
}
document.addEventListener('input',e=>{
 const form=e.target.closest?.('[data-week]')
 if(!form)return
 const sums={},round=n=>String(Math.round(n*100)/100)
 for(const cell of all('[data-hours]',form)){
  const n=cell.matches('input')?readHours(cell.value):Number(cell.dataset.hours),bad=Number.isNaN(n)||n<0
  if(cell.matches('input')){cell.toggleAttribute('data-wrong',bad);cell.setAttribute('aria-invalid',bad)}
  if(bad)continue
  for(const key of ['row:'+cell.dataset.row,'day:'+cell.dataset.day,'all'])sums[key]=(sums[key]||0)+n
 }
 for(const out of all('[data-adds]',form)){const n=sums[out.dataset.adds]||0;out.textContent=n?round(n):out.dataset.adds==='all'?'0':''}
})
document.addEventListener('keydown',e=>{
 const cell=e.target
 if(!cell.matches?.('[data-week] input[data-hours]')||e.metaKey||e.ctrlKey||e.altKey)return
 const way={ArrowUp:[-1,0],ArrowDown:[1,0],ArrowLeft:[0,-1],ArrowRight:[0,1]}[keyAlong(e)]
 if(!way||way[1]&&cell.value&&(way[1]<0?cell.selectionStart:cell.value.length-cell.selectionEnd))return
 const rows=all('[data-weekrow]',cell.form),at=rows.indexOf(cell.closest('[data-weekrow]'))
 let y=at+way[0],x=Number(cell.dataset.day)+way[1],next
 while(rows[y]&&x>=0&&x<7&&!(next=one('input[data-day="'+x+'"]',rows[y]))){y+=way[0];x+=way[1]}
 if(next){e.preventDefault();next.focus();next.select()}
})

// One more line on a week keeps what someone typed but did not save yet.
async function moreLines(url){
 const old=one('[data-region="week"]'),kept=new FormData(one('[data-week]',old)),dirty=one('[data-week][data-dirty]',old)
 const fresh=one('[data-region="week"]',await page(url))
 if(!fresh)return location.assign(url)
 const had=new Set(all('[data-weekrow]',old).map(row=>row.dataset.weekrow))
 for(const cell of all('input[data-hours]',fresh))if(kept.has(cell.name))cell.value=kept.get(cell.name)
 if(dirty)one('[data-week]',fresh).dataset.dirty=''
 old.replaceWith(fresh);history.replaceState(null,'',url)
 document.dispatchEvent(new Event('bk-refresh'))
 one('[data-week] input[data-hours]',fresh)?.dispatchEvent(new Event('input',{bubbles:true}))
 if(!dirty)delete one('[data-week]',fresh).dataset.dirty
 const added=all('[data-weekrow]',fresh).find(row=>!had.has(row.dataset.weekrow))
 if(added)one('input[data-hours]',added)?.focus()
 else notice(say('That line is here already.'))
}
document.addEventListener('submit',e=>{
 if(!e.target.matches('[data-weekmore]'))return
 e.preventDefault()
 moreLines(e.target.action.split('?')[0]+'?'+new URLSearchParams(new FormData(e.target))).catch(error=>notice(error.message))
})
document.addEventListener('click',e=>{
 const link=e.target.closest?.('a[data-weekmore]')
 if(!link||e.metaKey||e.ctrlKey||e.shiftKey)return
 e.preventDefault();moreLines(link.href).catch(error=>notice(error.message))
})

// Drag from the dot behind a bar to another one, which then waits for it.
let tying=null
document.addEventListener('pointerdown',e=>{
 const dot=e.target.closest?.('[data-from-bar]')
 if(!dot||e.button||busy)return
 const draw=dot.ownerSVGElement,line=document.createElementNS('http://www.w3.org/2000/svg','path')
 line.setAttribute('class','tying');draw.append(line)
 tying={dot,draw,line,to:null};dot.setPointerCapture(e.pointerId);drag=dot
 e.preventDefault();e.stopImmediatePropagation()
},true)
document.addEventListener('pointermove',e=>{
 if(!tying)return
 const at=tying.draw.getBoundingClientRect(),{dot,line}=tying
 line.setAttribute('d','M'+dot.getAttribute('cx')+' '+dot.getAttribute('cy')+'L'+(e.clientX-at.left)+' '+(e.clientY-at.top))
 const bar=document.elementFromPoint(e.clientX,e.clientY)?.closest('[data-span]')
 const to=bar&&bar!==dot.closest('[data-span]')&&bar.ownerSVGElement===tying.draw?bar:null
 if(to===tying.to)return
 tying.to?.classList.remove('tieto');to?.classList.add('tieto');tying.to=to
 const tip=one('[data-spanning]',tying.draw.closest('[data-plan]'))
 if(tip&&to)tip.textContent=say('{1} waits for {2}',to.dataset.title,dot.closest('[data-span]').dataset.title)
})
function endTie(e){
 if(!tying)return
 const {dot,draw,line,to}=tying,plan=draw.closest('[data-plan]')
 tying=null;if(drag===dot)drag=null
 line.remove();to?.classList.remove('tieto');spun=true;setTimeout(()=>spun=false,0)
 if(to&&e.type==='pointerup')submit('/api/relations/'+plan.dataset.plan,new URLSearchParams([['id',dot.dataset.fromBar],['kind',plan.dataset.tie],['other',to.dataset.key]]))
}
document.addEventListener('pointerup',endTie)
document.addEventListener('pointercancel',endTie)

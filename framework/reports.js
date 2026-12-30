// Reports and dashboards. Every choice is a link or a form of its own, so all of
// it works without this script. With it the page stays where it is.
const builds=url=>url.origin===location.origin&&url.pathname===location.pathname
let building
async function build(url,back){
 const here=one('main [data-build]')
 if(!here)return location.assign(url)
 building?.abort();building=new AbortController()
 const turn=building
 here.setAttribute('aria-busy','true')
 try{
  const response=await fetch(url,{signal:turn.signal,headers:{Accept:'text/html'}})
  if(!response.ok||new URL(response.url).pathname!==location.pathname)return location.assign(url)
  const next=new DOMParser().parseFromString(await response.text(),'text/html'),fresh=one('main [data-build]',next)
  if(!fresh)return location.assign(url)
  const at=document.activeElement?.getAttribute?.('popovertarget'),open=one('.actionbox:popover-open',here),by=at||open&&one('[popovertarget="'+open.id+'"]',here)?.getAttribute('popovertarget')
  const top=here.scrollTop
  here.replaceChildren(...fresh.childNodes)
  here.scrollTop=top
  document.title=next.title
  if(!back)history.pushState(null,'',response.url)
  // The keyboard goes on from the button that opened the menu.
  if(by)one('[popovertarget="'+CSS.escape(by)+'"]',here)?.focus({preventScroll:true})
  document.dispatchEvent(new Event('bk-refresh'))
  wrongly()
 }catch(error){
  if(error.name!=='AbortError')notice(error.message)
 }finally{if(turn===building)here.removeAttribute('aria-busy')}
}
document.addEventListener('click',e=>{
 const link=e.target.closest?.('[data-build] a[href]')
 if(!link||e.defaultPrevented||e.button||e.metaKey||e.ctrlKey||e.shiftKey||e.altKey||link.target||link.hasAttribute('download')||!builds(new URL(link.href)))return
 e.preventDefault();build(link.href)
})
document.addEventListener('submit',e=>{
 const form=e.target
 if(form.method!=='get'||!form.closest('[data-build]')||!builds(new URL(form.action)))return
 e.preventDefault()
 build(form.action.split('?')[0]+'?'+new URLSearchParams(new FormData(form,e.submitter)))
})
// A box with something wrong in it opens again.
function wrongly(){
 const box=one('main [data-build] [popover][data-open]')
 if(box&&!box.matches(':popover-open'))box.showPopover({source:one('[popovertarget="'+CSS.escape(box.id)+'"]')||undefined})
}
wrongly()
// A button puts a sign or a number in the calculation, where the cursor is.
document.addEventListener('click',e=>{
 const put=e.target.closest?.('[data-put]'),text=put&&one('textarea',put.form||put.closest('form'))
 if(!text)return
 const from=text.selectionStart,until=text.selectionEnd,before=text.value.slice(0,from),after=text.value.slice(until)
 const word=(before&&!/[\s(]$/.test(before)&&put.dataset.put!==')'?' ':'')+put.dataset.put
 text.focus();text.setRangeText(word,from,until,'end')
 if(/^[^\s)]/.test(after)&&put.dataset.put!=='(')text.setRangeText(' ',text.selectionEnd,text.selectionEnd,'end')
 text.dispatchEvent(new Event('input',{bubbles:true}))
})
addEventListener('popstate',()=>{if(one('main [data-build]')&&!location.hash)build(location.href,true)})

// Drag a report to its place on a dashboard. Its buttons do the same.
let tile
document.addEventListener('dragstart',e=>{
 tile=e.target.closest?.('[data-order] [data-tile]')
 if(tile){e.dataTransfer.effectAllowed='move';e.dataTransfer.setData('text/plain',tile.dataset.tile);tile.dataset.moving=''}
})
document.addEventListener('dragover',e=>{
 if(!tile)return
 const over=e.target.closest('[data-tile]')
 if(!tile.parentElement.contains(e.target))return
 e.preventDefault()
 if(!over||over===tile)return
 const box=over.getBoundingClientRect(),same=Math.abs(box.top-tile.getBoundingClientRect().top)<8
 // Past the middle of a neighbour, so two of another size do not keep changing.
 const after=same?e.clientX>box.left+box.width/2!==mirrored(tile.parentElement):e.clientY>box.top+box.height/2
 over[after?'after':'before'](tile)
})
document.addEventListener('drop',e=>{if(tile)e.preventDefault()})
document.addEventListener('dragend',()=>{
 if(!tile)return
 const board=tile.closest('[data-order]'),order=all('[data-tile]',board).map(x=>x.dataset.tile)
 delete tile.dataset.moving;tile=null
 if(order.some((x,i)=>Number(x)!==i))submit(board.dataset.order,new URLSearchParams({order:order.join(),was:board.dataset.was||''}))
})

// Type a name or a number to find the record for a card.
let seek=0
document.addEventListener('input',async e=>{
 const field=e.target.closest?.('[data-find-record]')
 if(!field)return
 const turn=++seek,q=field.value.trim(),form=field.form,list=one('[data-found-records]',form)
 if(!list)return
 await new Promise(done=>setTimeout(done,140))
 if(turn!==seek)return
 if(!q)return list.replaceChildren()
 try{
  const response=await fetch(service('/api/commands?q=')+encodeURIComponent(q),{headers:{Accept:'application/json'}})
  if(!response.ok)return
  const found=(await response.json()).records
  if(turn!==seek)return
  list.replaceChildren(...found.map(x=>{
   const row=document.createElement('button'),name=document.createElement('span'),hint=document.createElement('small')
   row.name='record';row.value=x.number;name.textContent=x.title;hint.className='quiet';hint.textContent=x.number+' · '+x.noun
   row.append(name,hint)
   return row
  }))
  if(!found.length){const none=document.createElement('p');none.className='nil';none.textContent=say('Nothing found');list.append(none)}
 }catch{/* The number can be typed in full. */}
})

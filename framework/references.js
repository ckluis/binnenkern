// Retain a native ID input until enhancement, including on newly opened panels.
;(()=>{
 function enhance(box){
  if(box.dataset.ready)return
  const input=box.querySelector('input'),form=input.form,status=box.querySelector('small')
  if(!form)return
  box.dataset.ready='yes'
  const search=document.createElement('input'),select=document.createElement('select')
  const caption=box.dataset.caption,initial=input.value,parent=box.dataset.depends&&form.elements.namedItem(box.dataset.depends)
  search.type='search';search.placeholder='Search '+caption.toLowerCase();search.autocomplete='off'
  search.setAttribute('aria-label','Search '+caption);select.setAttribute('aria-label',caption+' results')
  select.required=input.required;input.required=false;input.type='hidden'
  box.prepend(search,select)
  let ticket=0,timer
  function set(id,name){
   ticket++;clearTimeout(timer)
   select.replaceChildren(new Option('Select…',''))
   if(id)select.add(new Option((name||'Record')+' · #'+id,id))
   select.value=id;input.value=id;status.textContent=''
  }
  function changed(){input.dispatchEvent(new Event('change',{bubbles:true}))}
  function options(){
   clearTimeout(timer)
   const seq=++ticket
   timer=setTimeout(async()=>{
    const body=new URLSearchParams({resource:box.dataset.picker,field:box.dataset.key,q:search.value,parent:parent?.value||''})
    try{
     const response=await fetch('/query/references',{method:'POST',body})
     if(!response.ok)throw Error()
     const rows=await response.json()
     if(seq!==ticket||!box.isConnected)return
     const current=select.selectedOptions[0]
     select.replaceChildren(new Option('Select…',''))
     if(input.value&&current)select.add(current)
     for(const row of rows)if(String(row.id)!==input.value)select.add(new Option(row.name+' · #'+row.id,row.id))
     select.value=input.value
     status.textContent=rows.length===25?'First 25 matches. Refine your search.':rows.length===1?'1 match':rows.length+' matches'
    }catch{if(seq===ticket)status.textContent='Search unavailable. Try again.'}
   },160)
  }
  set(input.value,initial===input.value?box.dataset.current:'')
  box.addEventListener('bk-choose',e=>{set(e.detail.id,(e.detail.name||'').replace(/ · #\d+$/,''));changed()})
  search.addEventListener('focus',options)
  search.addEventListener('input',options)
  search.addEventListener('keydown',e=>{if(e.key==='Enter'||e.key==='ArrowDown'){e.preventDefault();select.focus()}})
  select.addEventListener('change',()=>{input.value=select.value;search.value='';changed()})
  parent?.addEventListener('change',()=>{set('','');search.value='';changed()})
  form.addEventListener('reset',()=>queueMicrotask(()=>{set(initial,box.dataset.current);changed()}))
 }
 const scan=el=>{if(el.nodeType===1&&el.matches('[data-picker]'))enhance(el);el.querySelectorAll?.('[data-picker]').forEach(enhance)}
 scan(document)
 new MutationObserver(entries=>{for(const entry of entries)for(const node of entry.addedNodes)scan(node)}).observe(document.body,{subtree:true,childList:true})
})()

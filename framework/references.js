// A choice of records becomes one field: type to search, use the arrows, and
// add a new record from the same list. The native control stays in the form and
// keeps the value, so scripts, resets and drafts go on working with it.
;(()=>{
 const letters=x=>x.normalize('NFD').replace(/[\u0300-\u036f]/g,'').toLowerCase().trim()
 let serial=0
 function combo(holder,options){
  // options: label, required, items(q) gives a promise of rows, current() names
  // the value, choose(row) stores it, add names what can be added.
  const box=document.createElement('span'),input=document.createElement('input'),list=document.createElement('span'),id='bk-combo-'+(++serial)
  box.className='bk-combo';list.className='bk-combolist';list.id=id;list.hidden=true
  input.type='text';input.autocomplete='off';input.spellcheck=false;input.placeholder=options.none||say('Select…')
  for(const [k,v] of [['role','combobox'],['aria-autocomplete','list'],['aria-expanded','false'],['aria-controls',id],['aria-label',options.label]])input.setAttribute(k,v)
  if(options.required)input.setAttribute('aria-required','true')
  if(options.multi)list.setAttribute('aria-multiselectable','true')
  list.setAttribute('role','listbox');list.setAttribute('aria-label',options.label)
  if('popover' in list)list.popover='manual'
  box.append(input,list);holder.before(box)
  let rows=[],at=-1,open=false,ticket=0,timer
  const typed=()=>input.value!==shown?input.value:''
  const on=x=>x.id&&(options.has?options.has(x.id):String(x.id)===String(options.value()))
  let shown=''
  const show=()=>{shown=options.current();input.value=shown;input.title=shown}
  function place(){
   const r=input.getBoundingClientRect(),below=innerHeight-r.bottom,up=below<230&&r.top>below
   const width=Math.min(Math.max(r.width,240),innerWidth-16)
   list.style.width=width+'px';list.style.left=Math.max(8,Math.min(mirrored()?r.right-width:r.left,innerWidth-width-8))+'px'
   list.style.maxHeight=Math.min(320,(up?r.top:below)-14)+'px'
   list.style.top=up?'auto':r.bottom+4+'px';list.style.bottom=up?innerHeight-r.top+4+'px':'auto'
  }
  function close(){
   if(!open)return
   open=false;ticket++;clearTimeout(timer);list.hidden=true
   if(list.popover&&list.matches(':popover-open'))list.hidePopover()
   input.setAttribute('aria-expanded','false');input.removeAttribute('aria-activedescendant')
  }
  function mark(i){
   at=i
   rows.forEach((x,j)=>x.el.setAttribute('aria-selected',String(j===i)))
   if(rows[i]){input.setAttribute('aria-activedescendant',rows[i].el.id);rows[i].el.scrollIntoView({block:'nearest'})}
   else input.removeAttribute('aria-activedescendant')
  }
  function draw(found,q,more){
   const same=new Map
   for(const x of found)same.set(x.name,(same.get(x.name)||0)+1)
   rows=found.map(x=>({...x}))
   if(!q&&!options.required&&!options.multi&&options.current())rows.unshift({id:'',name:options.none||say('Select…'),quiet:true})
   if(options.add&&typeof send==='function'&&!found.some(x=>letters(x.name)===letters(q)))rows.push({add:true,name:q?say('Add “{1}”',q):say('New {1}',options.addNoun),q})
   list.replaceChildren(...rows.map((x,i)=>{
    const el=document.createElement('span'),text=document.createElement('span')
    el.setAttribute('role','option');el.id=id+'-'+i;text.textContent=x.name
    if(x.add)el.dataset.add=''
    if(x.quiet)el.dataset.quiet=''
    if(on(x))el.dataset.chosen=''
    if(options.multi&&x.id)el.setAttribute('aria-checked',String(!!on(x)))
    el.append(text)
    if(x.number){const n=document.createElement('small');n.textContent=x.number+(x.done?' · done':'');el.append(n)}
    else if(x.id&&same.get(x.name)>1){const n=document.createElement('small');n.textContent='#'+x.id;el.append(n)}
    // The list must not take the focus, or a field in a table loses its place.
    el.addEventListener('pointerdown',e=>e.preventDefault())
    el.addEventListener('click',e=>{e.preventDefault();e.stopPropagation();take(i)})
    x.el=el
    return el
   }))
   if(!found.length){const p=document.createElement('small');p.setAttribute('role','status');p.textContent=q?say('Nothing fits “{1}”.',q):say('Nothing to choose.');list.prepend(p)}
   else if(more){const p=document.createElement('small');p.textContent=say('Type to see more.');list.append(p)}
   const chosen=rows.findIndex(on)
   mark(q||options.multi?(rows.length?0:-1):chosen)
  }
  function look(now){
   clearTimeout(timer)
   const mine=++ticket,q=typed().trim()
   list.setAttribute('aria-busy','true')
   timer=setTimeout(async()=>{
    try{const found=await options.items(q);if(mine===ticket&&box.isConnected&&open){draw(found.rows,q,found.more);place();list.removeAttribute('aria-busy')}}
    catch{if(mine===ticket&&open){list.textContent=say('Search does not answer. Try again.');list.removeAttribute('aria-busy')}}
   },now?0:140)
  }
  function begin(){
   if(open||input.disabled||input.readOnly)return
   open=true;list.hidden=false
   if(list.popover)list.showPopover()
   input.setAttribute('aria-expanded','true');place();look(true)
  }
  function take(i){
   const x=rows[i]
   if(!x)return
   // Several can be chosen one after the other, so the list stays.
   if(options.multi&&!x.add){
    options.choose(x)
    const all=typed();show()
    if(all)look(true)
    else{x.el.toggleAttribute('data-chosen',on(x));x.el.setAttribute('aria-checked',String(!!on(x)));mark(i)}
    input.select()
    return
   }
   close()
   if(x.add){show();return quick(options.add,x.q,box,options.parent?.(),row=>{options.choose(row);show();input.focus()})}
   options.choose(x);show()
  }
  // Leaving the field with a name typed in full chooses it. Anything else goes back.
  function leave(){
   const q=letters(input.value)
   if(input.value!==shown&&!options.multi){
    if(!q&&!options.required)options.choose({id:'',name:''})
    else{const fits=rows.filter(x=>x.id&&(letters(x.name)===q||x.number&&letters(x.number)===q));if(q&&fits.length===1)options.choose(fits[0])}
   }
   close();show()
  }
  input.addEventListener('focus',()=>input.select())
  // Safari drops the selection again when the mouse button comes up.
  input.addEventListener('click',()=>{if(!open&&input.selectionStart===input.selectionEnd)input.select();begin()})
  input.addEventListener('blur',leave)
  // What is typed here is a search and no value of the form.
  for(const kind of ['input','change'])input.addEventListener(kind,e=>{e.stopPropagation();if(kind==='input'){begin();look()}})
  input.addEventListener('keydown',e=>{
   if(e.isComposing)return
   const by={ArrowDown:1,ArrowUp:-1}[e.key]
   if(by&&!e.altKey){e.preventDefault();e.stopPropagation();if(!open)return begin();if(rows.length)mark((at+by+rows.length)%rows.length)}
   else if(e.key==='Enter'&&!e.metaKey&&!e.ctrlKey){e.preventDefault();e.stopPropagation();if(!open)begin();else if(at>=0)take(at);else leave()}
   else if(e.key==='Escape'&&open){e.preventDefault();e.stopPropagation();close();show()}
   else if(e.key==='Tab'&&open&&at>=0&&typed().trim()&&!rows[at].add)take(at)
  })
  const away=e=>{if(!box.isConnected)return removeEventListener('scroll',away,true);if(open&&!list.contains(e.target))place()}
  addEventListener('scroll',away,true);addEventListener('resize',away)
  show()
  return {box,input,show}
 }

 // A record that is not there yet: ask for the few things it needs, save it,
 // and go on where the person was.
 async function quick(route,name,by,parent,done){
  const body=new URLSearchParams({resource:route,name:name||''})
  if(parent?.value){body.set('parent',parent.name);body.set('value',parent.value)}
  let html
  try{
   const response=await fetch(service('/query/quick'),{method:'POST',body})
   if(!response.ok)throw Error()
   html=await response.text()
  }catch{return notice(say('The server did not answer. Try again.'))}
  const box=document.createElement('dialog')
  box.className='bk-quick';box.innerHTML=html
  const form=box.querySelector('form')
  if(!form)return
  // Inside the popover of an action, so that opening it does not close that.
  ;(by.closest('[popover],dialog')||document.body).append(box)
  box.addEventListener('close',()=>{box.remove();if(by.isConnected)by.querySelector('input')?.focus()})
  for(const kind of ['input','change','click','keydown','reset'])box.addEventListener(kind,e=>e.stopPropagation())
  box.querySelector('[data-cancel]').addEventListener('click',()=>box.close())
  form.addEventListener('submit',async e=>{
   e.preventDefault();e.stopPropagation()
   const error=box.querySelector('[data-error]'),button=form.querySelector('button:not([type=button])')
   error.hidden=true;button.disabled=true
   try{
    const response=await send(form.getAttribute('action'),new URLSearchParams(new FormData(form)),form)
    if(!response.ok)throw Error(await refusal(response))
    const saved=await response.json(),key=Object.keys(saved).find(x=>/^[a-z][a-z0-9]{2}_id$/.test(x))
    const title=form.elements.namedItem(form.dataset.title)?.value||name
    box.close();done({id:saved[key],name:title})
   }catch(problem){
    const field=[...form.elements].find(x=>x.name&&problem.message.includes(x.name))
    error.textContent=field&&typeof inWords==='function'?inWords(problem.message,field.name,field.dataset.label||''):problem.message
    error.hidden=false;button.disabled=false;field?.focus()
   }
  })
  box.showModal()
  ;[...form.elements].find(x=>x.type!=='hidden'&&x.localName!=='button'&&!x.value)?.focus()
 }

 // Lines of a document that stand below its row in a list. A link with data-folds
 // opens and closes them without leaving the page, data-add-row adds one with the
 // small form, and data-drop-row takes one out after a second click.
 const again=async(find,way)=>{await refresh(true);one(find)?.focus({preventScroll:true});return way}
 document.addEventListener('click',async e=>{
  if(e.ctrlKey||e.metaKey||e.shiftKey||e.defaultPrevented)return
  const fold=e.target.closest('a[data-folds]'),add=e.target.closest('[data-add-row]'),drop=e.target.closest('[data-drop-row]')
  if(fold){
   e.preventDefault()
   fold.setAttribute('aria-busy','true')
   // In the side panel it is the panel that changes, and not the page behind it.
   if(fold.closest('dialog')&&dialog?.open&&stack.length){
    const down=dialog.scrollTop
    stack[stack.length-1]=fold.href
    await show(fold.href,false)
    dialog.scrollTop=down;one('[data-folds="'+fold.dataset.folds+'"]',dialog)?.focus({preventScroll:true})
    return
   }
   history.replaceState(history.state,'',fold.href)
   const ticked=new Set(all('[data-pick]:checked').map(x=>x.value))
   await again('[data-folds="'+fold.dataset.folds+'"]')
   if(ticked.size)for(const root of all('[data-collection]')){for(const x of all('[data-pick]:not(:disabled)',root))x.checked=ticked.has(x.value);selection(root)}
  }else if(add){
   const route=add.dataset.addRow,value=add.dataset.value
   quick(route,'',add,{name:add.dataset.link,value},async()=>{await again('[data-add-row="'+route+'"][data-value="'+value+'"]');notice(say('Line added'))})
  }else if(drop&&!('sure' in drop.dataset)){
   const said=drop.innerHTML,label=drop.getAttribute('aria-label')
   drop.dataset.sure='';drop.textContent=say('Remove?');drop.setAttribute('aria-label',label+'?')
   drop.addEventListener('blur',()=>{delete drop.dataset.sure;drop.innerHTML=said;drop.setAttribute('aria-label',label)},{once:true})
   drop.focus()
  }else if(drop&&!busy&&!(e.detail>1)){
   busy=true
   const table=drop.closest('[data-lines-of]')?.dataset.linesOf
   try{
    const response=await send(service('/actions/'+drop.dataset.dropRow),new URLSearchParams({_action:'remove',[drop.dataset.version]:drop.value}))
    if(!response.ok)throw Error(await refusal(response))
    const left='[data-lines-of="'+table+'"] '
    await refresh(true);(one(left+'[data-add-row]')||one(left+':is(a,button)'))?.focus({preventScroll:true})
    notice(say('Line removed'))
   }catch(error){notice(error.message)}finally{busy=false}
  }
 })

 const parentOf=(form,name)=>{const x=name&&form?.elements.namedItem(name);return x?{name,value:x.value}:null}
 // Set by a script, a value changes without an event. The field has to follow.
 function follow(el,show){
  for(const key of ['value','selectedIndex']){
   const own=Object.getOwnPropertyDescriptor(Object.getPrototypeOf(el),key)
   if(own?.set)Object.defineProperty(el,key,{configurable:true,get(){return own.get.call(this)},set(v){own.set.call(this,v);show()}})
  }
  el.addEventListener('change',show)
  el.form?.addEventListener('reset',()=>queueMicrotask(show))
 }
 const changed=el=>{el.dispatchEvent(new Event('input',{bubbles:true}));el.dispatchEvent(new Event('change',{bubbles:true}))}

 function small(select){
  if(select.dataset.ready||!select.form)return
  select.dataset.ready='yes'
  const choose=row=>{
   if(row.id&&![...select.options].some(x=>x.value===String(row.id))){const o=new Option(row.name,row.id);const up=select.dataset.parent&&select.form.elements.namedItem(select.dataset.parent);if(up)o.dataset.ref=up.value;select.add(o)}
   if(select.value===String(row.id))return
   select.value=row.id;changed(select)
  }
  const c=combo(select,{label:select.getAttribute('aria-label')||'',none:select.options[0]?.value===''?select.options[0].text:'',required:select.required,add:select.dataset.add,addNoun:select.dataset.noun||'',
   value:()=>select.value,current:()=>select.value?select.selectedOptions[0]?.text||'':'',
   parent:()=>parentOf(select.form,select.dataset.parent),
   items:async q=>{
    const words=letters(q).split(/\s+/),fits=[...select.options].filter(x=>x.value&&!x.disabled&&words.every(w=>letters(x.text).includes(w)))
    const first=x=>letters(x.text).startsWith(letters(q))?0:1
    return {rows:fits.sort((x,y)=>first(x)-first(y)).map(x=>({id:x.value,name:x.text}))}
   },
   choose})
  if(document.activeElement===select)c.input.focus()
  select.classList.add('bk-held');select.tabIndex=-1
  select.addEventListener('focus',()=>c.input.focus())
  select.addEventListener('bk-choose',e=>{choose(e.detail);c.show()})
  follow(select,c.show)
 }
 function large(box){
  const input=box.querySelector('input'),form=input.form
  if(box.dataset.ready||!form)return
  box.dataset.ready='yes'
  // Drafts read the name of the choice from this list.
  const select=document.createElement('select'),said=box.querySelector('small')
  const initial=input.value,name=box.dataset.current||''
  const parent=()=>box.dataset.depends&&form.elements.namedItem(box.dataset.depends)
  const keep=(id,text)=>{
   select.replaceChildren(new Option(text||(id?say('Record {1}',id):''),id));select.value=id
   // A draft gives back only the number, so ask for the name.
   if(id&&!text)find(String(id)).then(rows=>{const x=rows.find(x=>String(x.id)===String(id));if(x&&input.value===String(id)){keep(id,x.name);c.show()}}).catch(()=>{})
  }
  const find=async q=>{
   const response=await fetch(service('/query/references'),{method:'POST',body:new URLSearchParams({resource:box.dataset.picker,field:box.dataset.key,q,parent:parent()?.value||'',...(box.dataset.relates?{relates:box.dataset.relates,kind:form.elements.namedItem('kind')?.value||''}:{})})})
   if(!response.ok)throw Error()
   return response.json()
  }
  keep(initial,initial?name:'')
  const required=input.required
  const c=combo(input,{label:box.dataset.caption,none:!initial&&name?name:box.dataset.none||'',required,add:box.dataset.add,addNoun:box.dataset.noun||'',
   value:()=>input.value,current:()=>{if(input.value!==select.value)keep(input.value,'');return input.value?select.selectedOptions[0]?.text||'':''},
   parent:()=>parentOf(form,box.dataset.depends),
   items:async q=>{const rows=await find(q);return {rows,more:rows.length===25}},
   choose:row=>{if(input.value===String(row.id))return;keep(row.id,row.name);input.value=row.id;changed(input)}})
  select.hidden=true;select.tabIndex=-1;said?.remove();box.append(select)
  // A hidden field cannot say that it is empty, so the visible one is required.
  input.type='text';input.classList.add('bk-held');input.tabIndex=-1
  input.addEventListener('focus',()=>c.input.focus())
  box.addEventListener('bk-choose',e=>{keep(e.detail.id,(e.detail.name||'').replace(/ · #\d+$/,''));input.value=e.detail.id;changed(input)})
  form.addEventListener('reset',()=>queueMicrotask(()=>{keep(initial,initial?name:'');c.show()}))
  parent()?.addEventListener?.('change',()=>{if(input.value){keep('','');input.value='';changed(input)}})
  follow(input,c.show)
 }
 // The native list of several choices keeps the values, as above.
 function many(select){
  if(select.dataset.ready||!select.form&&!select.closest('[data-change-value]'))return
  select.dataset.ready='yes'
  const chosen=()=>[...select.selectedOptions]
  const c=combo(select,{label:select.getAttribute('aria-label')||'',none:'None',multi:true,add:select.dataset.add,addNoun:select.dataset.noun||'',
   value:()=>'',has:id=>chosen().some(o=>o.value===String(id)),current:()=>chosen().map(o=>o.text).join(', '),
   items:async q=>{
    const words=letters(q).split(/\s+/)
    return {rows:[...select.options].filter(x=>words.every(w=>letters(x.text).includes(w))).map(x=>({id:x.value,name:x.text}))}
   },
   choose:row=>{
    let o=[...select.options].find(x=>x.value===String(row.id))
    if(!o){o=new Option(row.name,row.id);select.append(o)}
    o.selected=!o.selected;changed(select)
   }})
  select.classList.add('bk-held');select.tabIndex=-1
  select.addEventListener('focus',()=>c.input.focus())
  select.addEventListener('change',c.show)
  select.form?.addEventListener('reset',()=>queueMicrotask(c.show))
  select.addEventListener('bk-show',c.show)
 }
 const scan=el=>{
  if(el.nodeType!==1)return
  for(const x of [el,...el.querySelectorAll('[data-picker],select[data-combo],select[data-several]')])if(x.matches('[data-several]'))many(x);else if(x.matches('[data-picker]'))large(x);else if(x.matches('select[data-combo]'))small(x)
 }
 scan(document.documentElement)
 new MutationObserver(entries=>{for(const entry of entries)for(const node of entry.addedNodes)scan(node)}).observe(document.body,{subtree:true,childList:true})
})()

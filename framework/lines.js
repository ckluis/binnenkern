// Documents with lines. Rows are plain repeated inputs, so the form also works
// without this file. The server does every calculation.
;(()=>{
 const rows=table=>all('[data-line]',table)
 function number(table){
  rows(table).forEach((row,i)=>{
   for(const input of all('[name]',row))input.name=input.name.replace(/\[\d+\]/,'['+i+']')
   const place=one('[data-position]',row)
   if(place)place.textContent=String(i+1)
  })
 }
 function add(table,focus=true){
  const row=one('template',table).content.firstElementChild.cloneNode(true)
  const last=rows(table).at(-1)
  last?last.after(row):one('tbody',table).prepend(row)
  number(table)
  if(focus)one('select,input:not([type=hidden])',row)?.focus()
  return row
 }
 window.addLine=table=>add(table,false)
 window.dropLine=row=>{const table=row.closest('[data-lines]');row.remove();number(table)}
 function changed(form){form.dataset.dirty='';calculate(form)}
 const timers=new WeakMap(),calls=new WeakMap()
 function calculate(form){
  const work=form&&('calculate' in form.dataset?preview:'preview' in form.dataset?rehearse:null)
  if(!work)return
  clearTimeout(timers.get(form))
  timers.set(form,setTimeout(()=>work(form),140))
 }
 async function ask(form,url,body){
  calls.get(form)?.abort()
  const call=new AbortController();calls.set(form,call)
  let data
  try{
   const response=await fetch(url,{method:'POST',body,signal:call.signal})
   if(!response.ok)return
   data=await response.json()
  }catch{return}
  if(call.signal.aborted||!form.isConnected)return
  const problem=one('[data-problem]:not(dialog *)',form)||one('[data-problem]',form)
  // Nothing is wrong yet while a required field is still empty.
  const waiting=form.dataset.create==='yes'&&!('dirty' in form.dataset)||'preview' in form.dataset&&all('input[required],select[required]',form).some(x=>!x.value)
  if(problem){problem.textContent=waiting||!data.problem?'':typeof about==='function'?about(form,data.problem).said:data.problem;problem.hidden=waiting||!data.problem}
  return data
 }
 // An action form shows what the action would make before it is confirmed.
 async function rehearse(form){
  const data=await ask(form,form.getAttribute('action')+'/preview',new URLSearchParams(new FormData(form)))
  if(!data)return
  for(const cell of all('[data-show]',form)){
   const [route,key]=cell.dataset.show.split('.')
   cell.textContent=(key?data.made?.[route]?.[key]:data.record?.[route])?.text||''
  }
 }
 async function preview(form){
  const body=new URLSearchParams(new FormData(form))
  body.set('_resource',form.dataset.calculate)
  if(form.dataset.record)body.set('_id',form.dataset.record)
  const data=await ask(form,service('/query/calculate'),body)
  if(!data?.record)return
  for(const table of all('[data-lines]',form)){
   const list=rows(table)
   for(const row of list)for(const cell of all('[data-show]',row))cell.textContent=''
   for(const line of data.lines[table.dataset.lines]||[]){
    const row=list[line._row]
    if(row)fill(row,line)
   }
  }
  for(const cell of all('[data-show]',form))if(!cell.closest('[data-line]'))show(cell,data.record[cell.dataset.show])
  if('entry' in form.dataset)form.dispatchEvent(new CustomEvent('bk-calculated',{bubbles:true,detail:data}))
  // A field of the document can copy from a record it links to as well.
  for(const input of all('[data-from]',form)){
   const field=!input.closest('[data-line]')&&data.record[input.name]
   if(field&&input.value===''&&input!==document.activeElement)input.value=field.input
  }
  // A value the rules can set follows the document while it is written.
  for(const input of all('[data-live]',form)){
   const field=data.record[input.name]
   if(field&&input!==document.activeElement)input.value=field.input
  }
 }
 // What was copied from the old choice goes, and the server supplies the new
 // values. A line can copy from the document, such as the tax of a customer.
 function forget(input){
  for(const other of all('[data-from~="'+input.name+'"]',input.form))if(input.value&&!other.closest('[data-line]')){
   other.value='';forget(other)
  }
  for(const other of all('[data-from~=".'+input.name+'"]',input.form))other.value=''
  // A list or a date gives another price, unless somebody entered their own.
  for(const other of all('[data-from~="?.'+input.name+'"]',input.form))again(other)
 }
 const again=input=>{if('usual' in input.dataset&&Number(input.value)===Number(input.dataset.usual))input.value=''}
 // The plain number stays beside the text, for a page that works with it.
 function show(cell,value){cell.textContent=value?.text||'';cell.dataset.value=value?.input??''}
 function fill(row,line){
  for(const cell of all('[data-show]',row))show(cell,line[cell.dataset.show])
  for(const input of all('[data-from]',row)){
   const key=/\[(\w+)\]$/.exec(input.name)?.[1],field=line[key]
   // A short choice that depends on the line, such as the units of its product.
   if(field?.options&&input.localName==='select'&&input!==document.activeElement){
    const list=field.options,was=input.value
    if(list.map(x=>x.id+'/'+x.name).join()!==[...input.options].map(x=>x.value+'/'+x.text).join())input.replaceChildren(...list.map(x=>new Option(x.name,x.id)))
    input.value=was;if(input.selectedIndex<0)input.value=''
    input.toggleAttribute('data-only',list.length<2)
   }
   // What the value would be on its own, such as the price in the list.
   if(field?.usual){
    input.dataset.usual=field.usual.input
    const other=Number(field.usual.input)!==Number(field.input)
    for(const note of all('[data-usual-of="'+key+'"]',row)){note.textContent=other?field.usual.text:'';note.closest('[data-differs]')?.toggleAttribute('hidden',!other)}
   }
   if(field&&input.value===''&&input!==document.activeElement)input.value=field.input
  }
 }
 document.addEventListener('click',e=>{
  const plus=e.target.closest('[data-add-line]'),minus=e.target.closest('[data-remove-line]')
  if(plus){
   const form=plus.closest('form'),table=one('[data-lines="'+plus.dataset.addLine+'"]',form)
   add(table);changed(form)
  }
  if(minus){
   const form=minus.closest('form'),table=minus.closest('[data-lines]'),row=minus.closest('[data-line]')
   const next=row.nextElementSibling?.matches('[data-line]')?row.nextElementSibling:row.previousElementSibling
   row.remove();number(table);changed(form)
   ;(next&&one('[data-remove-line]',next)||one('[data-add-line]',form))?.focus()
  }
 })
 // One amount covers several lines in order, and the lines add up to it.
 function spread(input){
  const total=input.form?.querySelector('[data-spread]'),parts=total?all('[data-part]',input.form):[]
  if(!parts.length)return
  const places=(/\.(\d+)/.exec(total.step)?.[1]||'').length,unit=10**places
  const count=x=>Math.round((Number(x)||0)*unit),write=n=>(n/unit).toFixed(places)
  if(input===total){
   let left=count(total.value)
   // An amount that equals one of the lines is for that line.
   const exact=parts.find(part=>count(part.max)===left)
   for(const part of parts){const n=exact&&part!==exact?0:Math.min(left,count(part.max));part.value=write(n);left-=n}
  }else if(input.matches('[data-part]')){
   const sum=parts.reduce((sum,part)=>sum+count(part.value),0)
   // What the lines leave over can stay, when the form says so.
   if(!('rest' in total.dataset)||sum>count(total.value))total.value=write(sum)
  }
 }
 document.addEventListener('input',e=>{
  if(!e.target.form)return
  spread(e.target)
  calculate(e.target.form)
 })
 // The record changes on a submit, so a preview of the old one is pointless.
 document.addEventListener('submit',e=>{clearTimeout(timers.get(e.target));calls.get(e.target)?.abort()})
 // Opening a popover or a disclosure is the moment its form is first read.
 document.addEventListener('toggle',e=>{
  const form=e.target.matches('form')?e.target:one('form[data-preview]',e.target)
  if(form&&(e.newState==='open'||e.target.open))calculate(form)
 },true)
 document.addEventListener('change',e=>{
  const input=e.target,row=input.closest?.('[data-line]')
  if(!row&&input.form?.dataset.calculate&&(input.value||one('[data-from~=".'+input.name+'"],[data-from~="?.'+input.name+'"]',input.form))){
   forget(input)
   changed(input.form)
   return
  }
  const key=/\[(\w+)\]$/.exec(input.name||'')?.[1]
  if(!row||!key)return
  // A new product brings its own name and price. The server supplies them.
  for(const other of all('[data-from~="'+key+'"]',row))if(input.value)other.value=''
  for(const other of all('[data-from~="?'+key+'"]',row))again(other)
  changed(input.form)
 })
 document.addEventListener('keydown',e=>{
  const row=e.target.closest?.('[data-line]')
  if(!row||e.target.matches('button'))return
  const table=row.closest('[data-lines]'),form=e.target.form,list=rows(table),i=list.indexOf(row)
  if(e.key==='Enter'&&!e.metaKey&&!e.ctrlKey&&!e.target.matches('select')){
   e.preventDefault()
   const key=/\[(\w+)\]$/.exec(e.target.name)?.[1]
   const next=list[i+1]||add(table,false)
   if(!list[i+1])changed(form)
   ;(list[i+1]?one('[name$="['+key+']"]',next):one('select,input:not([type=hidden])',next))?.focus()
  }else if(e.key==='Enter'&&(e.metaKey||e.ctrlKey)){
   e.preventDefault();form.requestSubmit()
  }else if(e.altKey&&(e.key==='ArrowUp'||e.key==='ArrowDown')){
   const other=list[i+(e.key==='ArrowUp'?-1:1)]
   if(!other)return
   e.preventDefault()
   e.key==='ArrowUp'?other.before(row):other.after(row)
   number(table);changed(form);e.target.focus()
  }
 })
 let moved
 document.addEventListener('pointerdown',e=>{
  const handle=e.target.closest('[data-move-line]')
  if(!handle||e.button)return
  e.preventDefault()
  moved={row:handle.closest('[data-line]'),table:handle.closest('[data-lines]')}
  moved.row.dataset.moving=''
 })
 document.addEventListener('pointermove',e=>{
  if(!moved)return
  const over=document.elementFromPoint(e.clientX,e.clientY)?.closest('[data-line]')
  if(!over||over===moved.row||!moved.table.contains(over))return
  const box=over.getBoundingClientRect(),down=moved.row.compareDocumentPosition(over)&Node.DOCUMENT_POSITION_FOLLOWING
  if(down&&e.clientY>box.top+box.height/2)over.after(moved.row)
  if(!down&&e.clientY<box.top+box.height/2)over.before(moved.row)
 })
 function drop(){
  if(!moved)return
  const {row,table}=moved;moved=null
  delete row.dataset.moving;number(table);changed(table.closest('form'))
 }
 document.addEventListener('pointerup',drop)
 document.addEventListener('pointercancel',drop)
 // Put the rows of an unsaved draft back before its values return.
 window.restoreLines=(form,values)=>{
  for(const table of all('[data-lines]',form)){
   const ids=new Set()
   for(const name of values.keys()){
    const m=/^(\w+)\[(\d+)\]/.exec(name)
    if(m&&m[1]===table.dataset.lines)ids.add(Number(m[2]))
   }
   if(!values.has(table.dataset.lines))continue
   const want=ids.size?Math.max(...ids)+1:0,current=rows(table)
   for(const row of current.slice(want))row.remove()
   for(let i=current.length;i<want;i++)add(table,false)
   // Identifiers move with their row when a draft reordered it.
   for(const input of all('[data-line] input[type=hidden]',table))if(values.has(input.name))input.value=values.get(input.name)
  }
  calculate(form)
 }
 function hydrate(root=document){
  for(const row of all('[data-spare]',root)){
   const table=row.closest('[data-lines]')
   row.remove();number(table)
  }
  for(const table of all('[data-lines][data-start]',root))for(let n=rows(table).length;n<Number(table.dataset.start||1);n++)add(table,false)
  // A form that is part of the page shows its outcome without a click.
  for(const form of all('form[data-preview]:not([popover])',root))if(!form.closest('details:not([open])'))calculate(form)
  // A new document that already names a customer starts with their terms and
  // address, not with what everybody else gets.
  const asked=new URLSearchParams(location.search)
  for(const form of all('form[data-calculate][data-create=yes]',root)){
   const known=all('select,input',form).filter(x=>x.name&&x.value&&!x.closest('[data-line]')&&one('[data-from~="'+x.name+'"]',form))
   for(const input of known)for(const other of all('[data-from~="'+input.name+'"]',form))if(!other.closest('[data-line]')&&!asked.has(other.name))other.value=''
   if(known.length)calculate(form)
  }
  // A saved document says which prices differ from the list.
  for(const form of all('form[data-calculate][data-record]',root))if(one('[data-line] [data-from*="?"]',form))calculate(form)
 }
 window.hydrateLines=hydrate
 // A native reset cannot bring removed rows back, so read the saved record again.
 document.addEventListener('reset',e=>{
  if(!e.target.dataset?.calculate)return
  dialog?.open?show(stack.at(-1),false):refresh(true)
 })
 document.addEventListener('bk-refresh',()=>hydrate())
 document.addEventListener('DOMContentLoaded',()=>hydrate())
})()

// Import a CSV file. The server reads the text and decides about every row.
// This file only sends it, shows the answer and remembers the columns.
;(()=>{
 const make=(tag,text,set={})=>{const el=document.createElement(tag);if(text!=null)el.textContent=text;Object.assign(el,set);return el}
 const memory=(form,head)=>'bk-import:'+form.dataset.import+':'+head.map(c=>c.header).join('|')
 const jobs=new WeakMap()
 function recall(key){try{return JSON.parse(localStorage.getItem(key))}catch{return null}}
 function keep(key,value){try{localStorage.setItem(key,JSON.stringify(value))}catch{}}
 function fixed(form){
  const out={}
  for(const el of all('[data-fixed]',form))if(el.value!=='')out[el.name]=el.dataset.fixed==='number'?Number(el.value):el.value
  return out
 }
 async function read(file){
  const bytes=new Uint8Array(await file.arrayBuffer())
  // Spreadsheets on older systems still write Western European text.
  try{return new TextDecoder(bytes[0]===255&&bytes[1]===254?'utf-16le':'utf-8',{fatal:true}).decode(bytes)}
  catch{return new TextDecoder('windows-1252').decode(bytes)}
 }
 function body(form){
  const job=jobs.get(form)
  return JSON.stringify({name:job.name,text:job.text,columns:job.columns,fixed:fixed(form),order:job.order||'',decimal:job.decimal||''})
 }
 async function ask(form,run){
  const job=jobs.get(form),turn=job.turn=(job.turn||0)+1
  form.setAttribute('aria-busy','true')
  try{
   const response=await fetch(service('/import/')+form.dataset.import+(run?'':'/preview'),{method:'POST',headers:{'Content-Type':'application/json'},body:body(form)})
   const text=await response.text()
   if(turn!==job.turn)return
   if(!response.ok)throw Error(response.status===413?say('This file is too large. Split it into smaller files.'):text.trim())
   return JSON.parse(text)
  }catch(error){if(turn===job.turn)problem(form,error.message)}
  finally{if(turn===job.turn)form.removeAttribute('aria-busy')}
 }
 function problem(form,text){
  const area=one('[data-import-problem]',form)
  area.textContent=text||'';area.hidden=!text
  if(text)one('[data-import-preview]',form).replaceChildren()
 }
 async function open(form,file){
  if(!file)return
  jobs.set(form,{name:file.name,text:await read(file)})
  one('[data-import-name]',form).textContent=file.name
  form.dataset.loaded=''
  await look(form,true)
 }
 async function look(form,first){
  const job=jobs.get(form)
  if(!job)return
  let answer=await ask(form)
  if(!answer)return
  const key=memory(form,answer.columns),known=first&&recall(key)
  if(known){
   Object.assign(job,{columns:known.columns,order:known.order,decimal:known.decimal})
   answer=await ask(form)||(delete job.columns,await ask(form))
   if(!answer)return
  }
  job.key=key
  job.columns=answer.columns.map(c=>c.field)
  problem(form,'')
  draw(form,answer)
 }
 const states={new:say('New'),duplicate:say('Already there'),wrong:say('Problem')}
 function choice(label,value,options,change){
  const box=make('label',label+' '),select=make('select')
  for(const [v,text] of options)select.add(new Option(text,v,v===value,v===value))
  select.onchange=()=>change(select.value)
  box.append(select)
  return box
 }
 function draw(form,answer){
  const job=jobs.get(form),area=one('[data-import-preview]',form),n=answer.counts,ready=!answer.missing.length
  const bar=make('div',null,{className:'importbar'}),tabs=make('div',null,{className:'tabs'})
  if(!ready)bar.append(make('p',say('Choose what is still missing: {1}.',answer.missing.join(', ')),{className:'importneeds'}))
  else{
   const total=n.new+n.duplicate+n.wrong
   for(const [state,text] of [['',say('All')],...Object.entries(states)]){
    const count=state?n[state]:total
    if(state&&!count)continue
    const tab=make('button',text+' ',{type:'button'})
    tab.append(make('b',String(count)));tab.dataset.active=String((job.tab||'')===state)
    tab.onclick=()=>{job.tab=state;draw(form,answer)}
    tabs.append(tab)
   }
   bar.append(tabs)
  }
  if(!answer.orderSure)bar.append(choice(say('Dates are written'),answer.order,[['mdy',say('month first')],['dmy',say('day first')]],v=>{job.order=v;look(form)}))
  if(!answer.decimalSure)bar.append(choice(say('Amounts are written'),answer.decimal,[['.','1,234.50'],[',','1.234,50']],v=>{job.decimal=v;look(form)}))
  const wrap=make('div',null,{className:'importrows'}),table=make('table',null,{className:'register importtable'}),head=make('tr'),body=make('tbody')
  head.append(make('th',say('Row')),make('th',say('Result')))
  answer.columns.forEach((c,i)=>{
   const cell=make('th'),select=make('select',null,{ariaLabel:say('Column {1} fills',c.header)})
   select.add(new Option(say('Leave out'),'',!c.field,!c.field))
   for(const f of answer.fields){
    const other=job.columns.indexOf(f.name)
    select.add(new Option(f.label+(other>=0&&other!==i?' (used)':''),f.name,f.name===c.field,f.name===c.field))
   }
   select.dataset.mapped=c.field?'yes':'no'
   select.onchange=()=>{
    job.columns=job.columns.map((v,at)=>at===i?select.value:v===select.value||clash(v,select.value)?'':v)
    look(form)
   }
   cell.append(make('span',c.header),select);head.append(cell)
  })
  const shown=answer.rows.filter(r=>!job.tab||r.state===job.tab)
  for(const r of shown){
   const line=make('tr'),result=make('td')
   if(ready){
    line.dataset.state=r.state
    const chip=make('span',states[r.state],{className:'docstate'});chip.dataset.state=states[r.state]
    result.append(chip)
    if(r.problem)result.append(make('small',r.problem))
   }
   line.append(make('td',String(r.line),{className:'quiet'}),result)
   r.cells.forEach((text,i)=>{
    const field=answer.columns[i].field,f=answer.fields.find(x=>x.name===field)
    const cell=make('td',r.values[field]&&(f?.kind==='number'||f?.kind==='date')?r.values[field]:text)
    if(f?.kind==='number')cell.className='num'
    if(!field)cell.classList.add('quiet')
    line.append(cell)
   })
   body.append(line)
  }
  const top=make('thead');top.append(head);table.append(top,body);wrap.append(table)
  const all=n.new+n.duplicate+n.wrong
  if(ready&&answer.rows.length<all)wrap.append(make('p',say('The first rows of each kind are shown. The import covers all {1}.',all),{className:'quiet'}))
  const foot=make('div',null,{className:'importfoot'}),go=make('button',n.new&&ready?(n.new===1?say('Import 1 row'):say('Import {1} rows',n.new)):say('Nothing to import yet'),{type:'button',className:'primary',disabled:!ready||!n.new})
  const note=[]
  if(ready&&n.duplicate)note.push(n.duplicate===1?say('1 already there, so it is left out'):say('{1} already there, so they are left out',n.duplicate))
  if(ready&&n.wrong)note.push(n.wrong===1?say('1 with a problem, so it is left out'):say('{1} with a problem, so they are left out',n.wrong))
  if(ready&&!n.new&&n.duplicate&&!n.wrong)go.textContent=say('Everything is there already')
  go.onclick=async()=>{
   go.disabled=true
   const done=await ask(form,true)
   if(!done)return
   keep(job.key,{columns:job.columns,order:job.order,decimal:job.decimal})
   finish(form,done)
  }
  foot.append(make('span',note.join('. '),{className:'quiet'}),go)
  area.replaceChildren(bar,wrap,foot)
 }
 function clash(a,b){return b&&a&&a!==b&&a.replace(/[+-]$/,'')===b.replace(/[+-]$/,'')&&(!/[+-]$/.test(a)||!/[+-]$/.test(b))}
 function finish(form,done){
  const area=one('[data-import-preview]',form),box=make('section',null,{className:'importdone'})
  box.append(make('h2',done.counts.new===1?say('1 row imported'):say('{1} rows imported',done.counts.new)))
  const left=[]
  if(done.followed)left.push(done.followed===1?say('Your rules took care of 1'):say('Your rules took care of {1}',done.followed))
  if(done.counts.duplicate)left.push(done.counts.duplicate===1?say('1 was there already'):say('{1} were there already',done.counts.duplicate))
  if(done.counts.wrong)left.push(done.counts.wrong===1?say('1 had a problem and was left out'):say('{1} had a problem and were left out',done.counts.wrong))
  if(left.length)box.append(make('p',left.join('. ')+'.'))
  if(done.rows.length){
   const list=make('ul')
   for(const r of done.rows)list.append(make('li',say('Row {1}: {2}',r.line,r.problem)))
   box.append(list)
  }
  const next=one('[data-import-next]',form)
  if(next){
   const link=next.content.firstElementChild.cloneNode(true),target=new URL(link.href,location.href)
   for(const [k,v] of Object.entries(fixed(form)))link.href=target.pathname.replace('{'+k+'}',v).replace('%7B'+k+'%7D',v)+target.search
   box.append(link)
  }
  jobs.delete(form);delete form.dataset.loaded
  form.dataset.done=''
  area.replaceChildren(box)
  notice(say('{1} imported',done.counts.new))
 }
 document.addEventListener('change',e=>{
  const form=e.target.closest?.('[data-import]')
  if(!form)return
  if(e.target.matches('[data-import-file]'))open(form,e.target.files[0]).catch(error=>problem(form,error.message))
  if(e.target.matches('[data-fixed]'))look(form)
 })
 document.addEventListener('submit',e=>{if(e.target.matches('[data-import]'))e.preventDefault()},true)
 for(const kind of ['dragover','dragleave','drop'])document.addEventListener(kind,e=>{
  const zone=e.target.closest?.('[data-import-drop]')
  if(!zone||!e.dataTransfer?.types.includes('Files'))return
  e.preventDefault()
  zone.toggleAttribute('data-over',kind==='dragover')
  if(kind==='drop')open(zone.closest('[data-import]'),e.dataTransfer.files[0]).catch(error=>problem(zone.closest('[data-import]'),error.message))
 })
})()

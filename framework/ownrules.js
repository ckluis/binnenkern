// The rules of own fields. On the page about a field, the hidden input named
// _rules keeps them as text, and the server draws the choices again when that is
// needed. On the form of a record, the server says which fields are needed and
// which choices are left while somebody fills it in.
;(()=>{
 const part=(box,name)=>one('[data-rule-part="'+name+'"]',box)
 const read=(box,name)=>{
  const at=part(box,name)
  if(!at)return []
  if(at.matches('input,select,textarea'))return at.value===''?[]:[at.value]
  return all('input:checked',at).map(x=>x.value)
 }
 const text=(box,name)=>read(box,name)[0]||''
 function rulesOf(box){
  const allows={}
  for(const row of all('[data-own-allows]',box))allows[row.dataset.ownAllows]=all('input:checked',row).map(x=>x.value)
  return {needed:text(box,'needed'),any:text(box,'any')==='true',when:all('[data-rule-test]',box).map(t=>{
   if(chosenSince(part(t,'field')))return {field:text(t,'field'),op:'',values:[]}
   const op=text(t,'op'),x={field:text(t,'field'),op}
   if(op!=='missing'&&op!=='present')x.values=read(t,'values')
   return x
  }),depends:text(box,'depends'),allows}
 }
 let asked=0
 async function draw(box,focus){
  const n=++asked,url=new URL(location.href)
  url.searchParams.set('_rules',one('[name=_rules]',box).value)
  drawing(box,true)
  const page=await drawn(url,()=>n===asked&&box.isConnected),next=page&&one('[data-own-rules]',page)
  if(!page)return
  if(!next){drawing(box,false);pageChanged();return}
  box.replaceChildren(...next.childNodes);drawing(box,false,box,focus)
 }
 const keep=(box,rules)=>{one('[name=_rules]',box).value=JSON.stringify(rules);const form=box.closest('form');if(form)form.dataset.dirty=''}
 // After the back button, as with automations.
 addEventListener('pageshow',e=>{
  if(!e.persisted)for(const box of all('[data-own-rules]'))if(!box.inert&&(cameBack()||all('select[data-rule-part]',box).some(chosenSince)))draw(box)
 })
 document.addEventListener('input',e=>{
  const box=e.target.closest?.('[data-own-rules]'),name=e.target.dataset?.rulePart
  if(!box)return
  const rules=rulesOf(box),test=e.target.closest('[data-rule-test]')
  if(name==='field'&&test)rules.when[all('[data-rule-test]',box).indexOf(test)]={field:e.target.value,op:'',values:[]}
  if(name==='depends')rules.allows={}
  keep(box,rules)
  if(['needed','field','op','depends'].includes(name)||e.target.value==='pick'||box.inert)draw(box,test?'#'+CSS.escape(test.id)+' [data-rule-part="'+name+'"]':'[data-rule-part="'+name+'"]')
 })
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('[data-rule-add],[data-rule-drop]'),box=button?.closest('[data-own-rules]')
  if(!box)return
  const rules=rulesOf(box)
  let focus='[data-rule-add]'
  if(button.matches('[data-rule-add]')){rules.when.push({field:'',op:''});focus='#own-test-'+(rules.when.length-1)+' [data-rule-part="field"]'}
  else{
   rules.when.splice(all('[data-rule-test]',box).indexOf(button.closest('[data-rule-test]')),1)
   if(!rules.when.length){rules.needed='';focus='[data-rule-part="needed"]'}
  }
  keep(box,rules);draw(box,focus)
 })

 const timers=new WeakMap(),calls=new WeakMap()
 function star(input,needed){
  const at=input.closest('[data-line]')?input.closest('td'):input.closest('label')
  at?.toggleAttribute('data-needed',needed)
  const mark=at&&one('i.must',at)
  if(mark)mark.hidden=!needed
  // A line that nobody uses needs nothing, so the server checks lines.
  if(input.closest('[data-line]')){input.toggleAttribute('data-wanted',needed);return}
  const seen=input.type==='hidden'?one('input:not([type=hidden])',input.closest('[data-picker]')||input.parentElement):input
  if(seen)seen.required=needed
 }
 function limit(select,answer){
  const was=select.value,first=select.options[0]
  first.dataset.usual??=first.text
  first.text=answer.first?select.dataset.first.replace('{field}',answer.first):first.dataset.usual
  const now=[...select.options].slice(1).map(x=>x.value)
  if(now.join('\n')===answer.choices.join('\n'))return
  select.replaceChildren(first,...answer.choices.map(x=>new Option(x,x)))
  select.value=answer.choices.includes(was)?was:''
  // Another field can depend on this one in turn.
  if(select.value!==was)select.dispatchEvent(new Event('input',{bubbles:true}))
 }
 async function follow(form){
  const some=one('[data-rules]',form)
  if(!some)return
  calls.get(form)?.abort()
  const call=new AbortController();calls.set(form,call)
  const body=new URLSearchParams()
  for(const [k,v] of new FormData(form))if(typeof v==='string'&&k[0]!=='_')body.append(k,v)
  body.set('_resource',some.dataset.rules);const id=some.dataset.rulesOf||form.dataset.record;if(id)body.set('_id',id)
  const response=await fetch(service('/query/rules'),{method:'POST',body,signal:call.signal}).catch(()=>null)
  if(!response?.ok)return
  const said=await response.json().catch(()=>null)
  if(!said||call.signal.aborted||!form.isConnected)return
  for(const input of all('[data-rules]',form)){
   const answer=said[input.name]
   if(!answer)continue
   if(answer.choices&&input.localName==='select')limit(input,answer)
   star(input,answer.needed)
  }
 }
 const later=e=>{
  const form=e.target.form||e.target.closest?.('form')
  if(!form||!one('[data-rules]',form))return
  clearTimeout(timers.get(form));timers.set(form,setTimeout(()=>follow(form),150))
 }
 for(const kind of ['input','change','bk-choose'])document.addEventListener(kind,later)
})()

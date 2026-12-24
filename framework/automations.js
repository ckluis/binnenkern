// Make an automation. A form marked data-rule holds what starts it, which
// conditions count and what it does. Its hidden input named rule keeps all of
// that as text. When somebody chooses another field or adds a step, the server
// draws the form again, because it knows what can be chosen next.
;(()=>{
 const formOf=x=>x.closest?.('form[data-rule]')
 const part=(box,name)=>one('[data-rule-part="'+name+'"]',box)
 // A part is one input, or several boxes to tick.
 const read=(box,name)=>{
  const at=part(box,name)
  if(!at)return []
  if(at.matches('input,select,textarea'))return at.value===''?[]:[at.value]
  return all('input:checked',at).map(x=>x.value)
 }
 const text=(box,name)=>read(box,name)[0]||''
 let later=0,asked=0
 function ruleOf(form){
  const when=one('[data-rule-when]',form),w={kind:text(when,'kind')}
  for(const k of ['field','every','on'])if(text(when,k))w[k]=text(when,k)
  if(read(when,'to').length)w.to=read(when,'to')
  const days=Number.parseInt(text(when,'days'),10)
  if(days)w.days=text(when,'side')==='before'?-Math.abs(days):Math.abs(days)
  const out={when:w,if:all('[data-rule-test]',form).map(t=>{
   const op=text(t,'op'),x={field:text(t,'field'),op}
   if(op!=='missing'&&op!=='present')x.values=read(t,'values')
   return x
  }),then:all('[data-rule-step]',form).map(s=>{
   const x={do:text(s,'do')}
   for(const k of ['field','action','create','text'])if(text(s,k))x[k]=text(s,k)
   const people=read(s,'people').map(Number)
   if(people.length)x.people=people
   const values={}
   for(const v of all('[data-rule-value]',s))if(text(v,'name'))values[text(v,'name')]=read(v,'value').join(',')
   if(Object.keys(values).length)x.values=values
   return x
  })}
  if(text(form,'of'))out.of=text(form,'of')
  if(text(form,'any')==='true')out.any=true
  return out
 }
 const keep=(form,rule)=>{form.dataset.dirty='';form.elements.rule.value=JSON.stringify(rule)}
 // whole draws every choice again. Otherwise only the summary follows, so that
 // nobody loses the place where they type.
 async function draw(form,whole,focus){
  const n=++asked,url=new URL(location.href)
  url.searchParams.set('_rule',form.elements.rule.value)
  const response=await fetch(url,{headers:{Accept:'text/html'}})
  if(!response.ok||n!==asked)return
  const page=new DOMParser().parseFromString(await response.text(),'text/html')
  for(const name of whole?['data-rule-body','data-rule-words']:['data-rule-words']){
   const at=one('['+name+']',form),next=one('['+name+']',page)
   if(at&&next)at.replaceChildren(...next.childNodes)
  }
  if(whole&&focus)one(focus,form)?.focus()
 }
 const follow=(form,whole,focus)=>{clearTimeout(later);later=setTimeout(()=>draw(form,whole,focus).catch(()=>{}),whole?0:300)}
 // where names an element in a way that also finds it in the next drawing.
 function where(form,at){
  const row=at.closest('[data-rule-value],[data-rule-test],[data-rule-step],[data-rule-when]')
  if(!row||!at.dataset.rulePart)return at.dataset.rulePart?'[data-rule-part="'+at.dataset.rulePart+'"]':''
  return row.id?'#'+CSS.escape(row.id)+' [data-rule-part="'+at.dataset.rulePart+'"]':''
 }
 document.addEventListener('input',e=>{
  const form=formOf(e.target)
  if(!form||e.target.name==='name')return
  const rule=ruleOf(form),name=e.target.dataset.rulePart
  // What was chosen for another kind of record means nothing here.
  if(name==='of'){rule.when={kind:rule.when.kind};rule.if=[];rule.then=[{do:'set'}]}
  if(name==='kind')rule.when={kind:rule.when.kind}
  if(name==='every')delete rule.when.on
  const test=e.target.closest('[data-rule-test]'),step=e.target.closest('[data-rule-step]'),value=e.target.closest('[data-rule-value]')
  if(name==='field'&&test)rule.if[all('[data-rule-test]',form).indexOf(test)]={field:e.target.value,op:'',values:[]}
  else if(name==='field'&&!step)delete rule.when.to
  if(name==='do')rule.then[all('[data-rule-step]',form).indexOf(step)]={do:e.target.value}
  if(name==='create')delete rule.then[all('[data-rule-step]',form).indexOf(step)].values
  if(name==='name'&&value)rule.then[all('[data-rule-step]',form).indexOf(step)].values[e.target.value]=''
  keep(form,rule)
  follow(form,['of','kind','every','field','op','do','create','name'].includes(name)||e.target.value==='pick',where(form,e.target))
 })
 // A list too long to show answers while somebody types.
 let seek=0
 document.addEventListener('input',e=>{
  const route=e.target.dataset?.ruleSeek,list=route&&e.target.list
  if(!list||e.inputType==='insertReplacementText')return
  clearTimeout(seek);seek=setTimeout(async()=>{
   const url=new URL(formOf(e.target).action);url.searchParams.set('find',route);url.searchParams.set('q',e.target.value)
   const response=await fetch(url,{headers:{Accept:'application/json'}}).catch(()=>null)
   if(!response?.ok)return
   for(const x of all('[data-found]',list))x.remove()
   list.append(...(await response.json()).map(x=>{const o=document.createElement('option');o.value=x;o.dataset.found='';return o}))
  },150)
 })
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('[data-rule-add],[data-rule-drop],[data-rule-up],[data-rule-try]'),form=button&&formOf(button)
  if(!form)return
  if(button.matches('[data-rule-try]')){attempt(form,button);return}
  const rule=ruleOf(form),step=button.closest('[data-rule-step]'),i=step?all('[data-rule-step]',form).indexOf(step):-1
  let focus=''
  if(button.dataset.ruleAdd==='if'){rule.if.push({field:'',op:''});focus='#rule-test-'+(rule.if.length-1)+' [data-rule-part="field"]'}
  else if(button.dataset.ruleAdd==='then'){rule.then.push({do:'set'});focus='#rule-step-'+(rule.then.length-1)+' [data-rule-part="do"]'}
  else if(button.dataset.ruleAdd==='value'){(rule.then[i].values||={})[button.value]='';focus='#rule-step-'+i+'-'+button.value+' [data-rule-part="value"]'}
  else if(button.matches('[data-rule-up]')){if(i<1)return;rule.then.splice(i-1,0,...rule.then.splice(i,1));focus='#rule-step-'+(i-1)+' [data-rule-part="do"]'}
  else{
   const value=button.closest('[data-rule-value]'),test=button.closest('[data-rule-test]')
   if(value)delete rule.then[i].values[text(value,'name')]
   else if(test)rule.if.splice(all('[data-rule-test]',form).indexOf(test),1)
   else if(rule.then.length>1)rule.then.splice(i,1)
   focus=value?'#rule-step-'+i+' [data-rule-part="do"]':'[data-rule-add="'+(test?'if':'then')+'"]'
  }
  keep(form,rule);follow(form,true,focus)
 })
 async function attempt(form,button){
  const box=one('[data-rule-tried]',form)
  keep(form,ruleOf(form));button.disabled=true
  try{
   const response=await fetch(form.action,{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify({op:'try',rule:JSON.parse(form.elements.rule.value)})})
   const said=await response.text(),answer=response.ok?JSON.parse(said):{},line=(tag,words,href)=>{
    const x=document.createElement(tag);x.textContent=words
    if(href){const a=document.createElement('a');a.href=href;a.textContent=words;x.replaceChildren(a)}
    return x
   }
   const out=[]
   if(!response.ok)out.push(line('p',said.trim()||box.dataset.failed))
   else{
    if(form.elements.of?.value||one('[data-rule-part="of"]',form)?.value)out.push(line('p',box.dataset.fits.replace('{n}',answer.count)))
    if(answer.records.length){const list=document.createElement('ul');list.append(...answer.records.map(r=>line('li',r.number+' '+r.title,r.href)));out.push(list)}
    if(answer.lines.length){out.push(line('p',box.dataset.would));const list=document.createElement('ol');list.append(...answer.lines.map(x=>line('li',x)));out.push(list)}
    if(answer.problem){const p=line('p',answer.problem);p.className='doclate';out.push(p)}
   }
   box.replaceChildren(...out);box.hidden=false
  }finally{button.disabled=false}
 }
})()

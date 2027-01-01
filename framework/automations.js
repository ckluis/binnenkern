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
 // moved tells that the page was drawn for another choice. What stands beside
 // it belongs to that one.
 const moved=(box,name)=>chosenSince(part(box,name))
 // A step that chooses holds branches with conditions and steps of their own.
 // holder is the branch or the form that an element belongs to.
 const holder=x=>x.parentElement.closest('[data-rule-branch],form[data-rule]')
 const within=(box,kind)=>all('['+kind+']',box).filter(x=>holder(x)===box)
 const own=(box,name)=>{const at=all('[data-rule-part="'+name+'"]',box).find(x=>holder(x)===box&&!x.closest('[data-rule-test]'));return at?.value||''}
 const testsOf=box=>within(box,'data-rule-test').map(t=>{
  if(moved(t,'field'))return {field:text(t,'field'),op:'',values:[]}
  const op=text(t,'op'),x={field:text(t,'field')+(text(t,'field').endsWith('.')?text(t,'far'):''),op}
  if(op!=='missing'&&op!=='present')x.values=read(t,'values')
  return x
 })
 const stepsOf=box=>within(box,'data-rule-step').map(s=>{
  const x={do:text(s,'do')}
  if(moved(s,'do'))return fresh[x.do]?.()||x
  if(x.do==='choose'){
   x.branches=all('[data-rule-branch]',s).map(b=>{const y={if:testsOf(b),then:stepsOf(b)};if(own(b,'any')==='true')y.any=true;return y})
   return x
  }
  for(const k of ['field','action','create','text','to','subject','method','path'])if(text(s,k))x[k]=text(s,k)
  if(text(s,'service'))x.service=Number(text(s,'service'))
  if(part(s,'document')?.checked)x.document=true
  const send=all('[data-rule-send]',s).map(p=>({name:text(p,'key').trim(),text:text(p,'say')}))
  if(send.length)x.send=send
  // An event holds the fields that are ticked, for the record and for its lines.
  if(x.do==='event'){
   const parts=all('[data-rule-event]',s).map(p=>({of:p.dataset.ruleEvent,lines:'lines' in p.dataset,fields:read(p,'fields'),personal:read(p,'personal')}))
   x.event={}
   for(const {of,lines,fields,personal} of parts){
    const y={};if(fields.length)y.fields=fields;if(personal.length)y.personal=personal
    if(!lines)Object.assign(x.event,y)
    else if(fields.length||personal.length)(x.event.lines||=[]).push({of,...y})
   }
  }
  // A wait lasts for hours or days, or ends around a date of the record.
  if(x.do==='wait'){
   const n=Math.abs(Number.parseInt(text(s,'days'),10))||0
   if(x.field){if(n)x.days=text(s,'side')==='before'?-n:n}
   else if(text(s,'unit')==='hours')x.hours=n||1
   else if(n)x.days=n
   if(text(s,'time')&&(x.field||text(s,'unit')!=='hours'))x.time=text(s,'time')
  }
  const people=read(s,'people').map(Number)
  if(people.length)x.people=people
  const values={}
  if(!moved(s,'create'))for(const v of all('[data-rule-value]',s))if(text(v,'name'))values[text(v,'name')]=read(v,'value').join(',')
  if(Object.keys(values).length)x.values=values
  return x
 })
 // inside finds the part of the rule that a branch or the form stands for.
 function inside(form,rule,box){
  if(box===form)return rule
  const step=box.closest('[data-rule-step]')
  return rule.then[within(form,'data-rule-step').indexOf(step)].branches[all('[data-rule-branch]',step).indexOf(box)]
 }
 // spot finds a step or a condition: the list it is in, and its place there.
 function spot(form,rule,x,kind){
  if(!x)return null
  const box=holder(x),list=inside(form,rule,box)[kind==='data-rule-step'?'then':'if'],i=within(box,kind).indexOf(x)
  return {list,i,at:box===form?'':box.dataset.at+(kind==='data-rule-step'?'_':'-')}
 }
 const fresh={wait:()=>({do:'wait',days:1}),event:()=>({do:'event',event:{}}),email:()=>({do:'email',subject:'',text:''}),call:()=>({do:'call',send:[{name:'text',text:''}]}),choose:()=>({do:'choose',branches:[{if:[{field:'',op:''}],then:[{do:'set'}]},{if:[],then:[{do:'set'}]}]})}
 function ruleOf(form){
  const when=one('[data-rule-when]',form),w={kind:text(when,'kind')}
  if(moved(when,'kind'))return {of:text(form,'of'),when:w,if:testsOf(form),then:stepsOf(form),...own(form,'any')==='true'&&{any:true}}
  for(const k of ['field','every','on','label'])if(text(when,k))w[k]=text(when,k)
  if(read(when,'to').length)w.to=read(when,'to')
  if(read(when,'roles').length)w.roles=read(when,'roles')
  const days=Number.parseInt(text(when,'days'),10)
  if(days)w.days=text(when,'side')==='before'?-Math.abs(days):Math.abs(days)
  const out={when:w,if:testsOf(form),then:stepsOf(form)}
  if(text(form,'of'))out.of=text(form,'of')
  if(own(form,'any')==='true')out.any=true
  return out
 }
 const keep=(form,rule)=>{form.dataset.dirty='';form.elements.rule.value=JSON.stringify(rule)}
 // whole draws every choice again. The choices wait for that, because what
 // somebody does in the old ones would get lost. Otherwise only the summary
 // follows, so that nobody loses the place where they type.
 async function draw(form,whole,focus){
  const n=++asked,url=new URL(location.href)
  url.searchParams.set('_rule',form.elements.rule.value)
  const page=await drawn(url,()=>n===asked&&form.isConnected)
  if(!page)return
  if(whole&&!one('[data-rule-body]',page)){drawing(one('[data-rule-body]',form),false);pageChanged();return}
  for(const name of whole?['data-rule-body','data-rule-words']:['data-rule-words']){
   const at=one('['+name+']',form),next=one('['+name+']',page)
   if(at&&next)at.replaceChildren(...next.childNodes)
  }
  if(whole)drawing(one('[data-rule-body]',form),false,form,focus)
 }
 const follow=(form,whole,focus)=>{
  clearTimeout(later);asked++
  const body=one('[data-rule-body]',form)
  // Two choices that were made before this script came follow each other.
  if(whole||body.inert){drawing(body,true);draw(form,true,focus).catch(()=>{})}
  else later=setTimeout(()=>draw(form,false).catch(()=>{}),300)
 }
 // After the back button the rule is the one somebody left, and not the one that
 // the page shows.
 addEventListener('pageshow',e=>{
  if(!e.persisted)for(const form of all('form[data-rule]')){const body=one('[data-rule-body]',form);if(body&&!body.inert&&(cameBack()||all('select[data-rule-part]',body).some(chosenSince)))follow(form,true)}
 })
 // where names an element in a way that also finds it in the next drawing.
 function where(form,at){
  const row=at.closest('[data-rule-send],[data-rule-value],[data-rule-test],[data-rule-step],[data-rule-branch],[data-rule-when]')
  if(!row||!at.dataset.rulePart)return at.dataset.rulePart?'[data-rule-part="'+at.dataset.rulePart+'"]':''
  return row.id?'#'+CSS.escape(row.id)+' [data-rule-part="'+at.dataset.rulePart+'"]':''
 }
 document.addEventListener('input',e=>{
  const form=formOf(e.target)
  if(!form||e.target.name==='name')return
  // The fields on the page still belong to the other kind of record.
  if(e.target.dataset.rulePart!=='of'&&moved(form,'of'))return
  const rule=ruleOf(form),name=e.target.dataset.rulePart
  // What was chosen for another kind of record means nothing here.
  if(name==='of'){rule.when={kind:rule.when.kind};rule.if=[];const was=JSON.parse(form.elements.rule.value||'{}').then?.[0];rule.then=[was?.do==='event'?{do:'event',service:was.service,event:{}}:{do:'set'}]}
  if(name==='kind')rule.when={kind:rule.when.kind}
  if(name==='every')delete rule.when.on
  const test=spot(form,rule,e.target.closest('[data-rule-test]'),'data-rule-test'),step=spot(form,rule,e.target.closest('[data-rule-step]'),'data-rule-step'),value=e.target.closest('[data-rule-value]')
  if(name==='field'&&test)test.list[test.i]={field:e.target.value,op:'',values:[]}
  else if(name==='field'&&!step)delete rule.when.to
  // Another field of the linked record. The test names it already.
  if(name==='far'&&test)test.list[test.i]={field:test.list[test.i].field,op:'',values:[]}
  if(name==='field'&&step?.list[step.i].do==='wait'){const x=step.list[step.i];step.list[step.i]=x.field?{do:'wait',field:x.field}:{do:'wait',days:1}}
  if(name==='do')step.list[step.i]=(fresh[e.target.value]||(()=>({do:e.target.value})))()
  if(name==='create')delete step.list[step.i].values
  if(name==='name'&&value)step.list[step.i].values[e.target.value]=''
  keep(form,rule)
  follow(form,['of','kind','every','field','far','op','do','create','name','unit'].includes(name)||e.target.value==='pick',where(form,e.target))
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
  const rule=ruleOf(form),step=spot(form,rule,button.closest('[data-rule-step]'),'data-rule-step'),box=holder(button),what=button.dataset.ruleAdd
  const here=()=>step.list[step.i],id=()=>'#rule-step-'+step.at+step.i
  let focus=''
  if(what==='if'||what==='then'){
   const list=inside(form,rule,box)[what],at=box===form?'':box.dataset.at+(what==='if'?'-':'_')
   list.push(what==='if'?{field:'',op:''}:{do:'set'})
   focus='#rule-'+(what==='if'?'test-':'step-')+at+(list.length-1)+' [data-rule-part="'+(what==='if'?'field':'do')+'"]'
  }
  else if(what==='value'){(here().values||={})[button.value]='';focus=id()+'-'+button.value+' [data-rule-part="value"]'}
  else if(what==='send'){(here().send||=[]).push({name:'',text:''});focus=id()+'-send-'+(here().send.length-1)+' [data-rule-part="key"]'}
  else if(what==='branch'){
   // A branch goes before the one for everything else.
   const list=here().branches,last=list.length>1&&!list.at(-1).if.length?list.length-1:list.length
   list.splice(last,0,{if:[{field:'',op:''}],then:[{do:'set'}]});focus='#rule-test-'+step.at+step.i+'_'+last+'-0 [data-rule-part="field"]'
  }
  else if(what==='otherwise'){here().branches.push({if:[],then:[{do:'set'}]});focus='#rule-step-'+step.at+step.i+'_'+(here().branches.length-1)+'_0 [data-rule-part="do"]'}
  else if(button.matches('[data-rule-up]')){if(step.i<1)return;step.list.splice(step.i-1,0,...step.list.splice(step.i,1));focus='#rule-step-'+step.at+(step.i-1)+' [data-rule-part="do"]'}
  else{
   const value=button.closest('[data-rule-value]'),send=button.closest('[data-rule-send]'),test=spot(form,rule,button.closest('[data-rule-test]'),'data-rule-test'),scope=box===form?'':'[data-at="'+box.dataset.at+'"] '
   if(value){delete here().values[text(value,'name')];focus=id()+' [data-rule-part="do"]'}
   else if(send){here().send.splice(all('[data-rule-send]',button.closest('[data-rule-step]')).indexOf(send),1);focus=id()+' [data-rule-add="send"]'}
   else if(test){test.list.splice(test.i,1);focus=scope+'[data-rule-add="if"]'}
   else if(button.dataset.ruleDrop==='branch'){const outer=spot(form,rule,button.closest('[data-rule-branch]').closest('[data-rule-step]'),'data-rule-step');outer.list[outer.i].branches.splice(all('[data-rule-branch]',button.closest('[data-rule-branch]').closest('[data-rule-step]')).indexOf(button.closest('[data-rule-branch]')),1);focus='#rule-step-'+outer.at+outer.i+' [data-rule-part="do"]'}
   else if(step.list.length>1){step.list.splice(step.i,1);focus=scope+'[data-rule-add="then"]'}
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

// Copied values reach an input exactly as the server wrote them.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/lines.js',import.meta.url),'utf8')
test('a preview fills blank copied inputs without reformatting them',async()=>{
 const events={}
 const cell=name=>({name:'order_lines[0]['+name+']',value:'',step:'any',textContent:'',dataset:{show:name}})
 const rate=cell('sol_rate'),price=cell('sol_price'),amount=cell('sol_amount')
 price.value='12.00'
 const problem={textContent:'',hidden:true}
 const row={querySelectorAll:q=>q==='[data-show]'?[amount]:q==='[data-from]'?[rate,price]:[]}
 const table={dataset:{lines:'order_lines'},querySelectorAll:q=>q==='[data-line]'?[row]:[]}
 const form={dataset:{calculate:'orders'},matches:()=>true,isConnected:true,querySelector:q=>q.startsWith('[data-spread')?null:problem,querySelectorAll:q=>q==='[data-lines]'?[table]:[]}
 let sent
 const ctx=vm.createContext({window:{addEventListener(){}},service:x=>x,AbortController,URLSearchParams,WeakMap,clearTimeout,setTimeout,
  FormData:class{*[Symbol.iterator](){yield ['order_lines[0][sol_prd_fk]','1']}},
  one:(q,r)=>r.querySelector(q),all:(q,r)=>Array.from(r.querySelectorAll(q)),
  document:{addEventListener:(n,f)=>(events[n]||=[]).push(f),activeElement:null},
  fetch:async(url,o)=>{sent=[url,String(o.body)];return {ok:true,json:async()=>({problem:'Needs a customer',record:{},lines:{order_lines:[{_row:0,sol_rate:{input:'8.25',text:'8.25'},sol_price:{input:'1850.00',text:'$1,850.00'},sol_amount:{input:'1850.00',text:'$1,850.00'}}]}})}}})
 vm.runInContext(say+source,ctx)
 for(const f of events.input)f({target:{form}})
 await new Promise(r=>setTimeout(r,220))
 assert.match(sent[1],/_resource=orders/)
 assert.equal(rate.value,'8.25')
 assert.equal(price.value,'12.00')
 assert.equal(amount.textContent,'$1,850.00')
 assert.equal(problem.textContent,'Needs a customer')
 assert.equal(problem.hidden,false)
})
test('an amount goes to the lines, lower until a day, and what a person typed stays',async()=>{
 const events={}
 const day={name:'pay_date',value:'2026-12-20',dataset:{},matches:()=>false}
 const total={name:'pay_amount',value:'',step:'0.01',dataset:{spread:'',day:'pay_date'},matches:()=>false}
 const part=(max,early,until)=>({value:'',max,dataset:{part:'',...(until?{early,until}:{})},matches:q=>q==='[data-part]'})
 const parts=[part('100.00','98.00','2026-12-25'),part('50.00'),part('200.00','196.00','2026-12-25')]
 const form={dataset:{},matches:()=>false,elements:{pay_date:day},querySelector:q=>q==='[data-spread]'?total:null,querySelectorAll:q=>q==='[data-part]'?parts:[]}
 for(const x of [day,total,...parts])x.form=form
 const ctx=vm.createContext({window:{addEventListener(){}},service:x=>x,AbortController,URLSearchParams,WeakMap,clearTimeout,setTimeout,FormData:class{},
  one:(q,r)=>r.querySelector(q),all:(q,r)=>Array.from(r.querySelectorAll(q)),
  document:{addEventListener:(n,f)=>(events[n]||=[]).push(f),activeElement:null}})
 vm.runInContext(say+source,ctx)
 const type=(x,v)=>{x.value=v;for(const f of events.input)f({target:x});return parts.map(x=>x.value).join(' ')}
 assert.equal(type(total,'344'),'98.00 50.00 196.00')
 assert.equal(type(total,'196'),'0.00 0.00 196.00')
 assert.equal(type(total,'345'),'99.00 50.00 196.00')
 assert.equal(type(total,'344'),'98.00 50.00 196.00')
 assert.equal(type(day,'2026-12-26'),'100.00 50.00 194.00')
 assert.equal(type(parts[1],'20.00'),'100.00 20.00 194.00')
 assert.equal(total.value,'314.00')
 assert.equal(type(day,'2026-12-20'),'100.00 20.00 194.00')
 assert.equal(type(total,'344'),'98.00 50.00 196.00')
})
test('an action form shows the documents it would make',async()=>{
 const events={}
 const total={textContent:'',dataset:{show:'invoices.inv_amount'}},left={textContent:'9',dataset:{show:'sor_open'}},gone={textContent:'x',dataset:{show:'credits.crd_amount'}}
 const form={dataset:{preview:''},isConnected:true,matches:q=>q==='form',getAttribute:()=>'/api/actions/ship',querySelector:()=>null,querySelectorAll:q=>q==='[data-show]'?[total,left,gone]:[]}
 let sent
 const ctx=vm.createContext({window:{addEventListener(){}},service:x=>x,AbortController,URLSearchParams,WeakMap,clearTimeout,setTimeout,
  FormData:class{*[Symbol.iterator](){yield ['id','1']}},
  one:(q,r)=>r.querySelector(q),all:(q,r)=>Array.from(r.querySelectorAll(q)),
  document:{addEventListener:(n,f)=>(events[n]||=[]).push(f),activeElement:null},
  fetch:async(url,o)=>{sent=[url,String(o.body)];return {ok:true,json:async()=>({problem:'',record:{sor_open:{text:'3'}},made:{invoices:{inv_amount:{text:'$12.00'}}}})}}})
 vm.runInContext(say+source,ctx)
 for(const f of events.toggle)f({target:form,newState:'closed'})
 await new Promise(r=>setTimeout(r,220))
 assert.equal(sent,undefined)
 for(const f of events.toggle)f({target:form,newState:'open'})
 await new Promise(r=>setTimeout(r,220))
 assert.deepEqual(sent,['/api/actions/ship/preview','id=1'])
 assert.deepEqual([total.textContent,left.textContent,gone.textContent],['$12.00','3',''])
})

// A small document with one line, enough for the parts of the script under test.
function sheet(inputs,line,answer,more={}){
 const events={},sent=[]
 const matching=(list,q)=>{
  const m=/^\[data-from~="(.*)"\]$/.exec(q)
  return q==='[data-from]'?list.filter(x=>x.dataset.from):m?list.filter(x=>(x.dataset.from||'').split(' ').includes(m[1])):[]
 }
 const row={querySelectorAll:q=>q.startsWith('[data-usual-of')?line.notes||[]:matching(line.cells,q)}
 const table={dataset:{lines:'order_lines'},querySelectorAll:q=>q==='[data-line]'?[row]:[]}
 const form={dataset:{calculate:'orders',...more},matches:()=>true,isConnected:true}
 const every=[...inputs,...line.cells]
 form.querySelectorAll=q=>q==='[data-lines]'?[table]:q==='select,input'?every:q.split(',').flatMap(x=>matching(every,x))
 form.querySelector=q=>form.querySelectorAll(q)[0]||(q.startsWith('[data-problem]')?more.problem:null)
 for(const x of inputs){x.form=form;x.closest=()=>null}
 for(const x of line.cells){x.form=form;x.closest=q=>q==='[data-line]'?row:null}
 const ctx=vm.createContext({window:{addEventListener(){}},service:x=>x,AbortController,URLSearchParams,WeakMap,clearTimeout,setTimeout,location:{search:more.search||''},
  FormData:class{*[Symbol.iterator](){for(const x of every)yield [x.name,x.value]}},
  one:(q,r)=>r.querySelector(q),all:(q,r)=>Array.from(r.querySelectorAll(q)),
  document:{addEventListener:(n,f)=>(events[n]||=[]).push(f),activeElement:null,querySelectorAll:q=>q.startsWith('form[data-calculate][data-create')&&form.dataset.create==='yes'?[form]:[]},
  fetch:async(url,o)=>{sent.push(new URLSearchParams(String(o.body)));return {ok:true,json:async()=>answer(sent.at(-1))}}})
 vm.runInContext(say+source,ctx)
 return {ctx,sent,change:async x=>{for(const f of events.change)f({target:x});await new Promise(r=>setTimeout(r,220))}}
}
test('a list price follows the quantity until somebody types another',async()=>{
 const count={name:'order_lines[0][sol_quantity]',value:'1',dataset:{}},price={name:'order_lines[0][sol_price]',value:'90.00',dataset:{from:'?sol_quantity sol_prd_fk ?.sor_prl_fk'}}
 const list={name:'sor_prl_fk',value:'1',dataset:{}},frame={hidden:true,toggleAttribute(_,off){this.hidden=off}},note={textContent:'',closest:()=>frame}
 const usual=q=>Number(q)>=10?'80.00':'90.00'
 const page=sheet([list],{cells:[count,price],notes:[note]},body=>{
  const own=usual(body.get(count.name)),given=body.get(price.name)||own
  return {problem:'',record:{},lines:{order_lines:[{_row:0,sol_price:{input:given,text:'$'+given,usual:{input:own,text:'$'+own}}}]}}
 })
 await page.change(count)
 assert.deepEqual([price.value,frame.hidden],['90.00',true])
 count.value='10';await page.change(count)
 assert.deepEqual([price.value,frame.hidden],['80.00',true])
 price.value='75';await page.change(price)
 assert.deepEqual([price.value,note.textContent,frame.hidden],['75','$80.00',false])
 count.value='1';await page.change(count)
 assert.deepEqual([price.value,note.textContent],['75','$90.00'])
 // Another list of the whole document asks again as well.
 price.value='90';await page.change(list)
 assert.equal(price.value,'90.00')
})
test('a new document starts with what its customer brings along',async()=>{
 const customer={name:'sor_acc_fk',value:'8',dataset:{}},terms={name:'sor_ter_fk',value:'1',defaultValue:'1',dataset:{from:'sor_acc_fk .acc_ter_fk'}},ours={name:'sor_prl_fk',value:'7',defaultValue:'7',dataset:{from:'sor_acc_fk .acc_prl_fk'}}
 const problem={textContent:'',hidden:true}
 const answer=()=>({problem:'Sales order needs at least 1 line',record:{sor_ter_fk:{input:'3'},sor_prl_fk:{input:'2'}},lines:{}})
 // Somebody chose this one before the scripts of the page were there.
 const early={name:'sor_who_fk',value:'5',defaultValue:'1',dataset:{from:'sor_acc_fk .acc_who_fk'}}
 const page=sheet([customer,terms,ours,early],{cells:[]},answer,{create:'yes',search:'?sor_acc_fk=8&sor_prl_fk=7',problem})
 page.ctx.window.hydrateLines()
 await new Promise(r=>setTimeout(r,220))
 // What the address names stays, and nothing is wrong before somebody typed.
 assert.deepEqual([terms.value,ours.value,early.value,problem.hidden],['3','7','5',true])
 await page.change(customer)
 assert.equal(problem.hidden,false)
})

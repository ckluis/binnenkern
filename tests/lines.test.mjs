// Copied values reach an input exactly as the server wrote them.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
const source=readFileSync(new URL('../framework/lines.js',import.meta.url),'utf8')
test('a preview fills blank copied inputs without reformatting them',async()=>{
 const events={}
 const cell=name=>({name:'order_lines[0]['+name+']',value:'',step:'any',textContent:'',dataset:{show:name}})
 const rate=cell('sol_rate'),price=cell('sol_price'),amount=cell('sol_amount')
 price.value='12.00'
 const problem={textContent:'',hidden:true}
 const row={querySelectorAll:q=>q==='[data-show]'?[amount]:q==='[data-from]'?[rate,price]:[]}
 const table={dataset:{lines:'order_lines'},querySelectorAll:q=>q==='[data-line]'?[row]:[]}
 const form={dataset:{calculate:'orders'},matches:()=>true,isConnected:true,querySelector:()=>problem,querySelectorAll:q=>q==='[data-lines]'?[table]:[]}
 let sent
 const ctx=vm.createContext({window:{},AbortController,URLSearchParams,WeakMap,clearTimeout,setTimeout,
  FormData:class{*[Symbol.iterator](){yield ['order_lines[0][sol_prd_fk]','1']}},
  one:(q,r)=>r.querySelector(q),all:(q,r)=>Array.from(r.querySelectorAll(q)),
  document:{addEventListener:(n,f)=>(events[n]||=[]).push(f),activeElement:null},
  fetch:async(url,o)=>{sent=[url,String(o.body)];return {ok:true,json:async()=>({problem:'Needs a customer',record:{},lines:{order_lines:[{_row:0,sol_rate:{input:'8.25',text:'8.25'},sol_price:{input:'1850.00',text:'$1,850.00'},sol_amount:{input:'1850.00',text:'$1,850.00'}}]}})}}})
 vm.runInContext(source,ctx)
 for(const f of events.input)f({target:{form}})
 await new Promise(r=>setTimeout(r,220))
 assert.match(sent[1],/_resource=orders/)
 assert.equal(rate.value,'8.25')
 assert.equal(price.value,'12.00')
 assert.equal(amount.textContent,'$1,850.00')
 assert.equal(problem.textContent,'Needs a customer')
 assert.equal(problem.hidden,false)
})
test('an action form shows the documents it would make',async()=>{
 const events={}
 const total={textContent:'',dataset:{show:'invoices.inv_amount'}},left={textContent:'9',dataset:{show:'sor_open'}},gone={textContent:'x',dataset:{show:'credits.crd_amount'}}
 const form={dataset:{preview:''},isConnected:true,matches:q=>q==='form',getAttribute:()=>'/api/actions/ship',querySelector:()=>null,querySelectorAll:q=>q==='[data-show]'?[total,left,gone]:[]}
 let sent
 const ctx=vm.createContext({window:{},AbortController,URLSearchParams,WeakMap,clearTimeout,setTimeout,
  FormData:class{*[Symbol.iterator](){yield ['id','1']}},
  one:(q,r)=>r.querySelector(q),all:(q,r)=>Array.from(r.querySelectorAll(q)),
  document:{addEventListener:(n,f)=>(events[n]||=[]).push(f),activeElement:null},
  fetch:async(url,o)=>{sent=[url,String(o.body)];return {ok:true,json:async()=>({problem:'',record:{sor_open:{text:'3'}},made:{invoices:{inv_amount:{text:'$12.00'}}}})}}})
 vm.runInContext(source,ctx)
 for(const f of events.toggle)f({target:form,newState:'closed'})
 await new Promise(r=>setTimeout(r,220))
 assert.equal(sent,undefined)
 for(const f of events.toggle)f({target:form,newState:'open'})
 await new Promise(r=>setTimeout(r,220))
 assert.deepEqual(sent,['/api/actions/ship/preview','id=1'])
 assert.deepEqual([total.textContent,left.textContent,gone.textContent],['$12.00','3',''])
})

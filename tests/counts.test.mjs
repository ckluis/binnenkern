// A scan counts along a list, and never beyond what the list asks for.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/counts.js',import.meta.url),'utf8')
function page(rows,found={}){
 const events={},said=[],form={dataset:{}}
 form.lines=rows.map(({max,...data})=>{
  const count={value:'0',max:String(max),dispatchEvent(){for(const f of events.input)f({target:{closest:()=>form}})}}
  const numbers=data.mark&&data.mark!=='None'?{value:'',dispatchEvent(){},closest:()=>data.offer&&{offer:data.offer}}:null
  const row={dataset:{...data},count,numbers,closest:()=>form,scrollIntoView(){}}
  row.find=q=>q==='[data-count]'?count:numbers
  return row
 })
 const done={},window={}
 const ctx=vm.createContext({window,navigator:{},service:x=>x,encodeURIComponent,Event:class{},queueMicrotask,
  notice:x=>said.push(x),MutationObserver:class{observe(){}},
  one:(q,r)=>r?r.find(q):form,
  all:(q,r)=>q==='[data-line]'?r.lines:q==='[data-counted-lines]'?[done]:q==='[data-latest]'?r.lines.filter(x=>'latest' in x.dataset):[],
  document:{addEventListener:(n,f)=>(events[n]||=[]).push(f),documentElement:{}},
  fetch:async url=>({ok:true,json:async()=>found[decodeURIComponent(url.split('=')[1])]||[]})})
 vm.runInContext(say+source,ctx)
 const click=(row,data)=>{for(const f of events.click)f({target:{closest:()=>({dataset:data,form,closest:()=>row})}})}
 return {form,said,done,rows:form.lines,scan:async(...codes)=>{for(const x of codes)await window.countCode(x)},click}
}
test('codes count up to what is asked, in the unit of the code',async()=>{
 const p=page([{max:5,item:'8',codes:'TAB-R\n0850012340083'},{max:24,item:'9',codes:'DOCK\n0850012340908 x 12'}])
 await p.scan('tab-r','3*TAB-R','0850012340908')
 assert.deepEqual(p.rows.map(r=>r.count.value),[4,12])
 assert.equal(p.form.dataset.counted,'part')
 await p.scan('2*TAB-R','TAB-R')
 assert.equal(p.rows[0].count.value,5)
 assert.deepEqual(p.said,['You have all 5 of these.'])
 await p.scan('nothing')
 assert.match(p.said[1],/Nothing found for nothing/)
 p.click(p.rows[1],{countAll:''})
 assert.equal(p.form.dataset.counted,'all')
 assert.equal(p.done.textContent,2)
 p.click(p.rows[1],{countBy:'-1'})
 assert.equal(p.rows[1].count.value,23)
})
test('the same product on two lines fills one after the other',async()=>{
 const p=page([{max:1,item:'8',codes:'TAB'},{max:2,item:'8',codes:'TAB'}])
 await p.scan('TAB','TAB','TAB')
 assert.deepEqual(p.rows.map(r=>r.count.value),[1,2])
})
test('a batch names what is counted, and what follows stays with the last one',async()=>{
 const found={'B-1':[{of:6,title:'B-1'}],'B-2':[{of:6,title:'B-2'}],'X-1':[{of:7,title:'X-1'}]}
 const p=page([{max:5,item:'6',mark:'Batch',each:'10',codes:'0850012340601'}],found)
 await p.scan('0850012340601','B-1')
 assert.deepEqual([p.rows[0].count.value,p.rows[0].numbers.value],[1,'B-1 x 10'])
 await p.scan('0850012340601','B-2','0850012340601')
 assert.deepEqual([p.rows[0].count.value,p.rows[0].numbers.value],[4,'B-1 x 20, B-2 x 20'])
 for(let i=0;i<3;i++)p.click(p.rows[0],{countBy:'-1'})
 assert.deepEqual([p.rows[0].count.value,p.rows[0].numbers.value],[1,'B-1 x 10'])
 await p.scan('X-1')
 assert.deepEqual(p.said,['X-1 is not on this list.'])
})
test('a serial number counts once',async()=>{
 const p=page([{max:2,item:'7',mark:'Serial',codes:'GATE'}],{'S-1':[{of:7,title:'S-1'}],'S-2':[{of:7,title:'S-2'}]})
 await p.scan('GATE','S-1','S-1','S-2')
 assert.deepEqual([p.rows[0].count.value,p.rows[0].numbers.value],[2,'S-1, S-2'])
 assert.deepEqual(p.said,['Scan the serial number of this one.','S-1 is counted already.'])
 p.click(p.rows[0],{countBy:'-1'})
 assert.equal(p.rows[0].numbers.value,'S-1')
})
test('a number that lies somewhere else is refused',async()=>{
 const p=page([{max:5,item:'6',mark:'Batch',codes:'S',offer:{numbers:[{name:'B-1'},{name:'B-3',held:'On hold'}]}}],{'B-1':[{of:6,title:'B-1'}],'B-2':[{of:6,title:'B-2'}],'B-3':[{of:6,title:'B-3'}]})
 await p.scan('B-2','B-3','B-1')
 assert.deepEqual([p.rows[0].count.value,p.rows[0].numbers.value],[1,'B-1 x 1'])
 assert.deepEqual(p.said,['B-2 is not in stock here.','B-3 is not in stock here.'])
})
test('a code sends the form of its row, and opens a page when it is not in the list',async()=>{
 const said=[],went=[],window={},sent=[]
 const rows=['AST-1\nSN-9','AST-2'].map((tick,i)=>({dataset:{tick},form:{requestSubmit(){sent.push(i)}}}))
 const list={dataset:{ticks:'/counts/3?code='}}
 const ctx=vm.createContext({window,navigator:{},pageBase:'/app',Date,location:{assign:x=>went.push(x)},encodeURIComponent,notice:x=>said.push(x),MutationObserver:class{observe(){}},
  one:(q,r)=>r?r.form:q==='[data-ticks]'?list:null,all:q=>q==='[data-tick]'?rows:[],document:{addEventListener(){},documentElement:{}}})
 vm.runInContext(say+source,ctx)
 await window.countCode('sn-9');await window.countCode('AST-2');await window.countCode('AST-1')
 assert.deepEqual(sent,[0,1])
 assert.deepEqual(said,['AST-1 is counted already.'])
 await window.countCode('AST 7')
 assert.deepEqual(went,['/app/counts/3?code=AST%207'])
 list.dataset.ticks=''
 await window.countCode('AST-8')
 assert.deepEqual([said[1],went.length],['AST-8 is not on this list.',1])
})

import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/traces.js',import.meta.url),'utf8')
// Enough of a page for one box with numbers and the amount next to it.
function page(kind,value,quantity,offer,more={}){
 const events={},notices=[],asked=[]
 class Event{constructor(type){this.type=type}}
 const element=()=>({dataset:{},children:[],classList:{toggle(name,on){this[name]=on},add(){}},setAttribute(k,v){this[k]=v},append(...x){this.children.push(...x)},replaceChildren(){this.children=[]}})
 const form={},amount={name:'n',value:quantity,max:'',form,dispatchEvent(){}},input={value,form,dispatchEvent(){box.input()},matches:s=>s==='[data-list-of]',closest:()=>box}
 const out=element(),said=element()
 const box={dataset:{numbers:'lots',item:'6',place:'2',kind,amount:'n',way:'out',...more},input(){events.input({target:input})},closest:s=>s==='form'?form:null}
 const one=(s,within)=>within===box?{'[data-list-of]':input,'[data-offer]':out,'[data-said]':said}[s]:s==='[name="n"]'?amount:null
 const document={documentElement:element(),body:element(),createElement:element,addEventListener:(name,f)=>{const before=events[name];events[name]=e=>{before?.(e);f(e)}}}
 const ctx=vm.createContext({document,window:{},service:x=>x,navigator:{},Event,CSS:{escape:x=>x},URLSearchParams,setTimeout,clearTimeout,pageBase:'/app',one,all:()=>[box],notice:x=>notices.push(x),fetch:async url=>{asked.push(url);return {ok:true,json:async()=>offer}}})
 vm.runInContext(say+source,ctx)
 const press=name=>events.click({target:{closest:s=>s==='[data-lot]'?{dataset:{lot:name},closest:()=>box}:null}})
 const enter=()=>events.keydown({key:'Enter',target:input,preventDefault(){}})
 return {input,amount,out,said,press,enter,notices,asked,ready:()=>new Promise(done=>setTimeout(done,5))}
}
test('serial numbers are chosen, taken back and counted against the quantity',async()=>{
 const p=page('Serial','','2',{numbers:[{name:'S1',quantity:1},{name:'S2',quantity:1},{name:'S3',quantity:1,held:'Blocked'}],suggestion:''})
 await p.ready()
 assert.match(p.asked[0],/^\/api\/numbers\/lots\?item=6&place=2&quantity=2&way=out/)
 assert.equal(p.said.textContent,'Choose 2')
 assert.deepEqual(p.out.children.map(x=>x.disabled),[false,false,true])
 p.press('S1');p.press('S2')
 assert.equal(p.input.value,'S1, S2')
 assert.equal(p.said.textContent,'2 of 2 numbered')
 assert.equal(p.said.classList.short,false)
 p.press('S1')
 assert.equal(p.input.value,'S2')
 assert.equal(p.said.classList.short,true)
})
test('batches take what is left, and fill an empty quantity',async()=>{
 const offer={numbers:[{name:'B1',quantity:4,expiry:'2027-01-01'},{name:'B2',quantity:50}],suggestion:'B1 x 4, B2 x 6'}
 const p=page('Batch','','10',offer)
 await p.ready()
 assert.equal(p.said.textContent,'Takes B1 x 4, B2 x 6')
 p.press('B1');p.press('B2')
 assert.equal(p.input.value,'B1 x 4, B2 x 6')
 const empty=page('Batch','','',offer)
 await empty.ready()
 empty.press('B2')
 assert.equal(empty.amount.value,50)
 assert.equal(empty.input.value,'B2 x 50')
})
test('a box needs a number for every piece inside',async()=>{
 const p=page('Serial','','2',{numbers:[],suggestion:''},{each:'12'})
 await p.ready()
 assert.match(p.asked[0],/quantity=24&/)
 assert.equal(p.said.textContent,'Choose 24')
 const b=page('Batch','','',{numbers:[{name:'B1',quantity:24}],suggestion:''},{each:'12'})
 await b.ready()
 b.press('B1')
 assert.equal(b.amount.value,2)
})
test('a hand scanner adds one unit each time and never saves the form',async()=>{
 const p=page('Batch','B1','1',{numbers:[],suggestion:''})
 await p.ready()
 p.enter()
 assert.equal(p.input.value,'B1 x 1')
 p.input.value+=',B1';p.enter()
 assert.equal(p.input.value,'B1 x 2')
 assert.equal(p.amount.value,2)
 const s=page('Serial','S1, S1','2',{numbers:[],suggestion:''})
 await s.ready()
 s.enter()
 assert.deepEqual(s.notices,['S1 is on the list already.'])
 s.input.value='S001..S004';s.enter()
 assert.equal(s.said.textContent,'4 of 2 numbered')
})
test('a number that is held or lies elsewhere is told before saving',async()=>{
 const offer={numbers:[{name:'B1',quantity:9},{name:'B2',quantity:5,held:'is on hold'}],suggestion:''}
 const told=async(value,more,from=offer)=>{const p=page('Batch',value,'4',from,more);await p.ready();return p.said}
 assert.equal((await told('B2 x 4')).textContent,'B2 cannot be used now.')
 assert.equal((await told('b9 x 4')).textContent,'b9 is not in stock here.')
 assert.equal((await told('b9 x 4')).classList.short,true)
 assert.equal((await told('b1 x 4')).textContent,'4 of 4 numbered')
 for(const more of [{way:'in'},{with:'mov_cnt_fk:1'},{place:''}])assert.equal((await told('B9 x 4',more)).textContent,'4 of 4 numbered')
 assert.equal((await told('B9 x 4',{},{numbers:[{name:'Not numbered',quantity:9,open:true}],suggestion:''})).textContent,'4 of 4 numbered')
})

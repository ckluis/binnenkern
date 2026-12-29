import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/live.js',import.meta.url),'utf8')
test('collection filtering, empty state, and partial selection stay local',()=>{
 const items=[{textContent:'Chiller'},{textContent:'Motor'}]
 const boxes=[{checked:false,value:'1:1',dataset:{runs:'approve',amount:'5'}},{checked:true,value:'2:1',dataset:{runs:'approve close',amount:'7.5'}}]
 const buttons=['approve','reopen'].map(when=>({dataset:{when},querySelectorAll:()=>[]})),bar={hidden:true},sum={dataset:{}}
 const elements={'[data-filter]':{value:'CHILL'},'[data-count]':{},'[data-empty]':{},'[data-pick-all]':{},'[data-selected]':{}}
 const root={querySelector:s=>elements[s],querySelectorAll:s=>({'[data-item]':items,'[data-pick]:not(:disabled)':boxes,'[data-pick]:checked':boxes.filter(b=>b.checked),'[data-when]':buttons,'[data-selection]':[bar],'[data-sum]':[sum]})[s]||[]}
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},setInterval(){}})
 vm.runInContext(say+source,ctx)
 ctx.syncCollection(root)
 assert.deepEqual(items.map(i=>i.hidden),[false,true])
 assert.equal(elements['[data-count]'].textContent,'1')
 elements['[data-filter]'].value='no matches'
 ctx.syncCollection(root)
 assert.equal(elements['[data-empty]'].hidden,false)
 ctx.selection(root)
 assert.equal(elements['[data-pick-all]'].indeterminate,true)
 assert.equal(elements['[data-selected]'].textContent,'1')
 // Only actions that fit a selected row are offered.
 assert.deepEqual(buttons.map(b=>b.hidden),[false,true])
 assert.equal(bar.hidden,false)
 assert.equal(sum.textContent,'7.5')
})
test('a row that stands in two groups counts once',()=>{
 const boxes=['1:1','2:1','1:1'].map(value=>({checked:true,value,dataset:{runs:'approve',amount:'5'},matches:s=>s==='[data-pick]',closest:s=>s==='[data-collection]'?root:null}))
 const sum={dataset:{}},elements={'[data-selected]':{}},heard=[]
 const root={querySelector:s=>elements[s],querySelectorAll:s=>s==='[data-pick]:not(:disabled)'?boxes:s==='[data-pick]:checked'?boxes.filter(b=>b.checked):s==='[data-sum]'?[sum]:[]}
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener:(name,run)=>name==='change'&&heard.push(run)}
 const ctx=vm.createContext({document,window:{addEventListener(){}},setInterval(){}})
 vm.runInContext(say+source,ctx)
 ctx.selection(root)
 assert.equal(elements['[data-selected]'].textContent,'2')
 assert.equal(sum.textContent,'10')
 // Both boxes of the row go along.
 boxes[2].checked=false
 for(const run of heard)try{run({target:boxes[2]})}catch{}
 assert.deepEqual(boxes.map(b=>b.checked),[false,true,false])
 assert.equal(elements['[data-selected]'].textContent,'1')
})
test('an export of selected rows stays narrow beside a link without an address',()=>{
 const mail={dataset:{},href:''},file={dataset:{exportPicked:'wor_id'},href:'https://erp.example/app/export/works?where=wor_status:eq:Planned'}
 const boxes=[{checked:true,value:'4:1',dataset:{}},{checked:false,value:'5:1',dataset:{}}]
 const links=(list,s)=>s.includes('[href]')?list.filter(l=>l.href):list
 const root={querySelector:()=>null,querySelectorAll:s=>s.startsWith('a[data-rows]')?links([mail],s):s.startsWith('a[data-export-picked]')?links([file],s):s==='[data-pick]:checked'?boxes.filter(b=>b.checked):s==='[data-pick]:not(:disabled)'?boxes:[]}
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},URL,setInterval(){}})
 vm.runInContext(say+source,ctx)
 ctx.selection(root)
 assert.equal(String(file.href),'https://erp.example/app/export/works?where=wor_id%3Aeq%3A4')
 assert.equal(mail.href,'')
})
test('saved views exclude search terms and records, and refresh fails open on missing dependencies',()=>{
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},location:new URL('https://crm.example/opportunities'),URL,URLSearchParams,setInterval(){}})
 vm.runInContext(say+source,ctx)
 assert.equal(ctx.viewURL('/opportunities?mode=board&q=private&token=a#record=deals/25'),'/opportunities?mode=board')
 assert.equal(ctx.viewURL('https://other.example/opportunities'),'')
 const list={dataset:{watch:'accounts opportunities'}}
 assert.equal(ctx.affected(list,'tasks'),false)
 for(const change of ['tasks,accounts','opportunities','*','',undefined])assert.ok(ctx.affected(list,change))
 assert.ok(ctx.affected({dataset:{}},'tasks'))
})
test('mounted home pins the configured view and keeps only view options',()=>{
 const document={currentScript:{dataset:{base:'/desk',home:'/opportunities'}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},location:new URL('https://crm.example/desk/'),URL,URLSearchParams,setInterval(){}})
 vm.runInContext(say+source,ctx)
 assert.equal(ctx.viewURL('/desk/?mode=board&q=secret'),'/desk/opportunities?mode=board')
 assert.equal(ctx.viewURL('/app/accounts'),'')
 assert.equal(ctx.viewURL('/desk/accounts/123'),'')
 assert.equal(ctx.viewURL('/desk/accounts'),'/desk/accounts')
})
test('the command menu reads the record from its address, and keys with a modifier never move the panel',()=>{
 const heard={}
 const document={currentScript:{dataset:{base:'/desk'}},documentElement:{classList:{add(){}}},querySelector:s=>s==='[record] dialog:has([outlet])'?panel:null,querySelectorAll:()=>[],addEventListener:(type,run)=>(heard[type]||=[]).push(run)}
 const panel={open:true,querySelector:()=>null,addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},location:new URL('https://crm.example/desk/orders'),URL,URLSearchParams,setInterval(){}})
 vm.runInContext(say+source,ctx)
 assert.deepEqual({...ctx.recordAt('/desk/orders/12?tab=edit')},{resource:'orders',id:12,href:'/desk/orders/12'})
 for(const other of ['/desk/orders','/desk/orders/0','https://other.example/desk/orders/12','/orders/12/3',undefined])assert.ok(!ctx.recordAt(other))
 let steps=0
 ctx.step=()=>steps++
 const press=keys=>{for(const run of heard.keydown)run({target:{closest:()=>null},preventDefault(){},...keys})}
 press({key:'k',metaKey:true});press({key:'k',ctrlKey:true})
 assert.equal(steps,0)
 press({key:'j'})
 assert.equal(steps,1)
})
test('a company next to the first has services below its own address',()=>{
 for(const [more,want] of [[{own:''},'/harbour/api/inbox'],[{},'/api/inbox']]){
  const document={currentScript:{dataset:{base:'/harbour',...more}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}}
  const ctx=vm.createContext({document,window:{addEventListener(){}},location:new URL('https://crm.example/harbour/orders'),URL,URLSearchParams,setInterval(){}})
  vm.runInContext(say+source,ctx)
  assert.equal(vm.runInContext("service('/api/inbox')",ctx),want)
 }
})
test('one press answers only the questions without an answer',()=>{
 const heard={},box=(name,value,checked)=>({name,value,checked,disabled:false,sent:[],dispatchEvent(e){this.sent.push(e.type)}})
 const boxes=[box('a','Pass',false),box('a','Fail',true),box('b','Pass',false),box('b','Fail',false)]
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,querySelectorAll:()=>[],addEventListener(type,run){(heard[type]??=[]).push(run)}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},setInterval(){},Event:class{constructor(type){this.type=type}}})
 vm.runInContext(say+source,ctx)
 const run=heard.click.find(x=>String(x).includes('data-answers')),form={querySelectorAll:()=>boxes},button={form,dataset:{answers:'Pass'}}
 run({target:{closest:()=>button}})
 assert.deepEqual(boxes.map(x=>x.checked),[false,true,true,false])
 assert.deepEqual(boxes[2].sent,['input','change'])
})

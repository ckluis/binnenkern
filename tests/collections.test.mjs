import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
const source=readFileSync(new URL('../framework/live.js',import.meta.url),'utf8')
test('collection filtering, empty state, and partial selection stay local',()=>{
 const items=[{textContent:'Chiller'},{textContent:'Motor'}]
 const boxes=[{checked:false},{checked:true}]
 const elements={'[data-filter]':{value:'CHILL'},'[data-count]':{},'[data-empty]':{},'[data-pick-all]':{},'[data-selected]':{}}
 const root={querySelector:s=>elements[s],querySelectorAll:s=>s==='[data-item]'?items:boxes}
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},setInterval(){}})
 vm.runInContext(source,ctx)
 ctx.syncCollection(root)
 assert.deepEqual(items.map(i=>i.hidden),[false,true])
 assert.equal(elements['[data-count]'].textContent,'1')
 elements['[data-filter]'].value='no matches'
 ctx.syncCollection(root)
 assert.equal(elements['[data-empty]'].hidden,false)
 ctx.selection(root)
 assert.equal(elements['[data-pick-all]'].indeterminate,true)
 assert.equal(elements['[data-selected]'].textContent,'1')
})
test('saved views exclude search terms and records, and refresh fails open on missing dependencies',()=>{
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},location:new URL('https://crm.example/opportunities'),URL,URLSearchParams,setInterval(){}})
 vm.runInContext(source,ctx)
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
 vm.runInContext(source,ctx)
 assert.equal(ctx.viewURL('/desk/?mode=board&q=secret'),'/desk/opportunities?mode=board')
 assert.equal(ctx.viewURL('/app/accounts'),'')
 assert.equal(ctx.viewURL('/desk/accounts/123'),'')
 assert.equal(ctx.viewURL('/desk/accounts'),'/desk/accounts')
})

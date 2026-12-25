// Changes come back in the order they were made, the last one first.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
function page(){
 const sent=[],said=[],keys=[]
 const document={currentScript:{dataset:{revision:1}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(kind,run){if(kind==='keydown')keys.push(run)}}
 const ctx=vm.createContext({document,said,location:{href:'http://x/deals'},window:{addEventListener(){}},setInterval(){},URLSearchParams,
  fetch:async(url,o)=>{sent.push([url,JSON.parse(o.body)]);return{ok:true,status:200,json:async()=>({failed:[],undo:{route:'deals',rows:JSON.parse(o.body).undo.map(x=>-x)}})}}})
 vm.runInContext(say+readFileSync(new URL('../framework/live.js',import.meta.url),'utf8')+'\nrefresh=async()=>{};notice=(text,undo)=>{said.push(text);if(undo)canUndo(undo)};outcome=x=>said.push(x)',ctx)
 const press=async(more={},target={closest:()=>null})=>{
  let held=false
  const e={key:'z',metaKey:true,target,preventDefault(){held=true},...more}
  for(const run of keys)run(e)
  await new Promise(done=>setTimeout(done,5))
  return held
 }
 return{ctx,sent,said,press,did:n=>vm.runInContext("notice('Saved',wayBack({route:'deals',rows:["+n+']}))',ctx)}
}
const rows=sent=>sent.map(([url,x])=>[url,...x.undo])
test('the key goes back step by step, and with Shift forward again',async()=>{
 const p=page()
 p.did(1);p.did(2)
 assert.equal(await p.press(),true)
 assert.equal(await p.press(),true)
 assert.equal(await p.press(),false)
 assert.deepEqual(rows(p.sent).map(x=>x[1]),[2,1])
 assert.match(rows(p.sent)[0][0],/\/api\/deals\/each$/)
 await p.press({shiftKey:true,key:'Z'})
 assert.deepEqual(rows(p.sent).map(x=>x[1]),[2,1,-1])
 assert.deepEqual(p.said.slice(2),['Undone','Undone','Done again'])
 // What was done again can go back again.
 await p.press()
 assert.equal(rows(p.sent).at(-1)[1],1)
})
test('after a new change there is nothing to do again',async()=>{
 const p=page()
 p.did(1);await p.press();p.did(2)
 assert.equal(await p.press({shiftKey:true}),false)
 assert.equal(p.sent.length,1)
})
test('in a field the key belongs to what is typed',async()=>{
 const p=page()
 p.did(1)
 assert.equal(await p.press({},{closest:s=>s.includes('textarea')?{}:null}),false)
 assert.equal(p.sent.length,0)
})

// Some choices decide what a form asks next, and the server draws that. When the
// connection fails, the form tries again and says so.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
const source=readFileSync(new URL('../framework/live.js',import.meta.url),'utf8')
const part=source.slice(source.indexOf('async function drawn('),source.indexOf('// chosenSince tells'))
function open(answers){
 const waits=[],notices=[];let asked=0
 const ctx=vm.createContext({fetch:async()=>{const x=answers[Math.min(asked++,answers.length-1)];if(x==='lost')throw new TypeError('lost');return x},
  signedOut:x=>!!x.out,refusal:async x=>x.why,notice:x=>notices.push(x),say:x=>x,setTimeout:(done,n)=>{waits.push(n);done()},DOMParser:class{parseFromString(x){return x}}})
 vm.runInContext(part,ctx)
 return{waits,notices,asked:()=>asked,drawn:(last=()=>true)=>ctx.drawn('/x',last)}
}
const good={ok:true,status:200,text:async()=>'page'}
test('one lost request is tried again without a word',async()=>{
 const p=open(['lost',good]);assert.equal(await p.drawn(),'page');assert.deepEqual(p.waits,[1000]);assert.deepEqual(p.notices,[])
})
test('a connection that stays away is told, and tried less often',async()=>{
 const p=open(['lost',{ok:false,status:502},'lost','lost','lost','lost','lost',good]);assert.equal(await p.drawn(),'page')
 assert.deepEqual(p.waits,[1000,2000,4000,8000,16000,30000,30000]);assert.equal(p.notices.length,6);assert.match(p.notices[0],/Trying again/)
})
test('a refusal and a sign-in are told once, and tried again',async()=>{
 for(const x of [{ok:false,status:403,why:'No'},{ok:false,status:500,why:'No'},{ok:true,status:200,out:true,why:'No'}]){
  const p=open([x,x,x,good]);assert.equal(await p.drawn(),'page');assert.deepEqual(p.notices,['No']);assert.equal(p.asked(),4)
 }
})
test('a newer choice ends the older request',async()=>{
 let n=0;const p=open(['lost']);assert.equal(await p.drawn(()=>n++<2),null);assert.deepEqual(p.notices,[]);assert.equal(p.asked(),1)
})

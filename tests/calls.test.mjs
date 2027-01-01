// What a page shows of a call: everybody in a small one, and in a large one
// those who are heard or seen, with a list of all.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
const source=readFileSync(new URL('../framework/call.js',import.meta.url),'utf8')
function page(){
 const ctx=vm.createContext({document:{addEventListener(){}},addEventListener(){},setInterval(){},localStorage:{},window:{},one(){},all:()=>[],Map,Set})
 vm.runInContext(source+';globalThis.parts={call,newPeople,callShown}',ctx)
 return ctx.parts
}
const person=(n,more)=>({seat:'s'+n,name:'P'+n,since:n,me:n===0,...more})
const seats=x=>[...x].map(p=>p.seat)
test('news change only the people they are about',()=>{
 const {call,newPeople}=page()
 call.people=newPeople({people:[person(0),person(1),person(3)]})
 assert.deepEqual(seats(call.people),['s0','s1','s3'])
 call.people=newPeople({people:[person(2),person(3,{mic:true})],gone:['s1']})
 assert.deepEqual(seats(call.people),['s0','s2','s3'])
 assert.equal(call.people[2].mic,true)
 call.people=newPeople({people:[],gone:[]})
 assert.deepEqual(seats(call.people),['s0','s2','s3'])
 // A state without news is whole, as after a lost connection.
 call.people=newPeople({people:[person(7)]})
 assert.deepEqual(seats(call.people),['s7'])
})
test('a large call shows who is heard or seen, and oneself',()=>{
 const {call,callShown}=page()
 call.people=Array.from({length:16},(_,i)=>person(i));call.places={4:{seat:'s5',kind:'sound'}}
 assert.equal(callShown().length,16)
 call.people.push(person(16))
 call.places={4:{seat:'s5',kind:'sound'},5:{seat:'s5',kind:'camera'},6:{seat:'s16',kind:'camera'}}
 assert.deepEqual(seats(callShown()),['s0','s5','s16'])
})
test('a screen stays when the news are about somebody else',async()=>{
 let events
 const line={addTransceiver:()=>({}),setLocalDescription:async()=>{},setRemoteDescription:async()=>{},getTransceivers:()=>[],close(){},localDescription:{sdp:'x'}}
 const ctx=vm.createContext({document:{addEventListener(){}},addEventListener(){},setInterval(){},clearTimeout(){},setTimeout(){},localStorage:{},window:{},one(){},all:()=>[],say:x=>x,Map,Set,encodeURIComponent,service:x=>x,
  RTCPeerConnection:class{constructor(){return line}},EventSource:class{constructor(){events=this}addEventListener(){}close(){}},
  fetch:async()=>({ok:true,json:async()=>({seat:'s0',answer:'y'})})})
 vm.runInContext(source+readFileSync(new URL('../framework/call_record.js',import.meta.url),'utf8')+';globalThis.parts={call,connectCall}',ctx)
 const {call,connectCall}=ctx.parts
 call.box={dataset:{call:'meetings/1'},querySelector(){},querySelectorAll:()=>[]}
 await connectCall()
 let stopped=0
 call.screen={stop(){stopped++}}
 const news=x=>events.onmessage({data:JSON.stringify({places:{},alone:false,tape:null,...x})})
 news({people:[person(0,{screen:true}),person(1)]})
 news({people:[person(1,{mic:true})],gone:[]});news({people:[],gone:[]})
 assert.equal(stopped,0)
 news({people:[person(0)],gone:[]})
 assert.equal(stopped,1)
})

import test from 'node:test'
import assert from 'node:assert/strict'
import vm from 'node:vm'
import {readFileSync} from 'node:fs'
import {say} from './words.mjs'
const source=file=>readFileSync(new URL('../framework/'+file,import.meta.url),'utf8')
test('wireframes require sharing, never read input or text, and stop on policy revocation',async()=>{
 const control={},listeners={},sent=[]
 let consent=false,allowed=true,watch
 const input={closest:key=>key==='input,textarea,select',getBoundingClientRect:()=>({x:60,y:20,width:40,height:20}),
 get value(){throw Error('read input')},get textContent(){throw Error('read text')},matches:()=>false}
 const c={innerWidth:500,innerHeight:300,scrollY:0,performance,confirm:()=>consent,setInterval:fn=>watch=fn,
 document:{currentScript:{dataset:{}},documentElement:{scrollHeight:800},createElement:()=>control,querySelector:()=>({after(){}}),querySelectorAll:()=>[input]},
 window:{addEventListener:(k,f)=>listeners[k]=f},fetch:async(path,opt)=>{
 if(path==='/observe/policy')return {ok:true,json:async()=>({enabled:allowed,live:false})}
 sent.push(JSON.parse(opt.body));return {ok:true}
 }}
 await vm.runInNewContext(say+source('capture.js'),c)
 await control.onclick()
 listeners.focusin({target:input})
 assert.equal(sent.length,0)
 consent=true;await control.onclick()
 listeners.focusin({target:input})
 assert.equal(sent.length,2)
 assert.deepEqual(sent[1],{Kind:'focus',Target:'control',Boxes:[[1,12,7,8,7]],X:12,Y:7,Scroll:0})
 allowed=false;await watch();listeners.click({target:input});assert.equal(sent.length,2)
})
test('live viewer clears its canvas when the next contract check denies playback',async()=>{
 let poll,allowed=true,paints=0,clears=0
 const ctx={fillRect(){paints++},clearRect(){clears++},beginPath(){},arc(){},fill(){},stroke(){}}
 const controls={play:{},seek:{},live:{},caption:{},player:{dataset:{session:'sample'},querySelector:()=>({getContext:()=>ctx})}}
 const env={document:{getElementById:k=>controls[k],addEventListener(){}},window:{addEventListener(){}},location:{pathname:'/app/observe/sessions'},performance,AbortSignal,clearTimeout,setTimeout:()=>0,
 setInterval:(fn,n)=>{if(n===1500)poll=fn},fetch:async url=>({ok:url.startsWith('/app/observe/frames?'),json:async()=>allowed?[{At:new Date().toISOString(),RemainingMS:5000,Frame:{Kind:'click',Target:'button',X:25,Y:25,Scroll:5,Boxes:[[2,0,0,20,40]]}}]:[]})}
 vm.runInNewContext(say+source('replay.js'),env)
 await new Promise(resolve=>setImmediate(resolve))
 assert.ok(paints>0)
 controls.live.onclick()
 await new Promise(resolve=>setImmediate(resolve))
 allowed=false;await poll()
 assert.ok(clears>0)
 assert.equal(controls.caption.textContent,'No viewable interactions')
})

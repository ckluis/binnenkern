import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/keys.js',import.meta.url),'utf8')
const reply=data=>({ok:true,json:async()=>data})
const plain=x=>JSON.parse(JSON.stringify(x))
function page(extra={}){
 const sent=[],said=[],document={addEventListener(){},querySelector:()=>null,querySelectorAll:()=>[]}
 const ctx=vm.createContext({document,window:{addEventListener(){}},URLSearchParams,setTimeout,clearTimeout,busy:false,stack:[],dialog:null,place:{row:null},
  one:()=>null,all:()=>[],on(){},picked:root=>root.chosen,service:x=>x,refresh:async()=>{},refusal:async()=>'refused',notice:(text,undo)=>said.push({text,undo}),outcome:run=>said.push({run}),wayBack:()=>undefined,
  fetch:async(url,options)=>{sent.push({url,body:options.body,headers:options.headers});return ctx.answer(url,options)},...extra})
 vm.runInContext(say+source,ctx)
 return{ctx,sent,said}
}
const row=(id,box,root)=>({isConnected:true,dataset:{key:'tasks/'+id},closest:s=>s==='[data-collection]'?root:box})
test('a letter is about the ticked rows, or the row the keys are on',()=>{
 const box={dataset:{keys:'{"route":"tasks","keys":{"s":"tsk_state"}}'}},root={chosen:[]},{ctx}=page()
 assert.deepEqual(plain(ctx.subjects(row(7,box,root)).ids),[7])
 root.chosen=[{value:'3:1'},{value:'9:4'}]
 assert.deepEqual(plain(ctx.subjects(row(7,box,root)).ids),[3,9])
 // A list without letters answers to none.
 assert.equal(ctx.subjects(row(7,{dataset:{keys:'no'}},{chosen:[]})),null)
})
test('the server says how to take a change of several rows back',async()=>{
 const {ctx,sent,said}=page()
 const rows=[{id:3,version:1},{id:9,version:4}],undo={route:'tasks',rows:[{id:3}]}
 ctx.wayBack=x=>x&&['back',x]
 ctx.answer=()=>reply({done:rows.map(x=>({id:x.id})),failed:[],undo})
 await ctx.putInto('tasks','tsk_state',rows,6,'Moved',{tsk_day:'2027-01-05'})
 assert.deepEqual(JSON.parse(sent[0].body),{rows:[{id:3,version:1},{id:9,version:4}],values:{tsk_state:6,tsk_day:'2027-01-05'}})
 assert.equal(sent[0].headers['X-Undo'],'yes')
 assert.equal(said[0].text,'Moved · 2 records')
 assert.deepEqual(plain(said[0].undo),['back',undo])
})
test('a row that could not change says why, and offers no undo',async()=>{
 const {ctx,said}=page()
 ctx.answer=()=>reply({done:[],failed:[{id:3,reason:'Somebody changed it'}]})
 await ctx.putInto('tasks','tsk_state',[{id:3,version:1}],6,'Moved')
 assert.equal(said[0].text,'Somebody changed it')
 assert.equal(said[0].undo,undefined)
 assert.equal(ctx.busy,false)
})

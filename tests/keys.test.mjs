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
  one:()=>null,all:()=>[],on(){},picked:root=>root.chosen,service:x=>x,refresh:async()=>{},refusal:async()=>'refused',notice:(text,undo)=>said.push({text,undo}),outcome:run=>said.push({run}),
  fetch:async(url,options)=>{sent.push({url,body:options.body});return ctx.answer(url,options)},...extra})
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
test('undo gives every row back what it had, in the version it has now',async()=>{
 const {ctx,sent,said}=page()
 const rows=[{id:3,version:1,was:4,in:'tsk_state'},{id:9,version:4,was:null,in:'tsk_state'},{id:11,version:2,was:4,in:'tsk_state'}]
 ctx.answer=()=>reply({done:rows.map(x=>({id:x.id})),failed:[]})
 await ctx.putInto('tasks','tsk_state',rows,6,'Moved')
 assert.deepEqual(JSON.parse(sent[0].body),{rows:[{id:3,version:1},{id:9,version:4},{id:11,version:2}],values:{tsk_state:6}})
 assert.equal(said[0].text,'Moved · 3 records')
 sent.length=0
 ctx.answer=url=>url==='/query/choices'?reply({rows:rows.map(x=>({id:x.id,version:x.version+1}))}):reply({done:[],failed:[]})
 await said[0].undo()
 const back=sent.filter(x=>x.url.endsWith('/each')).map(x=>JSON.parse(x.body))
 assert.deepEqual(back,[{rows:[{id:3,version:2},{id:11,version:3}],values:{tsk_state:4}},{rows:[{id:9,version:5}],values:{tsk_state:null}}])
})
test('a row that could not change says why, and offers no undo',async()=>{
 const {ctx,said}=page()
 ctx.answer=()=>reply({done:[],failed:[{id:3,reason:'Somebody changed it'}]})
 await ctx.putInto('tasks','tsk_state',[{id:3,version:1}],6,'Moved')
 assert.equal(said[0].text,'Somebody changed it')
 assert.equal(said[0].undo,undefined)
 assert.equal(ctx.busy,false)
})

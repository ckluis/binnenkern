import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/live.js',import.meta.url),'utf8')
function page(found={}){
 const heard={}
 const document={currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:s=>found[s]?.[0]??null,querySelectorAll:s=>found[s]??[],addEventListener:(type,run)=>(heard[type]||=[]).push(run)}
 const ctx=vm.createContext({document,window:{addEventListener(){}},location:new URL('https://crm.example/talks'),URL,URLSearchParams,setInterval(){}})
 vm.runInContext(say+source,ctx)
 return{ctx,press:(key,more)=>{for(const run of heard.keydown)run({key,target:{closest:()=>null},preventDefault(){},...more})}}
}
const button=(key,run,more={})=>({dataset:{press:key},offsetParent:{},closest:()=>null,matches:()=>false,click:run,...more})
test('a page has letters of its own, and only for what is in sight',()=>{
 const done=[]
 const {press}=page({'[data-press]':[button('e',()=>done.push('hidden'),{offsetParent:null}),button('e',()=>done.push('off'),{disabled:true}),button('e',()=>done.push('inside'),{closest:()=>({})}),button('e',()=>done.push('done')),button('r',()=>{},{matches:()=>true,focus:()=>done.push('answer')})]})
 press('e');press('r')
 press('e',{metaKey:true})
 press('e',{target:{closest:()=>({})}})
 assert.deepEqual(done,['done','answer'])
})
test('taking a step back names the same records again',()=>{
 const {ctx}=page()
 const body=new URLSearchParams('do=done&rows=3&rows=9&id=4&until=tomorrow')
 const back=ctx.undoing('/api/mailbox',body,'do=open')
 const again=new URLSearchParams(back.body)
 assert.equal(back.url,'/api/mailbox')
 assert.equal(again.get('do'),'open')
 assert.deepEqual(again.getAll('rows'),['3','9'])
 assert.equal(again.get('id'),'4')
})

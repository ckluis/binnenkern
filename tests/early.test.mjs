// Somebody types a message and presses Enter before the scripts of the page are
// there. It is sent once they are, and only once.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
const read=x=>readFileSync(new URL('../framework/'+x,import.meta.url),'utf8')
function open({phone=false}={}){
 const heard={},sent=[]
 const form={dataset:{},setAttribute(k){this.dataset[k]=''},requestSubmit(){sent.push(area.value)},querySelector:()=>null,querySelectorAll:()=>[]}
 const area={value:'',form,isConnected:true,selectionStart:0,selectionEnd:0,matches:q=>q==='textarea[data-enter]',setRangeText(v){this.value+=v}}
 const document={addEventListener:(k,f)=>(heard[k]||=[]).push(f),querySelector:()=>null,querySelectorAll:()=>[],createElement:()=>({}),removeEventListener(){}}
 const ctx=vm.createContext({document,Event:class{constructor(type,o){Object.assign(this,{type,...o})}},matchMedia:()=>({matches:phone}),location:{hash:''},one:()=>null,all:()=>[],chosen:()=>[],say:x=>x,window:{addEventListener(){}}})
 const tell=(kind,more)=>{const e={target:area,defaultPrevented:false,preventDefault(){this.defaultPrevented=true},...more};for(const f of heard[kind]||[])f(e);return e}
 vm.runInContext(read('early.js'),ctx)
 return{area,form,sent,heard,tell,enter:more=>tell('keydown',{key:'Enter',...more}),ready(){vm.runInContext(read('talk.js').split('// Typing @')[0],ctx);tell('DOMContentLoaded')}}
}
test('a message sent early goes when the page is ready, once',()=>{
 const p=open();p.area.value='Which orders wait?';p.tell('input')
 assert.equal('data-dirty' in p.form.dataset,true)
 assert.equal(p.enter().defaultPrevented,true);p.enter();assert.deepEqual(p.sent,[])
 p.ready();assert.deepEqual(p.sent,['Which orders wait?'])
 p.enter();assert.equal(p.sent.length,2)
})
test('whoever goes on typing sends it themselves',()=>{
 const p=open();p.area.value='First';p.enter();p.tell('beforeinput');assert.equal(p.area.value,'First\n')
 p.ready();assert.deepEqual(p.sent,[])
})
test('a new line, an empty field and a phone send nothing',()=>{
 let p=open();p.area.value='x';assert.equal(p.enter({shiftKey:true}).defaultPrevented,false);p.ready();assert.deepEqual(p.sent,[])
 p=open();p.enter();p.ready();assert.deepEqual(p.sent,[])
 p=open({phone:true});p.area.value='x';assert.equal(p.enter().defaultPrevented,false);p.ready();assert.deepEqual(p.sent,[])
})
test('a choice made early is heard once the page is ready, once',()=>{
 const p=open(),told=[],box=(more={})=>({form:p.form,isConnected:true,matches:q=>/data-rule-part/.test(q),dispatchEvent(e){told.push(e.type)},...more})
 const kept=box(),gone=box({isConnected:false}),typed=box({matches:()=>false})
 for(const target of [kept,kept,gone,typed])p.tell('input',{target})
 assert.deepEqual(told,[]);p.ready();assert.deepEqual(told,['input','change'])
 p.tell('input',{target:kept});p.tell('DOMContentLoaded');assert.deepEqual(told,['input','change'])
})
test('saving a rule early waits for the scripts, once',()=>{
 const p=open(),sent=[],rule=(more={})=>({isConnected:true,matches:q=>/data-rule/.test(q),requestSubmit(b){sent.push(b)},...more}),button={isConnected:true,busy:false,setAttribute(){this.busy=true},removeAttribute(){this.busy=false}}
 assert.equal(p.tell('submit',{target:rule(),submitter:button}).defaultPrevented,true)
 assert.equal(p.tell('submit',{target:rule({matches:()=>false}),submitter:button}).defaultPrevented,false)
 p.ready();assert.deepEqual(sent,[button]);p.tell('DOMContentLoaded');assert.equal(sent.length,1)
 assert.equal(p.tell('submit',{target:rule(),submitter:button}).defaultPrevented,false)
})
test('a change after an early save takes the save back',()=>{
 const p=open(),sent=[],button={isConnected:true,busy:false,setAttribute(){this.busy=true},removeAttribute(){this.busy=false}}
 const rule={isConnected:true,matches:q=>/data-rule/.test(q),setAttribute(){},requestSubmit(b){sent.push(b)}}
 p.tell('submit',{target:rule,submitter:button});assert.equal(button.busy,true)
 p.tell('input',{target:{form:rule,matches:()=>false}});assert.equal(button.busy,false);p.ready();assert.deepEqual(sent,[])
})

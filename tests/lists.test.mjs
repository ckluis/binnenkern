import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/lists.js',import.meta.url),'utf8')
// A small page with one table of three columns.
function page(stored={},attached=[],direction='ltr'){
 const on={},store=new Map(Object.entries(stored)),sheets=[]
 const table={dataset:{widths:'orders'}},names=[undefined,'sor_name','sor_total']
 const heads=names.map((name,i)=>{
  const head={dataset:name?{name}:{},textContent:'Column '+i,width:100+i,edge:null,getBoundingClientRect:()=>({width:head.width}),append:x=>{head.edge=x;x.head=head},closest:()=>table}
  return head
 })
 table.tHead={rows:[{cells:heads}]}
 const element=()=>{const x={dataset:{},set:{},setAttribute(k,v){x.set[k]=v},setPointerCapture(){},toggleAttribute(k,v){x.set[k]=v},removeAttribute(k){delete x.set[k]},closest:s=>s==='[data-edge]'?x:s==='th'?x.head:null};return x}
 class CSSStyleSheet{constructor(){sheets.push(this)}replaceSync(text){this.rules=text}}
 const box={inputs:[{value:''},{value:''}],joins:false,toggleAttribute(k,v){this.joins=v}}
 const document={adoptedStyleSheets:[],documentElement:{},addEventListener:(name,run)=>(on[name]??=[]).push(run),createElement:element,getElementById:()=>box}
 const ctx=vm.createContext({document,CSS:{escape:x=>x},CSSStyleSheet,MutationObserver:class{observe(){}},getComputedStyle:()=>({direction}),
  localStorage:{getItem:k=>store.get(k)??null,setItem:(k,v)=>store.set(k,v),removeItem:k=>store.delete(k)},
  one:(s,root)=>root===box?box.inputs[0]:root?.edge,all:(s,root)=>root===box?box.inputs:[table]})
 vm.runInContext(say+source,ctx)
 const send=(name,event)=>{const e={button:0,pointerId:1,stopped:false,preventDefault(){},stopPropagation(){this.stopped=true},type:name,...event};for(const run of on[name])run(e);return e}
 return{heads,store,sheet:sheets[0],send,box}
}
const kept=x=>x.store.has('bk-widths:orders')?JSON.parse(x.store.get('bk-widths:orders')):null
test('a column gets the width it is dragged to, and keeps it',()=>{
 const x=page(),edge=x.heads[1].edge
 assert.equal(x.heads[0].edge,null)
 x.send('pointerdown',{target:edge,clientX:200})
 x.send('pointermove',{clientX:260})
 assert.match(x.sheet.rules,/nth-child\(2\)\{.*width:161px/)
 assert.equal(kept(x),null)
 x.send('pointerup',{clientX:260})
 assert.deepEqual(kept(x),{sor_name:161})
 const later=page(Object.fromEntries(x.store))
 assert.match(later.sheet.rules,/nth-child\(2\)\{.*width:161px/)
 assert.doesNotMatch(later.sheet.rules,/nth-child\(3\)/)
 later.send('dblclick',{target:later.heads[1].edge})
 assert.equal(kept(later),null)
 assert.equal(later.sheet.rules,'')
})
test('a drag that is broken off changes nothing, and a width has limits',()=>{
 const x=page(),edge=x.heads[2].edge
 x.send('pointerdown',{target:edge,clientX:200});x.send('pointermove',{clientX:400});x.send('pointercancel',{})
 assert.equal(kept(x),null)
 assert.equal(x.sheet.rules,'')
 x.send('pointerdown',{target:edge,clientX:200});x.send('pointermove',{clientX:-900});x.send('pointerup',{})
 assert.deepEqual(kept(x),{sor_total:60})
})
test('the arrow keys change a width, and a click on the edge does not sort',()=>{
 const x=page(),edge=x.heads[1].edge
 x.send('keydown',{target:edge,key:'ArrowRight',shiftKey:true})
 assert.deepEqual(kept(x),{sor_name:151})
 x.send('keydown',{target:edge,key:'ArrowLeft'})
 assert.deepEqual(kept(x),{sor_name:91})
 assert.equal(x.send('click',{target:edge}).stopped,true)
 x.send('keydown',{target:edge,key:'Escape'})
 assert.equal(kept(x),null)
})
test('what was kept wrong does not break the page',()=>{
 for(const bad of['no','7','null','{"sor_name":"wide"}'])assert.equal(page({'bk-widths:orders':bad}).sheet.rules??'','')
})
test('a filter opens beside the one it belongs to, or on its own',()=>{
 const x=page(),button=either=>({closest:s=>s==='[data-edge]'?null:({dataset:either===undefined?{}:{either},getAttribute:()=>'list-filter',hasAttribute:()=>either!==undefined})})
 x.send('click',{target:button('2')})
 assert.deepEqual([x.box.joins,...x.box.inputs.map(i=>i.value)],[true,'2','2'])
 x.send('click',{target:button()})
 assert.deepEqual([x.box.joins,...x.box.inputs.map(i=>i.value)],[false,'',''])
})
test('from right to left a column grows to the left',()=>{
 const x=page({},[],'rtl'),edge=x.heads[1].edge
 x.send('pointerdown',{target:edge,clientX:200});x.send('pointermove',{clientX:140});x.send('pointerup',{})
 assert.deepEqual(kept(x),{sor_name:161})
 const y=page({},[],'rtl')
 y.send('keydown',{target:y.heads[1].edge,key:'ArrowLeft',shiftKey:true})
 assert.deepEqual(kept(y),{sor_name:151})
})

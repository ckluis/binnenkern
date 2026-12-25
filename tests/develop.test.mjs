// Run the script of the dev command against a minimal page.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/develop.js',import.meta.url),'utf8')
const was={pages:'a',styles:'a',others:'a'}
function open(){
 const on={},links=[],log=[],boxes=[]
 const link=href=>({href,cloneNode(){return link(this.href)},after(next){links.push(next)},remove(){links.splice(links.indexOf(this),1)}})
 links.push(link('http://localhost/static/site.css'),link('http://localhost/commands.css'))
 const state={files:{...was},page:{ok:true,text:async()=>''},dirty:null}
 let look
 const document={
  currentScript:{src:'http://localhost/develop.js',dataset:{files:JSON.stringify(was)}},hidden:false,
  body:{append(box){box.parentNode=this;boxes.push(box)}},
  addEventListener:(name,fn)=>on[name]=fn,
  createElement:()=>({dataset:{},style:{},setAttribute(){},remove(){boxes.splice(boxes.indexOf(this),1)}}),
  querySelector:q=>q==='[data-develop]'?boxes[0]??null:q.startsWith('[data-dirty]')?state.dirty:null,
  querySelectorAll:q=>q.startsWith('link')?[...links]:[]
 }
 const drafts=new Map()
 vm.runInNewContext(say+source,{document,URL,Date,JSON,busy:false,drag:undefined,drafts,
  location:{href:'http://localhost/app/x',origin:'http://localhost',reload:()=>log.push('reload')},
  sessionStorage:{getItem:()=>null,setItem(){},removeItem(){}},
  setInterval:fn=>look=fn,
  fetch:async url=>url.endsWith('?files')?{ok:true,json:async()=>({...state.files})}:state.page})
 return {on,links,log,boxes,state,drafts,look:()=>look()}
}
test('a saved style is swapped in place, also while somebody writes',async()=>{
 const p=open()
 p.state.dirty={}
 await p.look();assert.equal(p.links.length,2)
 p.state.files.styles='b'
 await p.look()
 assert.equal(p.links.length,3)
 const next=p.links.at(-1)
 assert.match(next.href,/\/static\/site\.css\?saved=/)
 next.onload();assert.equal(p.links.length,2)
 await p.look();assert.equal(p.links.length,2)
 assert.deepEqual(p.log,[])
})
test('a saved page waits until nothing would be lost',async()=>{
 const input={value:'Half a sen',defaultValue:'',isConnected:true,matches:()=>false}
 for(const [begin,end] of [
  [p=>p.state.dirty={},p=>p.state.dirty=null],
  [p=>p.drafts.set('x',1),p=>p.drafts.clear()],
  [p=>p.on.input({target:input}),()=>input.value='']
 ]){
  const p=open()
  begin(p);p.state.files.pages='b'
  await p.look();await p.look()
  assert.deepEqual(p.log,[]);assert.equal(p.boxes.length,1)
  end(p);await p.look()
  assert.deepEqual(p.log,['reload'])
 }
})
test('a page that stopped working is not opened',async()=>{
 const p=open()
 p.state.files.pages='b';p.state.page={ok:false,text:async()=>'unexpected "}"'}
 await p.look()
 assert.deepEqual(p.log,[]);assert.match(p.boxes[0].textContent,/unexpected/)
 p.state.files.pages='c';p.state.page={ok:true}
 await p.look();assert.deepEqual(p.log,['reload'])
})

import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/live.js',import.meta.url),'utf8')
// Buttons in sight and under More, for a record with these buttons. A star makes
// one the next step, a plus one of several, and a minus one that is rare.
function gathered(keep,...names){
 const button=text=>({localName:'button',hidden:false,name:text.replace(/[*+-]$/,''),getAttribute:()=>null,setAttribute(){},after(...x){box.children.splice(box.children.indexOf(this)+1,0,...x)},
  matches:s=>s.startsWith('a[href]')||s.includes('.primary')&&text.endsWith('*')||s.includes('[data-step]')&&text.endsWith('+')||s==='[data-rare]'&&text.endsWith('-')})
 const box={dataset:{keep},querySelector:()=>null,append(x){this.children.push(x)}}
 box.children=names.map(button)
 const menu={dataset:{},inner:[],append(...x){for(const y of x)box.children.splice(box.children.indexOf(y),1);this.inner.push(...x)}}
 const document={currentScript:{dataset:{}},documentElement:{dataset:{},classList:{add(){}}},querySelector:()=>null,querySelectorAll:s=>s.startsWith('[data-keep]')?[box]:[],createElement:tag=>tag==='div'?menu:Object.assign(button('More'),{textContent:''}),addEventListener(){}}
 const ctx=vm.createContext({document,window:{addEventListener(){}},setInterval(){}})
 vm.runInContext(say+source,ctx)
 ctx.gather()
 return box.children.filter(x=>x!==menu).map(x=>x.name).join(' ')+' | '+menu.inner.map(x=>x.name).join(' ')
}
test('a record keeps its next step and two other buttons in sight',()=>{
 assert.equal(gathered(2,'Email','Print','Move','Cancel-','Deliver*'),'Email Print More Deliver | Move Cancel')
 assert.equal(gathered(2,'Email','Print-','Edit','Move','Copy'),'Email Edit Move More | Copy Print')
})
test('every step stays in sight, and takes the place of another button',()=>{
 assert.equal(gathered(2,'Email','Print','Move','Log+','Issue*'),'Email More Log Issue | Print Move')
 assert.equal(gathered(2,'Email','Print','Log+','Start+','Finish+','Issue+'),'Log Start Finish Issue More | Email Print')
 assert.equal(gathered(2,'Email','Print','Approve*','Pay*','Take*'),'Approve Pay Take More | Email Print')
})

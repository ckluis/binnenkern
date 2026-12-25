import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const plans=readFileSync(new URL('../framework/plans.js',import.meta.url),'utf8').split('\n').find(x=>x.startsWith('const dayShift'))
const source=plans+'\n'+readFileSync(new URL('../framework/calendar.js',import.meta.url),'utf8')
const plain=x=>JSON.parse(JSON.stringify(x))
function page(extra={}){
 const sent=[],said=[],heard={},document={dir:'ltr',addEventListener:(name,run)=>(heard[name]||=[]).push(run),body:{dataset:{}},querySelector:()=>null}
 const ctx=vm.createContext({document,window:{addEventListener(){}},setTimeout:run=>{ctx.later=run;return 1},clearTimeout(){},setInterval(){},busy:false,drag:null,stack:[],dialog:null,drafts:new Map(),
  one:()=>null,all:()=>[],service:x=>x,refresh:async()=>{},refusal:async()=>'refused',notice:(text,undo)=>said.push({text,undo}),problem:(form,error)=>said.push({text:error.message}),draftKey:()=>'',
  fetch:async(url,options)=>{sent.push({url,body:JSON.parse(options.body)});return{ok:true,json:async()=>({id:1,said:'Moved',undo:{do:'move',id:1,start:'2026-12-21T09:00:00Z'}})}},...extra})
 vm.runInContext(say+source+'\nglobalThis.t={clockText,momentAt,shifted,calendarShift,calendarRule,calendarBody,calendarScope}',ctx)
 return{ctx,sent,said,heard,t:ctx.t}
}
const item=(more={})=>({isConnected:true,dataset:{id:'5',version:'2',was:'',whole:'',key:'5',called:'Plan',date:'2026-12-31',start:'23:30',lastDate:'2027-01-01',end:'00:30',from:'94',long:'2',...more},closest:s=>s==='[data-calendar]'?{dataset:{zone:'Europe/Berlin'}}:null})
test('quarters of an hour become times, also past midnight',()=>{
 const {t}=page()
 assert.equal(t.clockText(37),'09:15')
 assert.equal(t.momentAt('2026-12-31',96),'2027-01-01T00:00')
 assert.equal(t.momentAt('2026-12-31',-1),'2026-12-30T23:45')
 assert.equal(t.shifted('2026-12-31','23:30',4,0),'2027-01-01T00:30')
 // The clock on the wall counts. What it is in UTC is for the server.
 assert.equal(t.shifted('2026-10-24','02:30',0,1),'2026-10-25T02:30')
})
test('a move is one request in the zone of the page, and undo is another',async()=>{
 const {t,sent,said}=page()
 await t.calendarShift(item(),2,1,1)
 assert.deepEqual(plain(sent[0]),{url:'/api/calendar',body:{do:'move',id:5,version:2,start:'2027-01-02T00:00',end:'2027-01-02T01:15',zone:'Europe/Berlin'}})
 await said[0].undo()
 assert.deepEqual(plain(sent[1].body),{do:'move',id:1,start:'2026-12-21T09:00:00Z'})
 assert.equal(said.at(-1).text,'Undone')
})
test('whole days move by days and have no zone',async()=>{
 const {t,sent}=page()
 await t.calendarShift(item({whole:'yes',date:'2026-12-30',lastDate:'2026-12-31'}),3,2,0)
 assert.deepEqual(plain(sent[0].body),{do:'move',id:5,version:2,start:'2027-01-01',end:'2027-01-02'})
})
test('arrows wait until the keys rest, and only with Shift',()=>{
 const {ctx,heard,said}=page(),x=item()
 const press=(key,more={})=>{for(const run of heard.keydown)run({key,shiftKey:true,target:{closest:s=>s.includes('[data-steers]')?x:null},preventDefault(){},...more})}
 press('ArrowDown',{shiftKey:false})
 assert.equal(said.length,0)
 press('ArrowDown');press('ArrowDown');press('ArrowRight');press('ArrowUp',{altKey:true})
 assert.equal(said.at(-1).text,'Plan: 2027-01-02 00:00 to 00:45')
 assert.ok(ctx.later)
})
const form=(values,days=[])=>({matches:()=>true,elements:{namedItem:n=>n in values?{value:values[n]}:null},days,values})
test('the fields of a repeating meeting make one rule',()=>{
 let days=[]
 const {t}=page({all:s=>s.includes('weekday')?days.map(value=>({value})):[]})
 assert.equal(t.calendarRule(form({every:''})),'')
 days=['MO','WE']
 assert.equal(t.calendarRule(form({every:'WEEKLY',interval:'2',ends:'2027-06-30',times:'9'})),'FREQ=WEEKLY;INTERVAL=2;BYDAY=MO,WE;UNTIL=20270630')
 assert.equal(t.calendarRule(form({every:'MONTHLY',interval:'1',monthly:'BYDAY=2TU',times:'5'})),'FREQ=MONTHLY;BYDAY=2TU;COUNT=5')
})
test('a form gives colleagues, contacts and addresses as people',()=>{
 class FormData{
  constructor(f){this.v=f.values}
  has(k){return k in this.v}
  get(k){return [].concat(this.v[k]??null)[0]}
  getAll(k){return k in this.v?[].concat(this.v[k]):[]}
 }
 const {t}=page({FormData,all:s=>s.includes('addresses')?[{type:'text',value:'a@b.example, c@d.example\n'},{type:'checkbox',checked:true,value:'e@f.example'},{type:'checkbox',checked:false,value:'no@g.example'}]:[]})
 const body=plain(t.calendarBody(form({do:'plan',title:'x',date:'2026-12-21',from:'09:00',lastDate:'2026-12-21',until:'10:00',zone:'UTC',people:['2','3'],contacts:'7'})))
 assert.deepEqual(body.people,[2,3,{contact:7},{address:'a@b.example'},{address:'c@d.example'},{address:'e@f.example'}])
 assert.equal(body.start,'2026-12-21T09:00');assert.equal(body.zone,'UTC');assert.equal(body.private,false)
})

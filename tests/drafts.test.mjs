// Run the actual browser adapter with a minimal record panel and form controls.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/live.js',import.meta.url),'utf8')
test('activity and next-step drafts are independent across forms and records',async()=>{
 const events={}
 let forms=[]
 const outlet={querySelectorAll:()=>forms.filter(f=>'dirty' in f.dataset)}
 const dialog={addEventListener(){},querySelector:()=>outlet,open:false}
 const document={
  currentScript:{dataset:{revision:1}},documentElement:{classList:{add(){}}},
  querySelector:q=>q==='[record] dialog:has([outlet])'?dialog:null,
  addEventListener:(name,fn)=>events[name]=fn
 }
 const ctx=vm.createContext({document,window:{addEventListener(){}},setInterval(){},
  FormData:class extends Map{constructor(f){super([[f.control.name,f.control.value],["version",f.version]])}},
  fetch:async()=>({ok:true})})
 vm.runInContext(say+source+'\nrefresh=async()=>{};notice=()=>{}',ctx)
 function form(id,record,name,value=''){
  const control={name,value}
  return {id,getAttribute:n=>n==='id'?id:null,action:'/actions/opportunities/'+record,control,dataset:value?{dirty:''}:{},
    matches:()=>false,querySelectorAll:q=>q.includes('textarea')?[control]:[]}
 }
 function restore(f){ctx.restoreDrafts({querySelectorAll:()=>[f]});return f.control.value}
 const note=(id=100,text='')=>form('activityDraft',id,'_text',text)
 forms=[note(100,'Call finance')]
 ctx.remember()
 forms=[form('nextForm',100,'opp_nextStep','Confirm pricing')]
 ctx.remember()
 assert.equal(restore(note(101)),'')
 const original=note()
 assert.equal(restore(original),'Call finance')
 events.reset({target:original})
 assert.equal(restore(note()),'')
 assert.equal(restore(form('nextForm',100,'opp_nextStep')),'Confirm pricing')
 forms=[note(100,'Updated call')]
 ctx.remember()
 await ctx.submit(forms[0].action,{},forms[0])
 assert.equal(restore(note()),'')
 const outdated=note(100,'Original draft')
 outdated.version='1';forms=[outdated];ctx.remember()
 const latest=note(100)
 const fields=[]
 document.createElement=()=>({dataset:{},append(){},setAttribute(){}})
 latest.querySelectorAll=q=>q==='input[type=hidden]'?[{name:'version',value:'2'}]:[latest.control]
 latest.prepend=el=>fields.push(el)
 assert.equal(restore(latest),'Original draft')
 assert.equal(fields.length,1)
 assert.equal(fields[0].dataset.compare,'')
 // In a form with a field named id, form.id is that field and not the id.
 const action=(record,text)=>{
  const f=form('lose_deal-'+record,0,'opp_lossNote',text)
  f.id={name:'id',value:record};f.action='/api/actions/lose_deal'
  return f
 }
 forms=[action(1,'Too expensive')];ctx.remember()
 assert.equal(restore(action(2)),'')
 assert.equal(restore(action(1)),'Too expensive')
})

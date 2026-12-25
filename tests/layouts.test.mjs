import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const source=readFileSync(new URL('../framework/layouts.js',import.meta.url),'utf8')
// A form with parts, as much of one as the script needs.
function form(...parts){
 const heard={},events=[]
 const box=(checked,disabled=false)=>({checked,disabled,dataset:{}})
 const field=(name,opts={})=>{
  const f={name,dataset:{layoutField:name,label:name},part:null,closest(s){return s==='[data-part]'?this.part:s==='form[data-layout]'?theForm:this},
   get previousElementSibling(){return this.part.fields[this.part.fields.indexOf(this)-1]||null},get nextElementSibling(){return this.part.fields[this.part.fields.indexOf(this)+1]||null},
   leave(){this.part.fields.splice(this.part.fields.indexOf(this),1)},
   before(x){x.leave();this.part.fields.splice(this.part.fields.indexOf(this),0,x);x.part=this.part},
   after(x){x.leave();this.part.fields.splice(this.part.fields.indexOf(this)+1,0,x);x.part=this.part}}
  f.short=Object.assign(box(opts.short??true),{closest:()=>f})
  f.roles=Object.entries(opts.roles||{}).map(([role,on])=>Object.assign(box(on!==false,on===null),{checked:on===true,dataset:{layoutRole:role},closest:()=>f}))
  f.moves=['up','down'].map(way=>({dataset:{layoutMove:way},disabled:false,focus(){theForm.focused=name+' '+way},closest:s=>s.startsWith('[data-layout-move]')?f.moves[way==='up'?0:1]:s==='form[data-layout]'?theForm:f,matches:s=>s==='[data-layout-move]'}))
  return f
 }
 const theForm={dataset:{},elements:{layout:{value:''}},hasAttribute:()=>true}
 const list=parts.map(([name,...fields])=>{
  const p={title:{value:name},fields:[],toggleAttribute(k,on){this.bare=on}}
  p.fields=fields.map(f=>typeof f==='string'?field(f):field(...f));for(const f of p.fields)f.part=p
  p.list={append(x){x.leave();p.fields.push(x);x.part=p},prepend(x){x.leave();p.fields.unshift(x);x.part=p}}
  return p
 })
 const said={textContent:''},every=()=>list.flatMap(p=>p.fields)
 const find=(s,at)=>{
  if(at===theForm)return {'[data-part]':list,'[data-layout-field]':every(),'[data-layout-short]':every().map(f=>f.short),'[data-layout-role]':every().flatMap(f=>f.roles),'[data-layout-move]':every().flatMap(f=>f.moves),'[data-layout-said]':[said]}[s]||[]
  if(at?.fields)return {'[data-part-name]':[at.title],'[data-layout-field]':at.fields,'[data-part-fields]':[at.list]}[s]||[]
  if(at?.moves)return s==='[data-layout-move]'?at.moves:[]
  return []
 }
 vm.runInContext(say+source,vm.createContext({all:find,one:(s,at)=>find(s,at)[0]||null,document:{addEventListener:(kind,f)=>heard[kind]=f},setTimeout(){},clearTimeout(){}}))
 return {press(name,way){const b=every().find(f=>f.name===name).moves[way==='up'?0:1];heard.click({target:b})},touch(){heard.input({target:{closest:()=>theForm}})},
  get layout(){return JSON.parse(theForm.elements.layout.value)},shape(){return list.map(p=>p.title.value+':'+p.fields.map(f=>f.name)).join(' ')},said,form:theForm,list,move:(name,way)=>every().find(f=>f.name===name).moves[way==='up'?0:1]}
}
test('the arrows move a field, also into the next part',()=>{
 const x=form(['','name','city'],['Money','tax'])
 x.press('city','up');assert.equal(x.shape(),':city,name Money:tax')
 assert.equal(x.move('city','up').disabled,true)
 assert.equal(x.form.focused,'city down','the arrow that still works has the focus')
 assert.equal(x.said.textContent,'city: 1 / 2')
 x.press('name','down');assert.equal(x.shape(),':city Money:name,tax')
 assert.equal(x.said.textContent,'name: 1 / 2, Money')
 x.press('city','down');assert.equal(x.shape(),': Money:city,name,tax')
 assert.equal(x.list[0].bare,true)
 assert.deepEqual(x.layout,{parts:[{name:'Money',fields:['city','name','tax']}]},'a part without fields is not kept')
 assert.equal(x.move('tax','down').disabled,true)
})
test('what is not on the short form, and who does not see a field, go along',()=>{
 const x=form(['','name',['city',{short:false}],['tax',{roles:{sales:false,support:true,buyer:null}}]])
 x.touch()
 assert.deepEqual(x.layout,{parts:[{name:'',fields:['name','city','tax']}],short:['name','tax'],away:{sales:['tax']}})
})

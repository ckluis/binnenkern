// Nothing typed is lost, and what is wrong is said in words people know.
import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const read=name=>readFileSync(new URL('../framework/'+name,import.meta.url),'utf8')
const wait=n=>new Promise(done=>setTimeout(done,n))

// A record with a form of its own and a button for an action next to it.
function record(answers,{valid=true,version='8',offered=true}={}){
 const sent=[],notices=[],outcomes=[]
 const names=fields=>({namedItem:n=>fields[n]||null})
 const token={name:'version',value:'7'},id={name:'id',value:'3'}
 const edit={dataset:{record:'',dirty:''},action:'http://x/actions/deals/3',getAttribute:()=>'/actions/deals/3',checkValidity:()=>valid,reportValidity(){this.told=true},querySelector:()=>null,prepend(){},elements:names({}),values:[['opp_amount','90']]}
 const main={querySelectorAll:()=>[edit].filter(f=>'dirty' in f.dataset)}
 const act={dataset:{},action:'http://x/api/actions/win',getAttribute:()=>'/api/actions/win',closest:()=>main,matches:()=>false,querySelector:()=>null,prepend(){},elements:names({id,version:token}),get values(){return [['id','3'],['version',token.value]]}}
 const fresh={getAttribute:()=>'/api/actions/win',elements:names({id,version:{value:version}})}
 const document={currentScript:{dataset:{revision:1}},documentElement:{classList:{add(){}}},querySelector:()=>null,createElement:()=>({dataset:{},setAttribute(){}}),addEventListener(){}}
 const ctx=vm.createContext({document,location:{href:'http://x/deals/3'},window:{addEventListener(){}},setInterval(){},URLSearchParams,
  FormData:class{constructor(f){this.f=f}*[Symbol.iterator](){yield* this.f.values}},
  fetch:async(url,o)=>{sent.push([url,String(o.body)]);const [status,body]=answers.shift();return {ok:status<400,status,text:async()=>body,json:async()=>JSON.parse(body),headers:{get:()=>null}}}})
 vm.runInContext(say+read('live.js')+'\nrefresh=async()=>{};notice=x=>said(x);outcome=x=>done(x);page=async()=>({querySelectorAll:()=>next})',Object.assign(ctx,{said:x=>notices.push(x),done:x=>outcomes.push(x),next:offered?[fresh]:[]}))
 return {edit,act,sent,notices,outcomes,press:()=>ctx.saveFirst(act)}
}
test('an action saves the changes on the record first and uses the new version',async()=>{
 const r=record([[200,'{"opp_id":3,"opp_version":8}'],[200,'{}']])
 await r.press()
 assert.deepEqual(r.sent,[['http://x/actions/deals/3','opp_amount=90'],['http://x/api/actions/win','id=3&version=8']])
 assert.equal('dirty' in r.edit.dataset,false)
})
test('changes that cannot be saved stop the action and stay',async()=>{
 const wrong=record([],{valid:false})
 await wrong.press()
 assert.equal(wrong.edit.told,true)
 assert.deepEqual(wrong.sent,[])
 assert.match(wrong.notices[0],/Nothing is saved yet/)
 const refused=record([[422,'invalid opp_amount: must be a number']])
 await refused.press()
 assert.equal(refused.sent.length,1)
 assert.equal('dirty' in refused.edit.dataset,true)
 assert.deepEqual(refused.notices,['Amount must be a number.'])
})
test('a refused action after a save says that the changes are kept',async()=>{
 const r=record([[200,'{"opp_id":3,"opp_version":8}'],[409,'Not possible while stage is Lost.']])
 await r.press()
 assert.equal(r.outcomes[0].label,'Your changes are saved, but the next step was not done')
 assert.equal(r.outcomes[0].failed[0].reason,'Not possible while stage is Lost.')
})
test('errors name the label of a field',()=>{
 const ctx=vm.createContext({document:{currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}},window:{addEventListener(){}},setInterval(){}})
 vm.runInContext(say+read('live.js'),ctx)
 for(const [text,name,label,want] of [
  ['invalid qul_quantity: must be at least 1 on line 2\n','qul_quantity','Quantity','Quantity on line 2 must be at least 1.'],
  ['invalid qul_quantity','qul_quantity','','Quantity is not valid.'],
  ['invalid qul_quantity on line 1','qul_quantity','','Quantity on line 1 is not valid.'],
  ['invalid quo_acc_fk: cannot be empty','quo_acc_fk','','Acc cannot be empty.'],
  ['quo_name is fixed after creation','quo_name','name','Name is fixed after creation']
 ])assert.equal(ctx.inWords(text,name,label),want)
})
test('a new record starts in the first field that shows and is empty',()=>{
 const ctx=vm.createContext({document:{currentScript:{dataset:{}},documentElement:{classList:{add(){}}},querySelector:()=>null,addEventListener(){}},window:{addEventListener(){}},setInterval(){}})
 vm.runInContext(say+read('live.js')+'\nthis.first=firstEmpty',ctx)
 const field=(name,o={})=>({name,type:'text',value:'',offsetParent:{},matches:s=>s.split(',').includes(o.tag||'input'),...o})
 const at=(...elements)=>ctx.first({elements})?.name
 assert.equal(at(field('key',{type:'hidden'}),field('add',{tag:'button'}),field('off',{disabled:true}),field('away',{offsetParent:null}),field('tick',{type:'checkbox'}),field('customer',{value:'3'}),field('subject'),field('text')),'subject')
 assert.equal(at(field('customer',{value:'3'})),undefined)
})

// Enough of a page to use a field that chooses a record.
class El{
 constructor(name){Object.assign(this,{localName:name,dataset:{},children:[],style:{},on:{},attributes:{},hidden:false,nodeType:1,isConnected:true,text:'',classList:{add(){}}})}
 addEventListener(k,f){(this.on[k]||=[]).push(f)}
 dispatchEvent(e){e.preventDefault||=()=>{};e.stopPropagation||=()=>{};for(const f of this.on[e.type]||[])f(e);return true}
 setAttribute(k,v){this.attributes[k]=v}
 getAttribute(k){return this.attributes[k]??null}
 removeAttribute(k){delete this.attributes[k]}
 append(...x){this.children.push(...x)}
 prepend(...x){this.children.unshift(...x)}
 replaceChildren(...x){this.children=x}
 before(x){this.previous=x}
 contains(){return false}
 scrollIntoView(){}
 select(){}
 focus(){}
 getBoundingClientRect(){return {left:0,right:200,top:10,bottom:40,width:200}}
}
class Select extends El{
 constructor(options){super('select');this.options=options.map(([value,text])=>({value,text}));this.at=0}
 get value(){return this.options[this.at]?.value||''}
 set value(v){this.at=this.options.findIndex(x=>x.value===String(v))}
 get selectedIndex(){return this.at}
 set selectedIndex(n){this.at=n}
 get selectedOptions(){return this.options.slice(this.at,this.at+1)}
}
function picker(options,more={}){
 const select=new Select(options),form=new El('form');select.form=form
 Object.assign(select.dataset,{combo:''},more)
 select.matches=q=>q.startsWith('select')
 const root=new El('html');root.querySelectorAll=()=>[select];root.matches=()=>false
 const changes=[];select.addEventListener('change',()=>changes.push(select.value))
 const ctx=vm.createContext({document:{addEventListener(){},documentElement:root,body:root,activeElement:null,createElement:n=>new El(n)},MutationObserver:class{observe(){}},Event:class{constructor(type){this.type=type}},addEventListener(){},innerHeight:800,innerWidth:1200,setTimeout,clearTimeout,queueMicrotask,send(){},URLSearchParams})
 vm.runInContext(say+read('references.js'),ctx)
 const [input,list]=select.previous.children
 const key=k=>input.dispatchEvent({type:'keydown',key:k})
 const type=async text=>{input.value=text;input.dispatchEvent({type:'input'});await wait(170)}
 const shown=()=>list.children.filter(x=>x.attributes.role==='option').map(x=>x.children[0].textContent)
 return {select,input,list,key,type,shown,changes,leave:()=>input.dispatchEvent({type:'blur'})}
}
const customers=[['','Choose…'],['1','Noord Zuivel'],['2','Café Zuid'],['3','Zuiderpoort']]
test('a record is found by typing and chosen with the keyboard',async()=>{
 const p=picker(customers)
 await p.type('zuid')
 assert.deepEqual(p.shown(),['Zuiderpoort','Café Zuid'])
 p.key('ArrowDown');p.key('Enter')
 assert.equal(p.select.value,'2')
 assert.equal(p.input.value,'Café Zuid')
 assert.deepEqual(p.changes,['2'])
 await p.type('cafe')
 assert.deepEqual(p.shown(),['Café Zuid'])
 p.key('Escape')
 assert.equal(p.input.value,'Café Zuid')
 assert.equal(p.list.hidden,true)
})
test('a half typed name changes nothing, a full name or an empty field does',async()=>{
 const p=picker(customers)
 p.select.value='1'
 assert.equal(p.input.value,'Noord Zuivel')
 await p.type('zui');p.leave()
 assert.deepEqual([p.select.value,p.input.value],['1','Noord Zuivel'])
 await p.type('ZUIDERPOORT');p.leave()
 assert.equal(p.select.value,'3')
 await p.type('');p.leave()
 assert.equal(p.select.value,'')
})
test('only a name that is not there yet can be added',async()=>{
 const p=picker(customers,{add:'accounts',noun:'customer'})
 await p.type('Oost')
 assert.deepEqual(p.shown(),['Add “Oost”'])
 await p.type('café zuid')
 assert.deepEqual(p.shown(),['Café Zuid'])
 const without=picker(customers)
 await without.type('Oost')
 assert.deepEqual(without.shown(),[])
})

// The payment does not open while a piece has no serial number.
test('the till asks for the numbers before the payment',()=>{
 const source=read('entry.js')
 const from=source.indexOf(' function unnumbered(form){'),to=source.indexOf(" document.addEventListener('click'",from)
 const row=(mark,amount,numbers,title)=>{const cells={count:{value:amount},numbers:{value:numbers,focus(){this.focused=true}}};return {dataset:{mark},cells,title:{textContent:title}}}
 const rows=[row('','2','','Cable'),row('Serial','2','S1','Gateway'),row('Batch','2','','Glue')]
 const box={closest:()=>null,hidden:true},form={dataset:{numbered:'numbers',amount:'count',entry:'lines'}}
 const ctx=vm.createContext({table:()=>null,cell:(r,n)=>r.cells[n],all:q=>q==='[data-line]'?rows:[box],one:(q,r)=>r.title,mark(){},beep(){},notice(){}})
 vm.runInContext(say+source.slice(from,to),ctx)
 assert.equal(ctx.askNumber(form),true)
 assert.equal(box.textContent,'Gateway needs 1 more serial number. Scan or type it first.')
 assert.equal(rows[1].cells.numbers.focused,true)
 rows[1].cells.numbers.value='S1, S2, S3';ctx.askNumber(form,true)
 assert.equal(box.textContent,'Gateway has more serial numbers than pieces.')
 rows[1].cells.numbers.value='S1, S2'
 assert.equal(ctx.askNumber(form),false)
 assert.equal('asking' in form.dataset,false)
})

test('a page for a new record starts in its first empty field, unless somebody is busy',()=>{
 const start=(path,{hash='',active,offered=true}={})=>{
  const went=[],field=(name,value,shown=true,type='text')=>({name,value,type,matches:()=>true,offsetParent:shown?{}:null,focus(){went.push(name)}})
  const form={elements:[field('key','',true,'hidden'),field('kind','Usual'),field('away','',false),field('customer',''),field('note','')]}
  const body={},ready=[]
  const document={currentScript:{dataset:{revision:1}},documentElement:{classList:{add(){}}},body,activeElement:active||body,querySelector:q=>q.startsWith('form[data-create')&&offered?form:null,querySelectorAll:()=>[],createElement:()=>({dataset:{},setAttribute(){}}),addEventListener(){}}
  const ctx=vm.createContext({document,location:{href:'http://x'+path,pathname:path,hash},window:{addEventListener(){}},setInterval(){},URLSearchParams})
  vm.runInContext(say+read('live.js')+'\nbegin()',ctx)
  return went
 }
 assert.deepEqual(start('/create'),['customer'])
 assert.deepEqual(start('/channels'),[])
 assert.deepEqual(start('/create',{hash:'#note'}),[])
 assert.deepEqual(start('/create',{active:{}}),[])
 assert.deepEqual(start('/create',{offered:false}),[])
})

// The number of a gift card says what is on it, and that pays what is open.
test('points pay no more than they are worth',()=>{
 const source=read('entry.js'),from=source.indexOf(' function pay(form'),to=source.indexOf('\n }\n',from)+4
 const rows=[],form={dataset:{payments:'payments',tender:'way',paid:'paid'}},total={dataset:{value:'60'}},worth={dataset:{value:'11.2'}}
 const line=()=>{const x={dataset:{},title:{},cells:{way:{value:''},paid:{value:''}}};rows.push(x);return x}
 const ctx=vm.createContext({paying:()=>({}),cell:(r,n)=>r.cells[n],all:q=>q.includes('suggested')?[]:rows,one:(q,at)=>q==='[data-total]'?total:q==='[data-show="worth"]'?worth:at.title,addLine:line,dropLine(){},told(){},round:n=>Math.round(n*100)/100})
 vm.runInContext(say+source.slice(from,to),ctx)
 ctx.pay(form,4,'Points',undefined,undefined,'worth')
 assert.equal(rows[0].cells.paid.value,'11.20')
 ctx.pay(form,1,'Cash')
 assert.equal(rows[1].cells.paid.value,'48.80')
 // Less is still due than the points are worth.
 rows[1].cells.paid.value='55';rows[0].cells.paid.value='0';ctx.pay(form,4,'Points',undefined,undefined,'worth')
 assert.equal(rows.at(-1).cells.paid.value,'5.00')
 // Nothing on it pays nothing, and not everything.
 worth.dataset.value='0';rows[1].cells.paid.value='0';rows[0].cells.paid.value='0';ctx.pay(form,4,'Points',undefined,undefined,'worth')
 assert.equal(rows.at(-1).cells.paid.value,'0.00')
})
test('every gift card at the till pays what is on it',()=>{
 const source=read('entry.js')
 const from=source.indexOf(' function pay(form'),to=source.indexOf(' // ',source.indexOf(' function cards(form'))
 const rows=[],form={dataset:{payments:'payments',tender:'way',paid:'paid',holds:'has'}},total={dataset:{value:'60'}}
 const line=()=>{const x={dataset:{},title:{},cells:{way:{value:''},paid:{value:''},card:{value:''}}};rows.push(x);return x}
 let told=0
 const ctx=vm.createContext({paying:()=>({}),cell:(r,n)=>r.cells[n],all:q=>q.includes('suggested')?[]:rows,one:(q,at)=>q==='[data-total]'?total:at.title,addLine:line,dropLine(){},told(){told++},round:n=>Math.round(n*100)/100})
 vm.runInContext(say+source.slice(from,to),ctx)
 const card=ctx.pay(form,3,'Gift card',undefined,'card')
 assert.equal(card,rows[0].cells.card);assert.equal(rows[0].cells.paid.value,'')
 card.value='A'
 ctx.cards(form,{payments:[{_row:0,has:{input:'25'}}]})
 assert.equal(rows[0].cells.paid.value,'25.00')
 // The next number gets a line of its own and pays the rest.
 ctx.pay(form,3,'Gift card',undefined,'card').value='B'
 const lines={payments:[{_row:0,has:{input:'25'}},{_row:1,has:{input:'80'}}]}
 ctx.cards(form,lines)
 assert.deepEqual(rows.map(x=>x.cells.paid.value),['25.00','35.00'])
 // An amount that somebody typed stays.
 rows[1].cells.paid.value='10';told=0;ctx.cards(form,lines)
 assert.equal(rows[1].cells.paid.value,'10');assert.equal(told,0)
 ctx.pay(form,1,'Cash')
 assert.equal(rows[2].cells.paid.value,'25.00');assert.equal('asks' in rows[2].dataset,false)
})

import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const read=name=>readFileSync(new URL('../framework/'+name,import.meta.url),'utf8')
let n=0
const none=()=>{}
const ctx=vm.createContext({document:{addEventListener:none},window:{addEventListener:none},setInterval:none,textKey:()=>'k'+ ++n})
vm.runInContext(say+read('merge.js')+'\n'+read('canvas.js')+'\nglobalThis.Pieces=CanvasPieces;globalThis.edge=canvasEdge;Object.assign(globalThis,{route:canvasRoute,stroke:canvasStroke,shape:canvasShape,look:canvasLook,mix:canvasMix,View:CanvasView})',ctx)
const piece=(key,more={})=>({key,kind:'note',text:'',color:'yellow',x:0,y:0,w:200,h:120,from:'',to:'',place:1,html:'',by:'Ada',...more})
const news=(items,order=items.map(x=>x.key))=>({items,order,cards:{},at:'1',rev:1,may:true,kinds:['note','line'],colors:['yellow'],limit:100})
const start=(...items)=>{const d=new ctx.Pieces('canvases/1');d.take(news(items));return d}
const plain=x=>JSON.parse(JSON.stringify(x))

test('what others did stays when both change one piece',()=>{
 const d=start(piece('a',{text:'one two'}))
 d.act(()=>d.set('a',{x:80,text:'one two three'}))
 assert.deepEqual(plain(d.steps()),[{key:'a',x:80,text:'one two three',was:'one two'}])
 d.take(news([piece('a',{text:'zero one two',y:40})]))
 const x=d.get('a')
 assert.deepEqual([x.x,x.y,x.text],[80,40,'zero one two three'])
})
test('a piece removed while it is being saved goes from the server too',()=>{
 const d=start()
 const key=d.act(()=>d.add({kind:'note',text:'x'}))
 const sent=d.sent(d.steps())
 d.act(()=>d.remove(key))
 d.take(news([piece(key,{text:'x'})]),sent)
 assert.equal(d.get(key),undefined)
 assert.deepEqual(plain(d.steps()),[{key,do:'remove',was:'x'}])
})
test('taking back leaves what somebody else did since',()=>{
 const d=start(piece('a'),piece('b',{x:300}))
 d.act(()=>d.set('a',{x:50}))
 d.take(news([piece('a',{x:50,color:'blue'})]),new Map())
 d.take(news([piece('b',{x:900})],['a','b']))
 d.undo()
 assert.deepEqual([d.get('a').x,d.get('a').color,d.get('b').x],[0,'blue',900])
})
test('a line goes with its piece, and both come back',()=>{
 const d=start(piece('a'),piece('b',{x:300}),piece('l',{kind:'line',from:'a',to:'b'}))
 d.act(()=>d.remove('a'))
 assert.deepEqual(plain(d.steps()).map(s=>s.key).sort(),['a','l'])
 d.undo()
 assert.deepEqual(plain(d.list().map(x=>x.key).sort()),['a','b','l'])
 assert.equal(d.steps().filter(s=>s.do).length,0)
 d.undo(d.future,d.past)
 assert.deepEqual(plain(d.list().map(x=>x.key)),['b'])
})
test('a line leaves a piece at its edge',()=>{
 assert.deepEqual(plain(ctx.edge({x:0,y:0,w:100,h:100},{x:400,y:0,w:100,h:100})),[104,50])
 assert.deepEqual(plain(ctx.edge({kind:'oval',x:0,y:0,w:100,h:60},{x:0,y:500,w:100,h:60})),[50,64])
})
test('a line has a shape and draws its own arrows',()=>{
 const a={x:0,y:0,w:100,h:100},b={x:400,y:200,w:100,h:100},heads=x=>(x.heads.match(/M/g)||[]).length
 const straight=ctx.route(a,b),bent=ctx.route(a,b,'bent'),curved=ctx.route(a,b,'curved both'),plain_=ctx.route(a,b,'bent plain')
 assert.deepEqual([straight,bent,curved,plain_].map(heads),[1,1,2,0])
 assert.match(straight.d,/^M[\d ]+L[\d ]+$/);assert.equal(plain_.d,'M104 50H250V250H396');assert.match(curved.d,/^M111 50C250 50 250 250 389 250$/)
 // Below each other the line leaves downwards.
 assert.equal(ctx.route(a,{x:50,y:400,w:100,h:100},'bent plain').d,'M50 104V250H100V396')
 // Pieces on the same place still give a line that can be drawn.
 for(const look of ['','bent','curved both'])assert.doesNotMatch(JSON.stringify(ctx.route(a,a,look)),/NaN|Infinity/)
})
test('a stroke keeps its form in few points',()=>{
 const line=ctx.stroke(Array.from({length:200},(_,i)=>[i,i/2]))
 assert.deepEqual(plain(line),{kind:'pen',x:0,y:0,w:199,h:100,path:'0,0 1000,995'})
 const wild=ctx.stroke(Array.from({length:9000},(_,i)=>[(i*7919)%1777,(i*104729)%997]))
 assert.ok(wild.path.split(' ').length<=780&&wild.path.length<8000);assert.match(wild.path,/^\d{1,4},\d{1,4}( \d{1,4},\d{1,4})+$/)
 const dot=ctx.stroke([[-10.4,5.5]]);assert.deepEqual([dot.x,dot.y,dot.w,dot.h],[-11,5,16,16])
 assert.equal(ctx.shape({kind:'pen',w:100,h:50,path:'0,0 500,1000 1000,0'}),'M0 0Q50 50 75 25L100 0');assert.equal(ctx.shape({kind:'pen',w:9,h:9,path:''}),'')
})
test('a look replaces the one of its group, in the order of the server',()=>{
 assert.equal(ctx.look('locked large',['small','large','huge'],'small'),'small locked')
 assert.equal(ctx.look('dashed both',['plain','both'],''),'dashed')
 assert.equal(ctx.look(undefined,['locked'],'locked'),'locked')
})
// A view without a page around it, for what it does to the pieces.
const view=(...items)=>{const v=Object.create(ctx.View.prototype);Object.assign(v,{data:start(...items),chosen:new Set(items.map(x=>x.key)),draw(){},later(){},tell(){},top:{focus(){}}});return v}
const places=v=>plain(v.data.list().map(x=>[x.x,x.y]))
test('pieces come in line, apart, and take along what stands in a frame',()=>{
 const v=view(piece('a'),piece('b',{x:300,y:50}),piece('c',{x:900,y:20}))
 v.arrange('top');assert.deepEqual(places(v),[[0,0],[300,0],[900,0]])
 v.arrange('across');assert.deepEqual(places(v),[[0,0],[450,0],[900,0]])
 v.data.undo();v.data.undo();assert.deepEqual(places(v),[[0,0],[300,50],[900,20]])
 const on=view(piece('a'),piece('b'),piece('c'));on.arrange('down');assert.deepEqual(places(on),[[0,0],[0,144],[0,288]])
 const f=view(piece('f',{kind:'frame',x:100,w:600,h:400}),piece('in',{x:150,y:100}),piece('b',{y:600}));f.chosen=new Set(['f','b'])
 f.arrange('left');assert.deepEqual(places(f),[[0,0],[50,100],[0,600]])
})
test('what is locked stays where it is',()=>{
 const v=view(piece('a',{look:'locked'}),piece('b',{x:300}))
 v.move(8,0);assert.deepEqual(places(v),[[0,0],[308,0]])
 v.erase();assert.deepEqual(plain(v.data.list().map(x=>x.key)),['a'])
 const f=view(piece('f',{kind:'frame',w:900,h:900}),piece('a',{x:10,y:10,look:'locked'}));f.chosen=new Set(['f']);f.move(8,8);assert.deepEqual(places(f),[[8,8],[10,10]])
})
test('a stroke and its look go to the server once, and come back after undo',()=>{
 const d=start();d.act(()=>d.add({kind:'pen',path:'0,0 9,9',look:'large',color:'yellow'}))
 const [s]=plain(d.steps());assert.deepEqual([s.kind,s.path,s.look],['pen','0,0 9,9','large'])
 d.take(news([piece(s.key,{kind:'pen',path:'0,0 9,9',look:'large'})]),d.sent(d.steps()));assert.equal(d.steps().length,0)
 d.act(()=>d.remove(s.key));d.take(news([]));d.undo();assert.equal(plain(d.steps())[0].path,'0,0 9,9')
 // An older server says nothing about looks. Then there is nothing to send.
 const old=start(piece('a'));assert.equal(old.steps().length,0);assert.equal(old.looks,false)
})
test('two people who change different looks of one piece keep both',()=>{
 const d=start(piece('a',{look:'small'}));d.act(()=>d.set('a',{look:'large'}))
 assert.deepEqual(plain(d.steps()),[{key:'a',look:'large',saw:'small'}])
 // The lock of somebody else arrives before this is saved, and stays.
 d.take(news([piece('a',{look:'small locked'})]));assert.equal(d.get('a').look,'large locked');assert.deepEqual(plain(d.steps()),[{key:'a',look:'large locked',saw:'small locked'}])
 d.undo();assert.equal(d.get('a').look,'small locked')
 // What somebody else chose instead is not taken back.
 const e=start(piece('a'));e.act(()=>e.set('a',{look:'large'}));e.take(news([piece('a',{look:'large'})]),e.sent(e.steps()));e.take(news([piece('a',{look:'huge'})]));e.undo();assert.equal(e.get('a').look,'huge')
})
test('a very wide stroke keeps its form',()=>{const s=ctx.stroke([[0,0],[20000,4000]]);assert.deepEqual([s.w,s.h],[10000,2000])})
test('a locked piece keeps its layer, and nothing more fits on a full canvas',()=>{
 const v=view(piece('a',{look:'locked'}),piece('b'));v.layerTo('front');assert.deepEqual(plain(v.data.order),['a','b']);assert.deepEqual(plain(v.data.steps()),[{key:'b',layer:'front'}])
 ctx.notice=()=>{};v.data.most=3;assert.equal(v.full(),false);assert.equal(v.full(2),true);assert.equal(v.lay([piece('x'),piece('y')],0,0).length,0)
})
test('a piece that somebody locked meanwhile goes back to how it was',()=>{
 const d=start(piece('a'),piece('b'));d.act(()=>{d.set('a',{x:500});d.remove('b')});const steps=d.steps(),sent=d.sent(steps)
 d.take({...news([piece('a',{look:'locked'}),piece('b',{look:'locked'})]),locked:['a','b']},sent)
 assert.equal(d.get('a').x,0);assert.equal(d.get('b').look,'locked');assert.equal(d.steps().length,0)
})
test('the keyboard keeps pieces while the view moves',()=>{
 const v=view(piece('a'),piece('b',{x:900}),piece('c',{x:1800})),style={setProperty(){}},said=[]
 Object.assign(ctx,{streaming:null,setTimeout:()=>77,clearTimeout(){},one:()=>null,sessionStorage:{setItem(){}}})
 v.data.may=true;Object.assign(v,{chosen:new Set(),els:new Map(),paths:new Map(),view:{x:0,y:0,z:1},layer:{style},placeBar(){},tell(t){said.push(t)},top:{style,focus(){},getBoundingClientRect:()=>({left:0,top:0,width:600,height:400})}})
 const press=key=>v.key({key,target:{closest:()=>null},preventDefault(){},stopPropagation(){}})
 v.look(0,0,1);press('Tab');assert.deepEqual([...v.chosen],['a'])
 press('x');v.look(-50,0,1);press('Tab');assert.deepEqual([...v.chosen],['a','b'])
 press('Tab');assert.deepEqual([...v.chosen],['a','c'])
 press('x');assert.deepEqual([...v.along],['a','c']);assert.equal(said.length,1+1)
 press('x');assert.deepEqual([...v.along],['a'])
})
test('undo after writing takes back the words, and not what others did meanwhile',()=>{
 const v=view(piece('a',{text:'one'}),piece('b')),was=v.data.get('a');Object.assign(v,{els:new Map(),paths:new Map()})
 v.editing={key:'a',was,field:{remove(){}}};v.data.set('a',{text:'one two'})
 v.data.take(news([piece('a',{text:'one',look:'locked'}),piece('b',{x:300})]));v.finish();v.data.undo()
 assert.deepEqual([v.data.get('a').text,v.data.get('a').look,v.data.get('b').x],['one','locked',300]);assert.equal(v.data.steps().length,0)
 v.editing={key:'a',was:v.data.get('a'),field:{remove(){}}};v.finish();assert.equal(v.data.past.length,0)
})
test('words that somebody else writes in the same piece are not taken back',async()=>{
 const v=view(piece('a',{text:'one'}));Object.assign(v,{ready:true,els:new Map(),paths:new Map(),root:{dataset:{}},tells(){},step(){}})
 Object.assign(ctx,{service:x=>x,fetch:async()=>({ok:true,json:async()=>news([piece('a',{text:'one two'})])})})
 v.editing={key:'a',was:v.data.get('a'),field:{value:'one',selectionStart:3,setSelectionRange(){},remove(){}}}
 await v.sync(true);assert.equal(v.editing.field.value,'one two');v.finish();assert.equal(v.data.past.length,0)
 v.editing={key:'a',was:v.data.get('a'),field:{value:'one two',selectionStart:7,setSelectionRange(){},remove(){}}}
 v.data.set('a',{text:'one two three'});v.editing.field.value='one two three';ctx.fetch=async()=>({ok:true,json:async()=>news([piece('a',{text:'zero one two three'})])})
 await v.sync();v.finish();v.data.undo();assert.equal(v.data.get('a').text,'zero one two')
})

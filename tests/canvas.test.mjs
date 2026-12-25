import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const read=name=>readFileSync(new URL('../framework/'+name,import.meta.url),'utf8')
let n=0
const none=()=>{}
const ctx=vm.createContext({document:{addEventListener:none},window:{addEventListener:none},setInterval:none,textKey:()=>'k'+ ++n})
vm.runInContext(say+read('merge.js')+'\n'+read('canvas.js')+'\nglobalThis.Pieces=CanvasPieces;globalThis.edge=canvasEdge',ctx)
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

import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
import {say} from './words.mjs'
const read=name=>readFileSync(new URL('../framework/'+name,import.meta.url),'utf8')
const ctx=vm.createContext({document:{addEventListener(){}},window:{addEventListener(){}},Text:class{}})
vm.runInContext(say+read('merge.js')+read('tables.js'),ctx)
const cells=leaf=>JSON.parse(vm.runInContext('x=>JSON.stringify(gridCells(readGrid(x)))',ctx)(leaf.text))
const at=(lines,i)=>vm.runInContext('(a,b)=>tableAt(JSON.parse(a),b)',ctx)(JSON.stringify(lines),i)
test('a table comes together in the browser as on the server',()=>{
 const text=x=>x.join('\n').replaceAll('|','\t')
 for(const {Name,Base,Theirs,Mine,Want} of JSON.parse(read('testdata/tables.json')))assert.equal(ctx.mergedAs('table',text(Base),text(Theirs),text(Mine)),text(Want),Name)
})
test('tables come from Markdown and from a spreadsheet',()=>{
 let x=at(['| Part | Price |','|---|---:|','| Sensor \\| cold | 12 |','| Hub<br>large | 80 |','After'],0)
 assert.equal(x.lines,4);assert.equal(x.leaves.length,1)
 assert.deepEqual(cells(x.leaves[0]),[['Part','Price'],['Sensor | cold','12'],['Hub\nlarge','80']])
 assert.match(x.leaves[0].text,/^head\t[a-z]{4}\t[a-z]{4}>\n/)
 x=at(['words','a\tb','c\td','','more'],1)
 assert.equal(x.lines,2);assert.deepEqual(cells(x.leaves[0]),[['a','b'],['c','d']])
 for(const lines of [['one | two','three'],['a\tb'],['this | is | words','and more | words']])assert.equal(at(lines,0),null)
 // A long one becomes several, each with the heading.
 x=at(['| No | Name |','|---|---|',...Array.from({length:700},(_,i)=>`| ${i} | part |`)],0)
 assert.equal(x.leaves.length,3)
 assert.deepEqual([...x.leaves].flatMap(y=>cells(y).slice(1)).map(y=>+y[0]),Array.from({length:700},(_,i)=>i))
 for(const y of x.leaves)assert.deepEqual(cells(y)[0],['No','Name'])
})
test('a file with Markdown or commas becomes paragraphs',()=>{
 const box=vm.createContext({document:{addEventListener(){},querySelectorAll:()=>[]},window:{addEventListener(){}},addEventListener(){},setInterval(){},setTimeout(){},MutationObserver:class{}})
 vm.runInContext(say+read('merge.js')+read('texts.js')+read('tables.js'),box)
 const lines=text=>JSON.parse(vm.runInContext('x=>JSON.stringify(linesOf(x))',box)(text)).map(x=>[x.kind,x.depth,x.checked,x.kind==='table'?0:x.text])
 assert.deepEqual(lines('# A\n\n- one\n    - two\n        1. three\n- four\n\n\\# five\n- [x] six\n\n| a | b |\n|---|---|\n| 1 | 2 |\nseven'),
  [['h1',0,false,'A'],['bullet',0,false,'one'],['bullet',1,false,'two'],['number',2,false,'three'],['bullet',0,false,'four'],['text',0,false,'# five'],['check',0,true,'six'],['table',0,false,0],['text',0,false,'seven']])
 const cells=(text,tabs)=>JSON.parse(vm.runInContext('(x,y)=>JSON.stringify(csvCells(x,y))',box)(text,tabs))
 assert.deepEqual(cells('\ufeffName;City\r\n"Ada; B";"K\nL"\r\n\r\n"say ""hi""";'),[['Name','City'],['Ada; B','K\nL'],['say "hi"','']])
 assert.deepEqual(cells('a,b\tc\nd\te',true),[['a,b','c'],['d','e']])
})

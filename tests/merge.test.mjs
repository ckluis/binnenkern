import test from 'node:test'
import assert from 'node:assert/strict'
import {readFileSync} from 'node:fs'
import vm from 'node:vm'
const read=name=>readFileSync(new URL('../framework/'+name,import.meta.url),'utf8')
test('a paragraph comes together in the browser as on the server',()=>{
 const ctx=vm.createContext({})
 vm.runInContext(read('merge.js'),ctx)
 for(const [base,theirs,mine,want] of JSON.parse(read('testdata/merge.json')))assert.equal(ctx.merged(base,theirs,mine),want)
})

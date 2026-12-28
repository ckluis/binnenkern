import {readFileSync} from 'node:fs'
// The server puts this line before the scripts of a page. It fills in what
// say('{1} of {2}', a, b) shows to people.
const source=readFileSync(new URL('../framework/languages.go',import.meta.url),'utf8')
export const say=source.match(/const sayJS = `([^`]+)`/)[1]+'\n'
  // A test has no layout. One that looks from right to left sets its own.
  +"globalThis.getComputedStyle??=()=>({direction:'ltr'});\n"

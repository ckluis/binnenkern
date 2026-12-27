// The formulas of a document, worked out in the browser as the server does it:
// with exact fractions, and each result rounded once. What the page cannot know
// stays unknown, and so does everything that needs it.
globalThis.workOut=(()=>{
 const gcd=(a,b)=>{if(a<0n)a=-a;while(b)[a,b]=[b,a%b];return a}
 const ratio=(n,d=1n)=>{if(d<0n){n=-n;d=-d}const g=gcd(n,d)||1n;return {n:n/g,d:d/g}}
 // A number is its shortest text, just as on the server.
 function exact(v){
  if(v===true)return ratio(1n)
  if(!v||!Number.isFinite(Number(v)))return ratio(0n)
  const [,sign,whole,part='',power='0']=/^(-?)(\d+)(?:\.(\d+))?(?:e([+-]?\d+))?$/.exec(String(Number(v)))
  const shift=Number(power)-part.length,n=BigInt(sign+whole+part)
  return shift<0?ratio(n,10n**BigInt(-shift)):ratio(n*10n**BigInt(shift))
 }
 const compare=(a,b)=>{const x=a.n*b.d-b.n*a.d;return x<0n?-1:x>0n?1:0}
 const add=(a,b)=>ratio(a.n*b.d+b.n*a.d,a.d*b.d)
 // Half goes away from zero.
 function rounded(v,places){
  const unit=10n**BigInt(places),below=v.n<0n,n=(below?-v.n:v.n)*unit
  let whole=n/v.d
  if(2n*(n%v.d)>=v.d)whole++
  const text=whole.toString().padStart(places+1,'0')
  return Number((below&&whole?'-':'')+(places?text.slice(0,-places)+'.'+text.slice(-places):text))
 }
 const trees=new Map()
 function parse(src){
  if(trees.has(src))return trees.get(src)
  let at=0
  const peek=()=>{while(src[at]===' ')at++;return src[at]}
  const wrong=()=>{throw Error('invalid formula '+src)}
  const take=c=>{if(peek()!==c)wrong();at++}
  const chain=(ops,next)=>{let x=next();while(peek()&&ops.includes(peek())){const op=src[at++];x={op,left:x,right:next()}}return x}
  const sum=()=>chain('+-',()=>chain('*/',term))
  function term(){
   if(peek()==='('){at++;const x=sum();take(')');return x}
   const word=/^[\w.]+/.exec(src.slice(at))?.[0]||wrong()
   at+=word.length
   if(/^\d/.test(word))return {op:'n',value:word}
   if(peek()!=='(')return {op:'f',name:word}
   at++
   if(word==='sum'||word==='highest'){
    const [inner]=src.slice(at).split(')'),[name,view='']=inner.split(',').map(x=>x.trim())
    at+=inner.length+1
    return {op:word,name,view}
   }
   if(word==='up'){const left=sum();take(')');return {op:'up',left}}
   if(word==='min'||word==='max'||word==='ratio'){const left=sum();take(',');const right=sum();take(')');return {op:word,left,right}}
   // given(), is(), same() and by() look at more than numbers.
   at=src.indexOf(')',at)+1
   return {op:'?'}
  }
  const x=sum()
  if(peek())wrong()
  trees.set(src,x)
  return x
 }
 const number=text=>{const [whole,part='']=text.split('.');return ratio(BigInt(whole+part),10n**BigInt(part.length))}
 // The document is {values,lines:{route:[values]}}. The answer has the same
 // shape with every number that is known, and the first problem.
 return (form,doc)=>{
  let problem=''
  const lines={}
  function part(route,given,parent){
   const shape=form.shapes[route],out={...given},done=new Map()
   const known=f=>{
    if(f.unknown)return undefined
    if(done.has(f.name))return done.get(f.name)
    done.set(f.name,undefined)
    let v
    if(!f.formula)v=exact(value(f))
    else{
     const x=work(parse(f.formula))
     if(x!==undefined){
      const n=rounded(x,f.places)
      out[f.name]=n;v=exact(n)
      if(!problem&&(n<f.minimum||n>f.maximum))problem={field:f,value:n,route}
     }
    }
    done.set(f.name,v)
    return v
   }
   const value=f=>{
    let v=given[f.name]
    if((v===undefined||v===null||v==='')&&f.up&&parent)v=parent[f.up]
    if(v===undefined||v===null||v==='')v=f.value
    return out[f.name]=v??null
   }
   function over(x){
    if(x.view)return undefined
    for(const [child,list] of Object.entries(lines)){
     if(!form.shapes[child].some(f=>f.name===x.name))continue
     let all=ratio(0n)
     for(const row of list){
      if(!(x.name in row))return undefined
      const v=exact(row[x.name])
      all=x.op==='sum'?add(all,v):compare(v,all)>0||row===list[0]?v:all
     }
     return all
    }
    // A new document has no other records yet.
    return ratio(0n)
   }
   function work(x){
    if(x.op==='?')return undefined
    if(x.op==='n')return number(x.value)
    if(x.op==='f'){const f=shape.find(f=>f.name===x.name);return f&&known(f)}
    if(x.op==='sum'||x.op==='highest')return over(x)
    const a=work(x.left)
    if(a===undefined)return undefined
    if(x.op==='up')return ratio(a.n>0n?(a.n+a.d-1n)/a.d:a.n/a.d)
    const b=work(x.right)
    if(b===undefined)return undefined
    if(x.op==='+')return add(a,b)
    if(x.op==='-')return add(a,{n:-b.n,d:b.d})
    if(x.op==='*')return ratio(a.n*b.n,a.d*b.d)
    if(x.op==='min')return compare(a,b)<0?a:b
    if(x.op==='max')return compare(a,b)<0?b:a
    if(!b.n)return x.op==='ratio'?ratio(0n):undefined
    return ratio(a.n*b.d,a.d*b.n)
   }
   for(const f of shape)known(f)
   return out
  }
  const own=form.shapes[form.route],parent={...doc.values}
  for(const f of own)if(!f.formula&&!f.unknown&&(parent[f.name]===undefined||parent[f.name]===null||parent[f.name]===''))parent[f.name]=f.value??null
  for(const route in form.shapes)if(route!==form.route)lines[route]=(doc.lines[route]||[]).map(x=>part(route,x,parent))
  const values=part(form.route,doc.values)
  return {values,lines,problem}
 }
})()

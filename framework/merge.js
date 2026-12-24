// The same as merge.go, for the paragraph somebody is writing in.
const wordParts=/[\p{L}\p{N}]+|\s|[^\p{L}\p{N}\s]/gu
const partsOf=text=>text.match(wordParts)||[]
const sameParts=(x,y)=>x.length===y.length&&x.every((v,i)=>v===y[i])
function hunks(old,now){
 let start=0,end=0
 while(start<old.length&&start<now.length&&old[start]===now[start])start++
 while(end<old.length-start&&end<now.length-start&&old[old.length-1-end]===now[now.length-1-end])end++
 const a=old.slice(start,old.length-end),b=now.slice(start,now.length-end)
 if(!a.length&&!b.length)return []
 if(!a.length||!b.length||a.length*b.length>4000000)return [{from:start,to:start+a.length,words:b}]
 const wide=b.length+1,same=new Int32Array((a.length+1)*wide)
 for(let i=a.length-1;i>=0;i--)for(let j=b.length-1;j>=0;j--)same[i*wide+j]=a[i]===b[j]?same[(i+1)*wide+j+1]+1:Math.max(same[(i+1)*wide+j],same[i*wide+j+1])
 const out=[]
 for(let i=0,j=0;i<a.length||j<b.length;){
  if(i<a.length&&j<b.length&&a[i]===b[j]){i++;j++;continue}
  const from=start+i,at=j
  while((i<a.length||j<b.length)&&!(i<a.length&&j<b.length&&a[i]===b[j])){
   if(j===b.length||i<a.length&&same[(i+1)*wide+j]>=same[i*wide+j+1])i++
   else j++
  }
  out.push({from,to:start+i,words:b.slice(at,j)})
 }
 return out
}
function appliedTo(old,changes,from,to){
 const out=[]
 for(const x of changes){out.push(...old.slice(from,x.from),...x.words);from=x.to}
 return [...out,...old.slice(from,to)]
}
function keepBoth(old,x,y){
 const n=old.length
 if(n&&sameParts(x.slice(0,n),old))return [...y,...x.slice(n)]
 if(n&&sameParts(y.slice(0,n),old))return [...x,...y.slice(n)]
 return [...x,...(/[\p{L}\p{N}]$/u.test(x[x.length-1])&&/^[\p{L}\p{N}]/u.test(y[0])?[' ']:[]),...y]
}
function merged(base,theirs,mine){
 if(theirs===base||theirs===mine)return mine
 if(mine===base)return theirs
 const old=partsOf(base),out=[]
 let left=hunks(old,partsOf(theirs)),right=hunks(old,partsOf(mine)),at=0
 while(left.length||right.length){
  const from=Math.min(left[0]?.from??old.length,right[0]?.from??old.length)
  out.push(...old.slice(at,from))
  let to=from,l=0,r=0
  for(let grown=true;grown;){
   grown=false
   while(l<left.length&&(left[l].from<to||left[l].from===from)){to=Math.max(to,left[l].to);l++;grown=true}
   while(r<right.length&&(right[r].from<to||right[r].from===from)){to=Math.max(to,right[r].to);r++;grown=true}
  }
  const x=appliedTo(old,left.slice(0,l),from,to),y=appliedTo(old,right.slice(0,r),from,to)
  out.push(...!l||sameParts(x,y)?y:!r?x:!x.length?right.slice(0,r).flatMap(h=>h.words):!y.length?left.slice(0,l).flatMap(h=>h.words):keepBoth(old.slice(from,to),x,y))
  at=to;left=left.slice(l);right=right.slice(r)
 }
 return out.concat(old.slice(at)).join('')
}

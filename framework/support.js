// The page that support looks at goes away when the access ends, also when
// nobody touches it.
(()=>{
 const own=new URL(document.currentScript.src),here=own.href.replace(/\/support\.js.*$/,''),visit=own.searchParams.get('visit')
 let lost=0
 const away=()=>{document.documentElement.replaceChildren();location.replace(here+'/support/ended')}
 const ask=async()=>{
  try{
   const answer=await fetch(here+'/support/still?visit='+visit,{cache:'no-store',redirect:'error'})
   if(answer.status===204){lost=0;return}
   // Any other answer than yes is no. A server in trouble gets a few tries.
   if(answer.status<500)return away()
  }catch{}
  // Without an answer nobody knows whether it still holds.
  if(++lost>=4)away()
 }
 setInterval(ask,3000)
 addEventListener('pageshow',ask);addEventListener('focus',ask)
 document.addEventListener('visibilitychange',()=>{if(!document.hidden)ask()})
})()

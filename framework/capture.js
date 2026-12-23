// One explicit recording per document. No DOM text, values, key events or URLs.
;(async()=>{
 const base='own' in document.currentScript.dataset?document.querySelector('script[data-base]').dataset.base:''
 let policy={}
 const getPolicy=async()=>{try{const r=await fetch(base+'/observe/policy',{cache:'no-store'});return r.ok&&(policy=await r.json()).enabled}catch{return false}}
 if(!await getPolicy())return
 const control=document.createElement('button')
 control.type='button';control.textContent='Share replay';control.title='Share a wireframe of this page with authorized support staff'
 const anchor=document.querySelector('[data-commands],main h1,main a')
 if(!anchor)return
 anchor.after(control)
 let active=false,last=0,flight=0
 const classify=target=>target?.closest?.('dialog')?'panel':target?.closest?.('button')?'button':target?.closest?.('a')?'link':target?.closest?.('input,textarea,select')?'control':target?.closest?.('nav')?'navigation':target?.closest?.('table,[data-collection]')?'list':'view'
 const scale=(n,total)=>Math.min(100,Math.max(0,Math.round(n*100/Math.max(1,total))))
 const stop=()=>{active=false;control.textContent='Share replay'}
 function capture(kind,event){
  if(!active||flight>2||event?.target===control||document.hidden)return
  const now=performance.now()
  if(kind==='scroll'&&now-last<300)return
  last=now
  const boxes=[]
  for(const el of document.querySelectorAll('main,header,nav,aside,table,[data-region],dialog[open],tr,[data-item],article,button')){
   const {x,y,width,height}=el.getBoundingClientRect()
   if(!width||!height||y>innerHeight||x>innerWidth||x+width<0||y+height<0||el===control)continue
   const type=el.matches('dialog')?5:el.matches('button')?3:el.matches('nav,aside,header')?2:el.matches('tr,article,[data-item]')?4:el.matches('main')?0:1
   boxes.push([type,scale(x,innerWidth),scale(y,innerHeight),scale(width,innerWidth),scale(height,innerHeight)])
   if(boxes.length===32)break
  }
  const rect=event?.target?.getBoundingClientRect?.()
  const frame={Kind:kind,Target:classify(event?.target),Boxes:boxes,X:scale(event?.clientX??rect?.x??0,innerWidth),Y:scale(event?.clientY??rect?.y??0,innerHeight),Scroll:scale(scrollY,document.documentElement.scrollHeight-innerHeight)}
  flight++
  fetch(base+'/observe/capture',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify(frame),keepalive:true}).then(r=>{if(!r.ok)stop()}).catch(stop).finally(()=>flight--)
 }
 control.onclick=async()=>{
  if(active){capture('stop');stop();return}
  if(!await getPolicy()){control.remove();return}
  if(!confirm('Share a wireframe of this page, clicks, focus and scrolling with authorized support staff? No typed text is recorded. Sharing ends when you stop or leave this page. Live viewing: '+(policy.live?'on':'off')+'. Viewable for '+policy.viewSeconds+' seconds. Stored for '+policy.storeSeconds+' seconds.'))return
  active=true;control.textContent='● Stop sharing';capture('start')
 }
 for(const [name,kind] of Object.entries({click:'click',focusin:'focus',scroll:'scroll',resize:'resize',dragstart:'drag',drop:'drop',error:'error',hashchange:'panel'}))window.addEventListener(name,e=>capture(kind,e),{passive:true,capture:true})
 window.addEventListener('pagehide',stop)
 setInterval(async()=>{if(active&&!await getPolicy())stop()},3000)
})()

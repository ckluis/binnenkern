// Playback paints only normalized geometry. No recorded markup or application actions.
(()=>{
 const by=id=>document.getElementById(id), root=by('player'), canvas=root.querySelector('canvas'), ctx=canvas.getContext('2d')
 const play=by('play'),seek=by('seek'),live=by('live'),caption=by('caption')
 let steps=[],i=0,running=false,watch=false,expires,fetching=false,epoch=0
 function reset(msg){
  clearTimeout(expires);steps=[];i=0;running=false;play.textContent='Play';seek.max=seek.value='0'
  ctx.clearRect(0,0,800,440);caption.textContent=msg
 }
 function paint(){
  const step=steps[i]
  if(!step||step.deadline<=performance.now()){reset('No viewable interactions');return}
  const f=step.Frame
  ctx.fillStyle='#151828';ctx.fillRect(0,0,800,440)
  for(const [type,x,y,w,h] of f.Boxes||[]){
   ctx.fillStyle=['#242940','#343a5c','#565e8b','#757ad2','#454f77','#939aea'][type]
   ctx.fillRect(x*8,y*4.4,w*8,h*4.4)
  }
  if(['click','drag','drop','focus'].includes(f.Kind)){
   ctx.beginPath();ctx.arc(f.X*8,f.Y*4.4,9,0,Math.PI*2);ctx.fillStyle='#ff905e';ctx.fill();ctx.strokeStyle='white';ctx.stroke()
  }
  seek.max=String(steps.length-1);seek.value=String(i)
  caption.textContent=(i+1)+' / '+steps.length+' · '+new Date(step.At).toLocaleTimeString()+' · '+f.Kind+' · '+f.Target+' · scroll '+f.Scroll+'%'
  clearTimeout(expires);expires=setTimeout(()=>reset('Playback window elapsed'),Math.max(0,step.deadline-performance.now()))
 }
 async function load(){
  if(fetching||document.hidden)return
  fetching=true
  const before=performance.now(),generation=epoch,at=steps[i]?.At
  try{
   const res=await fetch(location.pathname.replace(/\/observe.*/,'')+'/observe/frames?session='+encodeURIComponent(root.dataset.session)+(watch?'&live=1':''),{cache:'no-store',signal:AbortSignal.timeout(2500)})
   if(!res.ok)throw Error()
   const data=await res.json()
   if(document.hidden||generation!==epoch)return
   steps=data.map(s=>({...s,deadline:before+s.RemainingMS})).filter(s=>s.deadline>performance.now())
   if(!steps.length){reset('No viewable interactions');return}
   i=watch?steps.length-1:Math.max(0,steps.findIndex(s=>s.At===at));paint()
  }catch{reset('Replay unavailable')}finally{fetching=false}
 }
 play.onclick=()=>{watch=false;if(live)live.textContent='Watch live';if(!steps.length)return
  running=!running;if(i===steps.length-1)i=0;play.textContent=running?'Pause':'Play';paint()}
 seek.oninput=()=>{running=watch=false;if(live)live.textContent='Watch live';play.textContent='Play';i=Number(seek.value);paint()}
 if(live)live.onclick=()=>{running=false;play.textContent='Play';watch=!watch;live.textContent=watch?'Stop live':'Watch live';load()}
 setInterval(()=>{if(running&&steps.length){if(i+1<steps.length){i++;paint()}else{running=false;play.textContent='Play'}}},650)
 document.addEventListener('visibilitychange',()=>{epoch++;reset('Paused');if(!document.hidden)load()})
 window.addEventListener('pagehide',()=>{epoch++;reset('Paused')})
 setInterval(load,1500);load()
})()

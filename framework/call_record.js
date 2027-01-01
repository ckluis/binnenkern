// Recording a call. The browser of whoever asked mixes all sound and draws all
// pictures into one, and sends it in pieces to the server while the call goes
// on. The server lets it begin when everybody has said yes.
const taping={now:null,rec:null,ahead:null,asked:false}
function tapeText(t){
 return [t.mine?t.on?say('You are recording this call.'):say('The recording begins when everybody has agreed.'):t.on?say('{1} is recording this call.',t.by):say('{1} wants to record this call.',t.by),
  t.picture?say('Sound, cameras and shared screens are in it.'):say('Only the sound is in it.'),
  t.wide?say('Everybody at the company who can open this meeting or conversation can open the recording.'):say('Only people from the company who are in this call can open the recording.'),
  say('It is deleted after {1} days.',t.days)]
}
function paintTape(){
 const box=call.box,t=call.state==='in'||call.state==='back'?taping.now:taping.ahead
 if(!box)return
 const state=!t?'':t===taping.ahead?'ahead':t.asks?'asks':t.on?'on':'waits'
 box.dataset.tape=state
 for(const x of all('[data-tape-when]',box))x.hidden=!x.dataset.tapeWhen.split(' ').includes(state||'none')
 const [first,...rest]=t?tapeText(t):['']
 for(const [q,text] of [['[data-tape-title]',first],['[data-tape-text]',rest.join(' ')]])for(const x of all(q,box))if(x.textContent!==text)x.textContent=text
 for(const x of all('[data-call-do=record]',box))x.disabled=!canRecord()
}
const tapeKind=picture=>picture?'video/webm;codecs=vp8,opus':'audio/webm;codecs=opus'
const canRecord=()=>!!window.MediaRecorder&&MediaRecorder.isTypeSupported(tapeKind(true))
function tapeIs(t){
 const was=taping.now
 taping.now=t||null
 if(t?.mine&&t.on&&!taping.rec)startTape(t)
 if(!t&&was){
  if(was.on)callSays(say('The recording has stopped.'))
  else if(was.mine&&!taping.ended)callSays(say('Not everybody agreed, so nothing is recorded.'))
  else callSays('')
  stopTape()
 }
 if(t&&!was||t?.on&&!was?.on){taping.ended=false;callSays('')}
}
async function askTape(){
 const box=call.box,wide=one('[data-tape-choice=wide]:checked',box)?.value==='yes',picture=one('[data-tape-choice=picture]',box)?.checked!==false
 if(!canRecord())return callSays(say('This browser cannot record. Use a newer Chrome, Edge or Firefox.'))
 for(const x of all(':popover-open',box))x.hidePopover()
 // The sound of a page needs a click, and this is the one.
 taping.sound?.close();taping.sound=new AudioContext()
 try{await callPost({do:'record',seat:call.seat,wide,picture})}catch(e){callSays(e.message)}
}
function answerTape(yes){
 const t=taping.now
 if(t)callPost({do:'allow',seat:call.seat,allow:t.id,yes}).catch(e=>callSays(e.message))
}
function endTape(){taping.ended=true;callPost({do:'stop',seat:call.seat}).catch(e=>callSays(e.message))}

function startTape(t){
 const sound=taping.sound?.state!=='closed'&&taping.sound||new AudioContext(),mix=sound.createMediaStreamDestination(),nodes=new Map(),shows=new Map()
 taping.sound=null;sound.resume?.().catch(()=>{})
 const r=taping.rec={id:t.id,n:0,wait:[],busy:false,over:false}
 const page=document.createElement('canvas'),pen=page.getContext('2d',{alpha:false});page.width=1280;page.height=720
 const hear=()=>{
  const now=[call.mic,...(call.line?.getTransceivers()||[]).filter(x=>x.receiver.track.kind==='audio'&&x.direction==='recvonly').map(x=>x.receiver.track)].filter(x=>x?.readyState==='live')
  for(const [k,node] of nodes)if(!now.includes(k)){node.disconnect();nodes.delete(k)}
  for(const k of now)if(!nodes.has(k)){const node=sound.createMediaStreamSource(new MediaStream([k]));node.connect(mix);nodes.set(k,node)}
 }
 const picture=(seat,kind)=>{
  const mid=Object.keys(call.places).find(m=>call.places[m].seat===seat&&call.places[m].kind===kind)
  return mid===undefined?null:call.line?.getTransceivers().find(x=>x.mid===mid)?.receiver.track
 }
 const video=track=>{
  if(!track)return null
  let v=shows.get(track)
  if(!v){v=document.createElement('video');v.muted=true;v.playsInline=true;v.srcObject=new MediaStream([track]);v.play().catch(()=>{});shows.set(track,v)}
  v.seen=Date.now()
  return v.videoWidth&&v.readyState>1?v:null
 }
 const tile=(p,track,x,y,w,h,whole)=>{
  pen.save();pen.beginPath();pen.roundRect?pen.roundRect(x,y,w,h,10):pen.rect(x,y,w,h);pen.clip()
  pen.fillStyle='#262a36';pen.fillRect(x,y,w,h)
  const v=video(track)
  if(v){
   const k=(whole?Math.min:Math.max)(w/v.videoWidth,h/v.videoHeight),a=v.videoWidth*k,b=v.videoHeight*k
   pen.drawImage(v,x+(w-a)/2,y+(h-b)/2,a,b)
  }else{
   pen.fillStyle='#dfe3ee';pen.font=`600 ${Math.round(Math.min(w,h)/4)}px system-ui,sans-serif`;pen.textAlign='center';pen.textBaseline='middle'
   pen.fillText(p.name.split(/\s+/).map(z=>[...z][0]).slice(0,2).join('').toUpperCase(),x+w/2,y+h/2)
  }
  pen.font='500 15px system-ui,sans-serif';pen.textAlign='left';pen.textBaseline='middle'
  const text=whole?say('{1} is showing a screen',p.name):p.name,long=Math.min(w-16,pen.measureText(text).width+16)
  pen.fillStyle='#000a';pen.fillRect(x+8,y+h-34,long,26);pen.fillStyle='#fff';pen.fillText(text,x+16,y+h-20,long-16)
  pen.restore()
 }
 const draw=()=>{
  pen.fillStyle='#12141b';pen.fillRect(0,0,1280,720)
  const people=callShown(),shares=call.people.find(p=>p.screen),face=p=>p.me?call.camera:p.camera?picture(p.seat,'camera'):null
  let left=0,wide=1280,columns=Math.ceil(Math.sqrt(people.length))
  if(shares){
   tile(shares,shares.me?call.screen:picture(shares.seat,'screen'),8,8,1024,704,true)
   left=1032;wide=248;columns=1
  }
  const rows=Math.ceil(people.length/columns)||1,w=(wide-8*(columns+1))/columns,h=Math.min((720-8*(rows+1))/rows,shares?160:720)
  people.forEach((p,i)=>tile(p,face(p),left+8+(i%columns)*(w+8),8+Math.floor(i/columns)*(h+8),w,h,false))
  for(const [k,v] of shows)if(Date.now()-v.seen>2000){v.srcObject=null;shows.delete(k)}
 }
 const tracks=[...mix.stream.getAudioTracks()]
 let frame=()=>{}
 if(t.picture){
  if(window.MediaStreamTrackGenerator){
   // This goes on when the page is behind another window.
   const g=new MediaStreamTrackGenerator({kind:'video'}),out=g.writable.getWriter(),began=performance.now()
   let ready=true
   frame=()=>{if(!ready)return;ready=false;const f=new VideoFrame(page,{timestamp:Math.round((performance.now()-began)*1000)});out.write(f).catch(()=>f.close()).finally(()=>{ready=true})}
   r.end=()=>out.close().catch(()=>{});tracks.unshift(g)
  }else tracks.unshift(...page.captureStream(12).getVideoTracks())
 }
 // The clock of the sound keeps going in a page that nobody looks at.
 const quiet=sound.createGain();quiet.gain.value=0;quiet.connect(mix)
 let last=0
 const step=()=>{last=Date.now();try{hear();if(t.picture){draw();frame()}}catch(e){console.error(e)}}
 const beat=()=>{
  if(r.over)return
  step()
  const c=sound.createConstantSource();c.connect(quiet);c.onended=()=>{c.disconnect();beat()};c.start();c.stop(sound.currentTime+1/12)
 }
 beat()
 // A device without a speaker may have no such clock.
 const spare=setInterval(()=>{if(Date.now()-last>300)step()},100)
 r.media=new MediaRecorder(new MediaStream(tracks),{mimeType:tapeKind(t.picture),videoBitsPerSecond:900e3,audioBitsPerSecond:64e3,videoKeyFrameIntervalDuration:4000})
 r.media.ondataavailable=e=>{if(e.data.size){r.wait.push(e.data);sendTape(r)}}
 r.media.onstop=()=>{r.over=true;clearInterval(spare);r.last=true;r.end?.();for(const v of shows.values())v.srcObject=null;sound.close();sendTape(r)}
 r.media.onerror=()=>{callSays(say('The recording has stopped, because this browser cannot go on with it.'));endTape()}
 r.media.start(4000)
}
function stopTape(){
 const r=taping.rec;taping.rec=null
 if(r&&r.media.state!=='inactive')r.media.stop()
}
// Pieces go one after the other. One that does not arrive is sent again.
async function sendTape(r){
 if(r.busy||r.sent)return
 r.busy=true
 for(let tries=0;r.wait.length||r.last&&!r.sent;){
  const last=r.last&&r.wait.length<2,body=r.wait[0]||new Blob([])
  try{
   const a=await fetch(service('/api/recording')+'?of='+encodeURIComponent(r.id)+'&n='+(r.wait.length?r.n:Math.max(0,r.n-1))+(last?'&last':''),{method:'PUT',headers:{'Content-Type':'application/octet-stream'},body})
   if(!a.ok)throw Object.assign(new Error((await a.text()).trim()),{status:a.status})
   if(r.wait.length){r.wait.shift();r.n++}
   if(last)r.sent=true
   tries=0
  }catch(e){
   if(e.status===404||++tries>40){r.wait=[];r.sent=true;if(taping.rec===r){callSays(say('The recording has stopped, because it could not be saved.'));endTape()}break}
   await new Promise(f=>setTimeout(f,Math.min(5000,400*tries)))
  }
 }
 r.busy=false
}

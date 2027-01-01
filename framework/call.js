// Calls. The page brings the look: data-call holds the record, a template
// data-call-tile makes one picture, and buttons with data-call-do act. This
// part connects, and says on the elements what is going on.
//
// The browser sends its microphone, camera and screen over three lines that are
// there from the start, and has places for those of the others. The server says
// whose sound or picture is in which place, so nothing is agreed anew when
// people come and go.
const call={box:null,state:'',seat:'',line:null,events:null,out:[],mic:null,camera:null,screen:null,people:[],places:{},tries:0,again:0,since:0,joined:false}
const callMemory={
 get(){try{return JSON.parse(localStorage.getItem('bk-call'))||{}}catch{return {}}},
 set(x){try{localStorage.setItem('bk-call',JSON.stringify({...this.get(),...x}))}catch{/* Then it asks again next time. */}}
}
function callIs(state,text){
 call.state=state;call.box.dataset.state=state
 for(const x of all('[data-call-when]',call.box))x.hidden=!x.dataset.callWhen.split(' ').includes(state)
 if(text!==undefined)callSays(text)
 paintCall()
}
function callSays(text){
 for(const x of all('[data-call-note]',call.box)){x.textContent=text;x.hidden=!text}
}
// The page of a guest names its own place, because a guest has no sign-in.
const callPlace=()=>(call.box.dataset.callLine||service('/api/call'))+'?about='+encodeURIComponent(call.box.dataset.call)
async function callPost(body){
 const r=await fetch(callPlace(),{method:'POST',headers:{'Content-Type':'application/json',Accept:'application/json'},body:JSON.stringify(body)})
 if(!r.ok)throw Object.assign(new Error((await r.text()).trim()),{status:r.status})
 return r.json()
}
// Why there is no microphone or camera, in words that help.
function deviceTrouble(e,what){
 if(!navigator.mediaDevices)return say('Calls need a secure address that starts with https.')
 if(e.name==='NotAllowedError')return say('Your browser does not allow the {1}. Allow it beside the address of this page, and choose it again.',what)
 if(e.name==='NotFoundError'||e.name==='OverconstrainedError')return say('This device has no {1} that can be used.',what)
 return say('The {1} is not available. Another program may be using it.',what)
}
async function openMic(){
 const id=callMemory.get().micId
 const s=await navigator.mediaDevices.getUserMedia({audio:{echoCancellation:true,noiseSuppression:true,autoGainControl:true,...id&&{deviceId:{ideal:id}}}})
 const track=s.getAudioTracks()[0]
 track.onended=()=>{if(call.mic===track){call.mic=null;callSays(say('The microphone is gone. Choose another one.'));sayCall();paintCall()}}
 return track
}
async function openCamera(){
 const id=callMemory.get().cameraId
 const s=await navigator.mediaDevices.getUserMedia({video:{width:{ideal:1280},height:{ideal:720},frameRate:{ideal:24,max:30},...id&&{deviceId:{ideal:id}}}})
 const track=s.getVideoTracks()[0]
 track.onended=()=>{if(call.camera===track){call.camera=null;callSays(say('The camera is gone.'));fillLines();sayCall();paintCall()}}
 return track
}
const micOn=()=>!!call.mic?.enabled
async function setMic(on){
 if(on&&!call.mic){
  try{call.mic=await openMic();callSays('')}catch(e){callSays(deviceTrouble(e,say('microphone')));return paintCall()}
  listDevices()
 }
 if(call.mic)call.mic.enabled=on
 callMemory.set({mic:on});fillLines();sayCall();paintCall()
}
async function setCamera(on){
 if(on&&!call.camera){
  try{call.camera=await openCamera();callSays('')}catch(e){callSays(deviceTrouble(e,say('camera')));return paintCall()}
  listDevices()
 }
 // Its light goes out as well.
 if(!on){const x=call.camera;call.camera=null;x?.stop()}
 callMemory.set({camera:on});fillLines();sayCall();paintCall()
}
async function setScreen(on){
 if(!on){
  const x=call.screen;call.screen=null;x?.stop();fillLines()
  callPost({do:'say',seat:call.seat,screen:false}).catch(()=>{});return paintCall()
 }
 let track
 try{track=(await navigator.mediaDevices.getDisplayMedia({video:{frameRate:{ideal:10,max:15}},audio:false})).getVideoTracks()[0]}
 catch(e){if(e.name!=='NotAllowedError')callSays(say('This browser cannot show your screen.'));return}
 track.contentHint='detail'
 try{await callPost({do:'say',seat:call.seat,screen:true})}
 catch(e){track.stop();return callSays(e.message)}
 call.screen=track;track.onended=()=>{if(call.screen===track)setScreen(false)}
 fillLines();paintCall()
}
function sayCall(){
 if(call.state==='in')callPost({do:'say',seat:call.seat,mic:micOn(),camera:!!call.camera}).catch(()=>{})
}
// fillLines puts what is on into the lines that send. More people get smaller
// pictures, because every browser receives up to seven of them.
function fillLines(){
 [call.mic,call.camera,call.screen].forEach((track,i)=>{
  const s=call.out[i]?.sender
  if(s&&s.track!==track)s.replaceTrack(track).catch(()=>{})
 })
 const n=call.people.length
 limitLine(1,n<3?[1500e3,1]:n<5?[700e3,2]:[300e3,3],24)
 limitLine(2,[2000e3,1],15)
}
function limitLine(i,[bits,scale],frames){
 const s=call.out[i]?.sender,p=s?.getParameters()
 if(!p?.encodings?.length)return
 const x=p.encodings[0]
 if(x.maxBitrate===bits&&x.scaleResolutionDownBy===scale)return
 Object.assign(x,{maxBitrate:bits,scaleResolutionDownBy:scale,maxFramerate:frames})
 s.setParameters(p).catch(()=>{})
}
function guestName(){return one('[data-call-guest]',call.box)?.value}
async function connectCall(){
 const turn=++call.again
 call.events?.close();call.line?.close()
 // Networks that let only websites through need another way. The browser tries
 // all of them and takes the best.
 const {ways,wait,recorded}=await callPost({do:'ways',seat:call.seat,allow:taping.ahead?.id,name:guestName()})
 if(turn!==call.again)return
 if(recorded)return tellTape(recorded)
 if(wait)return waitCall(turn)
 if(call.state==='waiting'){callIs('joining','');giveCallTime()}
 const line=call.line=new RTCPeerConnection({bundlePolicy:'max-bundle',iceServers:ways})
 call.out=['audio','video','video'].map(kind=>line.addTransceiver(kind,{direction:'sendonly'}))
 const places=+(call.box.dataset.places||15)
 // Everybody is heard, or who spoke last in a large call, and those who spoke
 // last are seen.
 for(let i=0;i<places;i++){line.addTransceiver('audio',{direction:'recvonly'});if(i<7)line.addTransceiver('video',{direction:'recvonly'})}
 line.addTransceiver('video',{direction:'recvonly'})
 line.onconnectionstatechange=()=>{
  if(call.line!==line)return
  if(line.connectionState==='connected'){call.tries=0;call.why='';if(call.state!=='in')callIs('in','')}
  if(line.connectionState==='failed')comeBack()
 }
 fillLines()
 await line.setLocalDescription()
 // The server has one address and waits for us, so our own addresses need not
 // be complete.
 const answer=await callPost({do:'enter',seat:call.seat,offer:line.localDescription.sdp,allow:taping.ahead?.id,mic:micOn(),camera:!!call.camera,name:guestName()})
 if(turn!==call.again){return}
 if(answer.wait){line.close();return waitCall(turn)}
 if(answer.recorded){line.close();return tellTape(answer.recorded)}
 call.seat=answer.seat;taping.ahead=null
 await line.setRemoteDescription({type:'answer',sdp:answer.answer})
 for(const x of all('audio[data-call-sound]',call.box))x.remove()
 for(const x of line.getTransceivers())if(x.receiver.track.kind==='audio'&&x.direction==='recvonly'){
  const a=document.createElement('audio');a.autoplay=true;a.dataset.callSound=x.mid;a.srcObject=new MediaStream([x.receiver.track]);call.box.append(a)
  if(call.speaker&&a.setSinkId)a.setSinkId(call.speaker).catch(()=>{})
 }
 const events=call.events=new EventSource(callPlace()+'&parts&seat='+encodeURIComponent(call.seat))
 events.onmessage=e=>{
  const x=JSON.parse(e.data);call.people=newPeople(x);call.places=x.places
  // A screen that the server does not know any more is not shared.
  if(call.screen&&!call.people.some(p=>p.me&&p.screen)){const s=call.screen;call.screen=null;s.stop()}
  if(call.alone!==x.alone&&call.state==='in')callSays(x.alone?say('Everybody from the company has left. The call ends in a minute, unless they come back.'):'')
  call.alone=x.alone
  tapeIs(x.tape)
  fillLines();paintCall()
 }
 events.addEventListener('over',()=>{endCall('over','')})
 events.onerror=()=>{if(call.events===events&&events.readyState===EventSource.CLOSED)comeBack()}
}
// After the first state only the people come of whom something changed.
function newPeople(x){
 if(!x.gone)return x.people
 const all=new Map(call.people.map(p=>[p.seat,p]))
 for(const seat of x.gone)all.delete(seat)
 for(const p of x.people)all.set(p.seat,p)
 return [...all.values()].sort((a,b)=>a.since-b.since||(a.seat<b.seat?-1:1))
}
// Whoever comes in while a call is recorded reads so first, and joins again.
function tellTape(t){
 clearTimeout(call.wait);call.line?.close();call.events?.close();call.line=call.events=null
 call.seat='';call.people=[];call.places={};call.joined=false;taping.ahead=t;taping.now=null
 callIs('ready','')
}
// A guest comes in as soon as somebody from the company is there.
function waitCall(turn){
 clearTimeout(call.wait)
 if(call.state!=='waiting')callIs('waiting','')
 call.timer=setTimeout(async()=>{
  call.timer=0
  try{await connectCall()}catch(e){
   if(turn+1!==call.again)return
   if(e.status===404||e.status===403)return endCall('over','')
   if(e.status)return endCall('ready',e.message)
   waitCall(call.again)
  }
 },3000)
}
// Sound and pictures take another way than the page, which may be blocked.
function giveCallTime(){
 clearTimeout(call.wait)
 call.wait=setTimeout(()=>{if(call.state==='joining')comeBack()},12000)
}
async function joinCall(){
 if(call.state==='joining'||call.state==='in')return
 const name=one('[data-call-guest]',call.box)
 if(name&&!name.value.trim()){callSays(say('Write your name first.'));return name.focus()}
 call.tries=0;call.why='';call.joined=true;call.since=Date.now();callIs('joining','')
 try{await connectCall()}catch(e){
  call.line?.close();callIs('ready',e.status?e.message:say('The server cannot be reached. Try again in a moment.'))
  return
 }
 if(call.state==='joining')giveCallTime()
}
function comeBack(){
 if(!call.joined||call.state==='back'&&call.timer)return
 if(++call.tries>8)return endCall('lost',call.why||say('The connection is lost. Your network may block calls.'))
 callIs('back',say('The connection is interrupted. Trying again.'))
 call.timer=setTimeout(async()=>{
  call.timer=0
  try{await connectCall();call.why=''}catch(e){
   if(e.status===404||e.status===403)return endCall('over','')
   // Such as a server that has no room at the moment.
   call.why=e.status===422?e.message:''
   return comeBack()
  }
  clearTimeout(call.wait)
  call.wait=setTimeout(()=>{if(call.state==='back')comeBack()},12000)
 },Math.min(8000,500*2**(call.tries-1)))
}
function endCall(state,text){
 const seat=call.seat
 stopTape();taping.now=taping.ahead=null
 clearTimeout(call.timer);clearTimeout(call.wait);call.timer=0
 call.joined=false;call.again++
 call.events?.close();call.line?.close();call.line=call.events=null;call.out=[]
 if(seat)callPost({do:'leave',seat}).catch(()=>{})
 call.seat='';call.people=[];call.places={}
 for(const x of [call.mic,call.camera,call.screen])x?.stop()
 call.mic=call.camera=call.screen=null
 for(const x of all('audio[data-call-sound]',call.box))x.remove()
 callIs(state,text||'')
}
// One tile for each person, and a large one for the screen. A tile stays the
// same element as long as its person is there, so pictures do not blink.
function paintCall(){
 const box=call.box
 if(!box)return
 for(const x of all('[data-call-do=mic]',box))x.setAttribute('aria-pressed',micOn())
 for(const x of all('[data-call-do=camera]',box))x.setAttribute('aria-pressed',!!call.camera)
 const other=call.people.find(p=>p.screen&&!p.me)
 for(const x of all('[data-call-do=screen]',box)){
  x.setAttribute('aria-pressed',!!call.screen);x.disabled=!!other;x.hidden=!navigator.mediaDevices?.getDisplayMedia
  if(other)x.title=say('{1} is showing a screen',other.name);else x.removeAttribute('title')
 }
 for(const x of all('[data-call-self]',box))showTrack(x,call.camera)
 paintTape()
 const tiles=one('[data-call-tiles]',box),model=one('template[data-call-tile]',box)
 if(!tiles||!model)return
 const track=(seat,kind)=>{
  const mid=Object.keys(call.places).find(m=>call.places[m].seat===seat&&call.places[m].kind===kind)
  return mid===undefined?null:call.line?.getTransceivers().find(t=>t.mid===mid)?.receiver.track
 }
 const wanted=[],shown=callShown()
 for(const p of call.people)if(p.screen)wanted.push({key:'screen',p,kind:'screen',track:p.me?null:track(p.seat,'screen')})
 for(const p of shown)wanted.push({key:p.seat,p,kind:'camera',track:p.me?call.camera:track(p.seat,'camera')})
 for(const x of [...tiles.children])if(!wanted.some(w=>w.key===x.dataset.tile))x.remove()
 wanted.forEach((w,i)=>{
  let x=[...tiles.children].find(y=>y.dataset.tile===w.key)
  if(!x){x=model.content.firstElementChild.cloneNode(true);x.dataset.tile=w.key}
  if(tiles.children[i]!==x)tiles.insertBefore(x,tiles.children[i]||null)
  const {p}=w,on=w.kind==='screen'||p.camera
  x.dataset.kind=w.kind;x.dataset.seat=p.seat
  x.toggleAttribute('data-me',p.me);x.toggleAttribute('data-guest',!!p.guest);x.toggleAttribute('data-silent',!p.mic);x.toggleAttribute('data-seen',on&&!!w.track);x.toggleAttribute('data-waiting',!p.live&&!p.me)
  for(const y of all('[data-call-name]',x)){const text=w.kind==='screen'?(p.me?say('You are showing your screen'):say('{1} is showing a screen',p.name)):p.me?say('{1} (you)',p.name):p.name;if(y.textContent!==text)y.textContent=text}
  for(const y of all('[data-call-initials]',x))y.textContent=p.name.split(/\s+/).map(z=>[...z][0]).slice(0,2).join('').toUpperCase()
  const v=one('video',x);if(v){v.muted=true;showTrack(v,on?w.track:null)}
 })
 tiles.dataset.count=shown.length;tiles.toggleAttribute('data-many',shown.length>8);tiles.toggleAttribute('data-shared',call.people.some(p=>p.screen))
 for(const x of all('[data-call-count]',box))x.textContent=call.people.length
 for(const x of all('[data-call-crowd]',box)){x.hidden=shown.length===call.people.length;if(!x.hidden)x.textContent=say('You see and hear who spoke last. {1} people are in this call.',call.people.length)}
 paintPeople()
 for(const x of all('[data-call-alone]',box))x.hidden=call.state!=='in'||call.people.length!==1
}
// In a large call only those have a tile who are heard or seen, and oneself.
function callShown(){
 if(call.people.length<=16)return call.people
 const near=new Set(Object.values(call.places).map(x=>x.seat))
 return call.people.filter(p=>p.me||near.has(p.seat))
}
// A list of everybody, where the page has a place for it.
function paintPeople(){
 const box=call.box,list=one('[data-call-people]',box),model=one('template[data-call-person]',box)
 if(!list||!model)return
 const find=(one('[data-call-find]',box)?.value||'').trim().toLocaleLowerCase(),rows=new Map([...list.children].map(x=>[x.dataset.seat,x]))
 let n=0,at=0
 for(const p of call.people){
  const fits=p.name.toLocaleLowerCase().includes(find)
  let x=rows.get(p.seat)
  rows.delete(p.seat)
  if(!x){x=model.content.firstElementChild.cloneNode(true);x.dataset.seat=p.seat}
  if(list.children[at]!==x)list.insertBefore(x,list.children[at]||null)
  at++;n+=fits;x.hidden=!fits
  x.toggleAttribute('data-me',p.me);x.toggleAttribute('data-guest',!!p.guest);x.toggleAttribute('data-silent',!p.mic);x.toggleAttribute('data-filmed',!!p.camera)
  const name=p.me?say('{1} (you)',p.name):p.name
  for(const y of all('[data-call-name]',x))if(y.textContent!==name)y.textContent=name
 }
 for(const x of rows.values())x.remove()
 for(const x of all('[data-call-nobody]',box))x.hidden=!!n
}
function showTrack(video,track){
 if((video.srcObject?.getVideoTracks()[0]||null)===(track||null))return
 video.srcObject=track?new MediaStream([track]):null
 if(track)video.play?.().catch(()=>{})
}
// Who speaks, and how long the call goes on.
setInterval(async()=>{
 if(call.state!=='in'||document.hidden)return
 for(const t of call.line?.getTransceivers()||[]){
  const p=call.places[t.mid]
  if(p?.kind!=='sound')continue
  let level=t.receiver.getSynchronizationSources()[0]?.audioLevel||0
  // Not every browser tells it there.
  if(level<=.02)for(const x of (await t.receiver.getStats().catch(()=>new Map())).values())if(x.type==='inbound-rtp')level=Math.max(level,x.audioLevel||0)
  speaks(p.seat,level>.02)
 }
 // Whoever lost their place in a large call does not speak for ever.
 const near=new Set(Object.values(call.places).map(x=>x.seat))
 for(const x of all('[data-speaking]',call.box))if(!near.has(x.dataset.seat))speaks(x.dataset.seat,false)
 const me=call.people.find(p=>p.me)
 if(me){
  let loud=false
  if(micOn())for(const x of (await call.out[0].sender.getStats().catch(()=>new Map())).values())if(x.type==='media-source')loud=x.audioLevel>.02
  speaks(me.seat,loud)
 }
 const s=Math.floor((Date.now()-call.since)/1000),two=n=>String(n).padStart(2,'0')
 for(const x of all('[data-call-time]',call.box))x.textContent=(s>=3600?Math.floor(s/3600)+':'+two(Math.floor(s/60)%60):Math.floor(s/60))+':'+two(s%60)
},300)
const spoken=new Map()
function speaks(seat,loud){
 // It stays a moment, so that it does not flicker between words.
 if(loud)spoken.set(seat,Date.now())
 const now=Date.now()-(spoken.get(seat)||0)<700
 for(const x of all('[data-seat]',call.box))if(x.dataset.seat===seat&&x.dataset.kind!=='screen')x.toggleAttribute('data-speaking',now)
}
async function listDevices(){
 const list=await navigator.mediaDevices?.enumerateDevices().catch(()=>[])||[],memory=callMemory.get()
 for(const [name,kind,now] of [['mic','audioinput',call.mic],['camera','videoinput',call.camera],['speaker','audiooutput']])for(const x of all(`select[data-call-device=${name}]`,call.box)){
  const found=list.filter(d=>d.kind===kind&&d.label)
  x.closest('label').hidden=found.length<2
  const at=name==='speaker'?call.speaker:now?.getSettings().deviceId||memory[name+'Id']
  x.replaceChildren(...found.map(d=>new Option(d.label,d.deviceId,false,d.deviceId===at)))
 }
}
async function chooseDevice(name,id){
 if(name==='speaker'){call.speaker=id;for(const x of all('audio[data-call-sound]',call.box))x.setSinkId?.(id).catch(()=>{});return}
 callMemory.set({[name+'Id']:id})
 if(name==='mic'&&call.mic){const on=call.mic.enabled,old=call.mic;call.mic=null;old.stop();await setMic(true);if(call.mic)call.mic.enabled=on;sayCall()}
 if(name==='camera'&&call.camera){const old=call.camera;call.camera=null;old.stop();await setCamera(true)}
 paintCall()
}
document.addEventListener('click',e=>{
 const b=e.target.closest?.('[data-call-do]')
 if(!b||!call.box)return
 e.preventDefault()
 if(b.dataset.callDo==='out')return takeOut(b.closest('[data-seat]')?.dataset.seat)
 const on=b.getAttribute('aria-pressed')!=='true'
 ;({join:joinCall,mic:()=>setMic(on),camera:()=>setCamera(on),screen:()=>setScreen(on),leave:()=>endCall('left',''),again:readyCall,record:askTape,allow:()=>answerTape(true),refuse:()=>answerTape(false),stop:endTape})[b.dataset.callDo]?.()
})
function takeOut(seat){
 const p=call.people.find(x=>x.seat===seat)
 if(p&&confirm(say('Take {1} out of the call? They cannot come back into this one.',p.name)))callPost({do:'out',seat}).catch(e=>callSays(e.message))
}
document.addEventListener('input',e=>{if(call.box&&e.target.dataset?.callFind!==undefined)paintPeople()})
document.addEventListener('change',e=>{if(call.box&&e.target.dataset?.callDevice)chooseDevice(e.target.dataset.callDevice,e.target.value)})
document.addEventListener('keydown',e=>{
 if(!call.box||e.repeat||!(e.metaKey||e.ctrlKey)||e.shiftKey||e.altKey)return
 if(e.key==='d'){e.preventDefault();setMic(!micOn())}
 if(e.key==='e'){e.preventDefault();setCamera(!call.camera)}
})
addEventListener('pagehide',()=>{
 if(call.seat)navigator.sendBeacon(callPlace(),new Blob([JSON.stringify({do:'leave',seat:call.seat})],{type:'application/json'}))
})
async function readyCall(){
 callIs('ready','')
 const memory=callMemory.get()
 if(!window.RTCPeerConnection||!navigator.mediaDevices)return callSays(deviceTrouble({},''))
 if(memory.mic!==false)await setMic(true)
 if(memory.camera)await setCamera(true)
 listDevices()
}
document.addEventListener('DOMContentLoaded',()=>{
 call.box=one('[data-call]')
 if(!call.box)return
 navigator.mediaDevices?.addEventListener('devicechange',listDevices)
 readyCall()
})

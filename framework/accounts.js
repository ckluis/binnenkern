// Small help on the pages about signing in. Every form works without it.
(()=>{
// Nobody is signed in here, so the prices that a till kept can go. What waits to
// be sent stays.
if(globalThis.caches)caches.keys().then(list=>{for(const x of list)if(x.startsWith('bk-offline'))caches.delete(x)}).catch(()=>{})
const all=(q,at=document)=>[...at.querySelectorAll(q)]
// Bytes travel as text without signs that mean something in an address.
const text=b=>btoa(String.fromCharCode(...new Uint8Array(b))).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'')
const bytes=s=>Uint8Array.from(atob(s.replace(/-/g,'+').replace(/_/g,'/')),c=>c.charCodeAt(0))
const known=w=>w.known.map(id=>({type:'public-key',id:bytes(id)}))
const make=async w=>{
 const x=await navigator.credentials.create({publicKey:{rp:{id:w.host,name:w.app},user:{id:bytes(w.user),name:w.login,displayName:w.name},challenge:bytes(w.challenge),
  pubKeyCredParams:[-7,-8,-257].map(alg=>({type:'public-key',alg})),excludeCredentials:known(w),authenticatorSelection:{residentKey:'preferred',userVerification:'preferred'},attestation:'none'}})
 const r=x.response
 return {id:x.id,client:text(r.clientDataJSON),data:text(r.getAuthenticatorData()),public:text(r.getPublicKey()||new ArrayBuffer(0))}
}
const use=async(w,alone,more)=>{
 const x=await navigator.credentials.get({publicKey:{rpId:w.host,challenge:bytes(w.challenge),allowCredentials:known(w),userVerification:alone?'required':'preferred'},...more})
 const r=x.response
 return {id:x.id,client:text(r.clientDataJSON),data:text(r.authenticatorData),signature:text(r.signature),user:r.userHandle?text(r.userHandle):''}
}
const ask=async(form,values)=>{
 const answer=await fetch(form.action,{method:'POST',body:new URLSearchParams(values)})
 const said=await answer.json().catch(()=>({wrong:say('Something went wrong. Load the page again.')}))
 if(!answer.ok)throw Object.assign(Error(said.wrong),{said:true})
 return said
}
const send=(form,proof)=>{
 for(const [name,value] of Object.entries(proof)){
  let input=form.querySelector(`input[type=hidden][name="${name}"]`)
  if(!input){input=document.createElement('input');input.type='hidden';input.name=name;form.append(input)}
  input.value=value
 }
 form.submit()
}
const why=(e,adding)=>e.said?e.message:
 e.name==='InvalidStateError'?say('This device already has a passkey for you here.'):
 e.name==='SecurityError'?say('Passkeys do not work at this address.'):
 e.name==='NotAllowedError'?(adding?say('No passkey was made. Try again when you are ready.'):say('No passkey was used. Try again, or choose another way.')):
 say('This device could not do that. Try another one.')
let waits
// The browser offers passkeys in the field for the login, without a question.
const offer=async form=>{
 if(!await PublicKeyCredential.isConditionalMediationAvailable?.())return
 const mine=waits=new AbortController
 // What is asked for is only good for ten minutes.
 const again=setTimeout(()=>{mine.abort();if(waits===mine)offer(form)},9*60*1000)
 try{const w=await ask(form,{do:'ask'});if(mine.signal.aborted)return;send(form,{...await use(w,true,{mediation:'conditional',signal:mine.signal}),token:w.token})}catch{}finally{clearTimeout(again)}
}
const passkey=form=>{
 const kind=form.dataset.passkey,wrong=form.querySelector('[data-wrong]'),button=form.querySelector('button:not([type=button])')
 if(!window.PublicKeyCredential){
  if(kind!=='enter'){wrong.textContent=say('This browser cannot use passkeys. Try a newer one.');wrong.hidden=false;button.disabled=true}
  return
 }
 form.hidden=false
 form.addEventListener('submit',async e=>{
  e.preventDefault()
  if(button.disabled)return
  button.disabled=true;wrong.hidden=true
  waits?.abort();waits=null
  const adding=kind==='add'||kind==='first'
  try{
   let w
   if(kind==='enter')w=await ask(form,{do:'ask'})
   else if(kind==='add')w=await ask(form,{do:'ready',old:form.elements.old.value})
   else w=JSON.parse(form.dataset.wanted)
   const proof=adding?await make(w):await use(w,kind==='enter')
   if(w.token)proof.token=w.token
   if(form.elements.old)form.elements.old.value=''
   send(form,proof)
  }catch(e){wrong.textContent=why(e,adding);wrong.hidden=false;button.disabled=false}
 })
 if(kind==='enter'){
  if(form.dataset.unknown)PublicKeyCredential.signalUnknownCredential?.({rpId:form.dataset.host,credentialId:form.dataset.unknown}).catch(()=>{})
  offer(form)
 }
}
const ready=at=>{
 for(const form of all('[data-passkey]',at))passkey(form)
 // A device forgets passkeys that were removed here.
 for(const card of all('[data-kept]',at)){
  const w=JSON.parse(card.dataset.kept)
  if(w.user&&w.host&&window.PublicKeyCredential)PublicKeyCredential.signalAllAcceptedCredentials?.({rpId:w.host,userId:w.user,allAcceptedCredentialIds:w.known}).catch(()=>{})
 }
 for(const b of all('[data-show]',at)){
  const input=b.parentElement.querySelector('input')
  b.hidden=false
  b.onclick=()=>{const on=input.type==='password';input.type=on?'text':'password';b.textContent=on?say('Hide'):say('Show');b.setAttribute('aria-pressed',on);input.focus()}
  // A visible password is not kept by the browser as ordinary text.
  input.form.addEventListener('submit',()=>{input.type='password'})
 }
 for(const b of all('[data-copy]',at)){
  const input=b.parentElement.querySelector('input')
  b.hidden=false
  b.onclick=async()=>{input.select();try{await navigator.clipboard.writeText(input.value);b.textContent=say('Copied')}catch{b.textContent=say('Press copy')}}
 }
 for(const role of all('[data-role]',at)){
  const form=role.form,team=form.querySelector('[data-team-of]'),note=form.querySelector('[data-note-of]'),companies=form.querySelector('[data-companies]')
  const show=()=>{const o=role.selectedOptions[0];note.textContent=o?.dataset.note||'';if(team)team.hidden=!(o&&'team' in o.dataset);if(companies)companies.hidden=o?.value==='admin'}
  role.addEventListener('change',show);show()
 }
 for(const user of all('[data-user]',at)){
  const box=user.form.querySelector('[data-newname]'),name=box.querySelector('input'),show=()=>{box.hidden=!!user.value;name.required=!user.value}
  box.querySelector('small').hidden=true
  user.addEventListener('change',show);show()
 }
 for(const find of all('[data-find]',at)){
  const rows=all('.ac-list>li'),none=document.querySelector('[data-nobody]')
  find.hidden=rows.length<8
  find.oninput=()=>{const q=find.value.trim().toLowerCase();for(const row of rows)row.hidden=!row.textContent.toLowerCase().includes(q);none.hidden=rows.some(row=>!row.hidden)}
 }
}
ready(document)
document.addEventListener('click',e=>{for(const d of all('.ac-sure[open]'))if(!d.contains(e.target))d.open=false})
document.addEventListener('keydown',e=>{if(e.key==='Escape')for(const d of all('.ac-sure[open]')){d.open=false;d.querySelector('summary').focus()}})
})()

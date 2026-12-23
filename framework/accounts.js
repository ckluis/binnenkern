// Small help on the pages about signing in. Every form works without it.
(()=>{
const all=(q,at=document)=>[...at.querySelectorAll(q)]
const ready=at=>{
 for(const b of all('[data-show]',at)){
  const input=b.parentElement.querySelector('input')
  b.hidden=false
  b.onclick=()=>{const on=input.type==='password';input.type=on?'text':'password';b.textContent=on?'Hide':'Show';b.setAttribute('aria-pressed',on);input.focus()}
  // A visible password is not kept by the browser as ordinary text.
  input.form.addEventListener('submit',()=>{input.type='password'})
 }
 for(const b of all('[data-copy]',at)){
  const input=b.parentElement.querySelector('input')
  b.hidden=false
  b.onclick=async()=>{input.select();try{await navigator.clipboard.writeText(input.value);b.textContent='Copied'}catch{b.textContent='Press copy'}}
 }
 for(const role of all('[data-role]',at)){
  const form=role.form,team=form.querySelector('[data-team-of]'),note=form.querySelector('[data-note-of]')
  const show=()=>{const o=role.selectedOptions[0];note.textContent=o?.dataset.note||'';if(team)team.hidden=!(o&&'team' in o.dataset)}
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

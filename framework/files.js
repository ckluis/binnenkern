// Files. Without this script a file goes up with an ordinary form.
function sendFile(form,file,line){
 return new Promise((done,fail)=>{
  const body=new FormData(),ask=new XMLHttpRequest()
  body.append('about',form.elements.namedItem('about').value);body.append('file',file,file.name)
  ask.open('POST',form.action);ask.setRequestHeader('Accept','application/json')
  ask.upload.onprogress=e=>{if(e.lengthComputable)one('progress',line).value=e.loaded/e.total}
  ask.onload=()=>ask.status<300?done(JSON.parse(ask.responseText)):fail(Error(ask.responseText.trim()||'The file could not be stored'))
  ask.onerror=()=>fail(Error('The connection broke off. Try again.'))
  ask.send(body)
 })
}
async function upload(form,files){
 const list=one('[data-uploads]',form),limit=Number(form.dataset.files)
 let good=0
 for(const file of files){
  const line=document.createElement('p'),name=document.createElement('span'),bar=document.createElement('progress')
  name.textContent=file.name;bar.max=1;bar.value=0;bar.setAttribute('aria-label','Uploading '+file.name);line.append(name,bar);list.append(line)
  try{
   if(limit&&file.size>limit)throw Error(file.name+' is larger than '+Math.round(limit/1048576)+' MB')
   await sendFile(form,file,line);line.remove();good++
  }catch(error){
   bar.remove();line.setAttribute('role','alert');line.dataset.failed='';name.textContent=error.message.includes(file.name)?error.message:file.name+': '+error.message
   setTimeout(()=>line.remove(),12000)
  }
 }
 if(!good)return
 if(dialog?.open&&stack.length&&outlet.contains(form)){const top=dialog.scrollTop,left=[...list.children];await show(stack.at(-1),false);one('form[data-files] [data-uploads]',outlet)?.append(...left);dialog.scrollTop=top}
 await refresh(true)
 notice(good===1?'File added':good+' files added')
}
document.addEventListener('change',e=>{
 if(!e.target.matches('form[data-files] input[type=file]')||!e.target.files.length)return
 upload(e.target.form,[...e.target.files]);e.target.value=''
})
document.addEventListener('submit',e=>{
 if(!e.target.matches('form[data-files]'))return
 e.preventDefault();e.stopPropagation()
 upload(e.target,[...one('input[type=file]',e.target).files])
},true)
// A file can be dropped anywhere on its record.
const holdsFiles=e=>e.dataTransfer?.types?.includes('Files')
const filesForm=e=>{const root=dialog?.open?outlet:document,area=e.target.closest?.('main');return area&&root.contains(area)?one('form[data-files]',area):null}
let dropTimer=0
document.addEventListener('dragover',e=>{
 if(!holdsFiles(e))return
 e.preventDefault()
 const form=filesForm(e)
 e.dataTransfer.dropEffect=form?'copy':'none'
 for(const x of all('form[data-files][data-over]'))if(x!==form)delete x.dataset.over
 if(!form)return
 form.dataset.over='';clearTimeout(dropTimer);dropTimer=setTimeout(()=>delete form.dataset.over,300)
})
document.addEventListener('drop',e=>{
 if(!holdsFiles(e))return
 e.preventDefault()
 const form=filesForm(e)
 if(form&&e.dataTransfer.files.length){delete form.dataset.over;upload(form,[...e.dataTransfer.files])}
})
// A picture from the clipboard, such as a screenshot.
document.addEventListener('paste',e=>{
 const files=[...e.clipboardData?.files||[]],form=files.length&&filesForm(e)
 if(!form||e.clipboardData.types.includes('text/plain'))return
 e.preventDefault();upload(form,files)
})
// Pictures open above the page. The arrow keys go through those of one record.
let look=null
function lookAt(links,i){
 if(!look){
  look=document.createElement('dialog');look.className='bk-look'
  look.innerHTML='<header><strong></strong><a download>Download</a><button type="button" aria-label="Close">×</button></header><img>'
  document.body.append(look)
  one('button',look).onclick=()=>look.close()
  look.addEventListener('click',e=>{if(e.target===look)look.close()})
  look.addEventListener('keydown',e=>{const step={ArrowRight:1,ArrowLeft:-1}[e.key];if(step){e.preventDefault();look.step(step)}})
 }
 const link=links[i]
 look.step=n=>lookAt(links,(i+n+links.length)%links.length)
 one('strong',look).textContent=link.dataset.look+(links.length>1?' · '+(i+1)+' of '+links.length:'')
 one('a',look).href=link.href.replace(/\?.*/,'')
 const img=one('img',look);img.src=link.href;img.alt=link.dataset.look
 if(!look.open)look.showModal()
}
document.addEventListener('click',e=>{
 const link=e.target.closest('a[data-look]')
 if(!link||e.metaKey||e.ctrlKey||e.shiftKey)return
 e.preventDefault();e.stopPropagation()
 const links=all('a[data-look]',link.closest('[data-pictures]')||link.parentElement);lookAt(links,links.indexOf(link))
},true)

// Writing an email. What is typed shows in the letter beside the form.
const mirror=form=>{for(const field of form.elements)if(field.name)for(const at of all('[data-mirror="'+field.name+'"]',form)){at.textContent=field.value||at.dataset.empty||'';at.toggleAttribute('data-nil',!field.value)}}
const sums=form=>{for(const box of all('[data-with]',form)){const list=[...all('[name="'+box.dataset.with+'"]',form)],input=list.find(x=>x.value===box.dataset.value);if(list[0]?.localName==='select')box.hidden=!input;else if(input)box.hidden=!input.checked}}
document.addEventListener('input',e=>{const form=e.target.form;if(form?.matches('[data-letter]'))mirror(form);if(form&&one('[data-with]',form))sums(form)})
document.addEventListener('DOMContentLoaded',()=>{
 for(const form of all('form[data-letter]')){mirror(form);sums(form)}
 const said=sessionStorage.getItem('bk-said')
 const back=sessionStorage.getItem('bk-undo')
 sessionStorage.removeItem('bk-undo')
 if(said){sessionStorage.removeItem('bk-said');notice(said,back&&(()=>undoStep(JSON.parse(back))))}
})
document.addEventListener('focusin',e=>{if(e.target.matches('form[id] textarea'))e.target.dataset.placed=''})
document.addEventListener('click',e=>{
 const put=e.target.closest('button[data-put]')
 if(put){
  const into=put.dataset.into?document.getElementById(put.dataset.into):put.form
  const field=into?.elements.namedItem(put.dataset.put)
  if(!field)return
  const now=field.value.trim().replace(/,$/,'')
  // From another form the words go after the greeting, unless somebody has
  // already chosen a place, and stand on lines of their own.
  if(put.dataset.into&&field.matches('textarea')){
   if(!field.dataset.placed){const gap=field.value.indexOf('\n\n');field.selectionStart=field.selectionEnd=gap<0?field.value.length:gap}
   const before=field.value.slice(0,field.selectionStart).trimEnd(),after=field.value.slice(field.selectionEnd).trimStart()
   field.value=(before?before+'\n\n':'')+put.value+(after?'\n\n'+after:'')
   field.selectionStart=field.selectionEnd=(before?before.length+2:0)+put.value.length;field.dataset.placed=''
  }else if(field.matches('textarea,[data-insert]'))field.setRangeText(put.value,field.selectionStart,field.selectionEnd,'end')
  else if(!now.includes(put.value))field.value=now?now+', '+put.value:put.value
  field.focus();field.dispatchEvent(new Event('input',{bubbles:true}))
 }
 const other=e.target.closest('a[data-switch]')
 const letter=other&&one('form[data-letter][data-dirty]')
 if(!letter)return
 if(confirm('Replace the text you wrote with this template?'))letter.removeAttribute('data-dirty')
 else e.preventDefault()
})

// Files. Without this script a file goes up with an ordinary form.
function sendFile(form,file,line){
 return new Promise((done,fail)=>{
  const body=new FormData(),ask=new XMLHttpRequest()
  body.append('about',form.elements.namedItem('about').value);body.append('file',file,file.name)
  ask.open('POST',form.action);ask.setRequestHeader('Accept','application/json')
  ask.upload.onprogress=e=>{if(e.lengthComputable)one('progress',line).value=e.loaded/e.total}
  ask.onload=()=>ask.status<300?done(JSON.parse(ask.responseText)):fail(Error(ask.responseText.trim()||say('The file could not be stored')))
  ask.onerror=()=>fail(Error(say('The connection broke off. Try again.')))
  ask.send(body)
 })
}
// A part of a record, such as one check of an inspection, can have files of its
// own. Its form stands elsewhere on the page, because forms do not nest.
const sameRoot=x=>outlet?.contains(x)?outlet:document
const partForm=x=>{const part=x?.closest?.('[data-files-for]');return part?one('#'+CSS.escape(part.dataset.filesFor),sameRoot(part)):null}
const recordForm=root=>all('form[data-files]',root).find(x=>!x.id||!one('[data-files-for="'+x.id+'"]',root))
document.addEventListener('click',e=>{
 const button=e.target.closest?.('button[data-choose]')
 if(button)one('input[type=file]',partForm(button))?.click()
})
async function upload(form,files){
 const list=one('[data-uploads]',form)||one('[data-uploads="'+form.id+'"]',sameRoot(form)),limit=Number(form.dataset.files)
 let good=0
 for(const file of files){
  const line=document.createElement('p'),name=document.createElement('span'),bar=document.createElement('progress')
  name.textContent=file.name;bar.max=1;bar.value=0;bar.setAttribute('aria-label',say('Uploading {1}',file.name));line.append(name,bar);list.append(line)
  try{
   if(limit&&file.size>limit)throw Error(say('{1} is larger than {2} MB',file.name,Math.round(limit/1048576)))
   await sendFile(form,file,line);line.remove();good++
  }catch(error){
   bar.remove();line.setAttribute('role','alert');line.dataset.failed='';name.textContent=error.message.includes(file.name)?error.message:file.name+': '+error.message
   setTimeout(()=>line.remove(),12000)
  }
 }
 if(!good)return
 if(dialog?.open&&stack.length&&outlet.contains(form)){const top=dialog.scrollTop,left=[...list.children];await show(stack.at(-1),false);one(form.id?'[data-uploads="'+form.id+'"]':'form[data-files] [data-uploads]',outlet)?.append(...left);dialog.scrollTop=top}
 await refresh(true)
 notice(good===1?say('File added'):say('{1} files added',good))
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
// A form marked data-attach sends files along with what is typed in it. They
// stand in [data-chosen] until it is sent, and can be taken out again.
const chosen=form=>[...one('input[type=file][name=file]',form||document.createElement('form'))?.files||[]]
const inWeight=n=>n<1e3?say('{1} bytes',n):n<1e6?Math.round(n/1e3)+' KB':(n/1e6).toFixed(1).replace('.0','')+' MB'
function putFiles(input,files){
 const list=new DataTransfer()
 for(const file of files)list.items.add(file)
 input.files=list.files
 if('attach' in input.form.dataset)showChosen(input.form)
}
function pick(form,files){
 const input=one('input[type=file][name=file]',form),all=[...chosen(form)],limit=Number(form.dataset.attach)
 for(const file of files){
  if(all.length===10){notice(say('Send up to 10 files with a message'));break}
  if(all.reduce((n,x)=>n+x.size,file.size)>limit){notice(say('Files of one message can have {1} MB together',Math.round(limit/1048576)));continue}
  if(!file.size){notice(say('{1} is empty',file.name));continue}
  if(!all.some(x=>x.name===file.name&&x.size===file.size&&x.lastModified===file.lastModified))all.push(file)
 }
 putFiles(input,all);form.dataset.dirty=''
 one('textarea',form)?.focus()
}
// The page may only show pictures of its own server, so a small one is drawn.
function thumbnail(file){
 const at=document.createElement('canvas');at.width=at.height=64
 createImageBitmap(file).then(x=>{const side=Math.min(x.width,x.height);at.getContext('2d').drawImage(x,(x.width-side)/2,(x.height-side)/2,side,side,0,0,64,64);x.close()}).catch(()=>at.remove())
 return at
}
function showChosen(form){
 const box=one('[data-chosen]',form),files=chosen(form),text=one('textarea',form)
 box.replaceChildren(...files.map((file,i)=>{
  const row=document.createElement('span'),name=document.createElement('b'),size=document.createElement('small'),out=document.createElement('button')
  if(/^image\/(png|jpeg|gif|webp)$/.test(file.type))row.append(thumbnail(file))
  name.textContent=file.name;size.textContent=inWeight(file.size)
  out.type='button';out.textContent='×';out.setAttribute('aria-label',say('Leave out {1}',file.name));out.onclick=()=>{putFiles(one('input[type=file]',form),files.filter((_,j)=>j!==i));text?.focus()}
  row.append(name,size,out);return row
 }))
 // Files can go without words.
 if(text)text.required=!files.length
}
function onTheWay(form,files){
 const line=document.createElement('p'),bar=document.createElement('progress')
 line.className='bk-going';line.setAttribute('role','status')
 line.append(files.length===1?say('Sending {1}',files[0].name):say('Sending {1} files',files.length),bar);form.before(line)
 return line
}
document.addEventListener('reset',e=>{if('attach' in e.target.dataset)setTimeout(()=>showChosen(e.target))})
document.addEventListener('change',e=>{
 const form=e.target.form
 if(!e.target.matches('input[type=file][name=file]')||!form||!('attach' in form.dataset))return
 // The browser forgets what was chosen before.
 const now=[...e.target.files],before=form.keptFiles||[];putFiles(e.target,before);pick(form,now)
})
document.addEventListener('click',e=>{const input=e.target.closest?.('form[data-attach] input[type=file]');if(input)input.form.keptFiles=[...input.files]})
// Where a file lands that is dropped or pasted: in the message somebody writes
// here, or with the record.
function attachForm(e){
 const root=dialog?.open?outlet:document,near=e.target.closest?.('form[data-attach]')
 if(near)return near
 for(let x=e.target.closest?.('section,aside');x&&root.contains(x);x=x.parentElement?.closest('section,aside')){
  if(one('form[data-files]',x))return null
  const form=one('form[data-attach]',x)
  if(form)return form
 }
 const area=e.target.closest?.('main')
 return area&&root.contains(area)&&!one('form[data-files]',area)?one('form[data-attach]',area):null
}
// A file can be dropped anywhere on its record.
const holdsFiles=e=>e.dataTransfer?.types?.includes('Files')
const filesForm=e=>{const root=dialog?.open?outlet:document,area=e.target.closest?.('main');return area&&root.contains(area)?partForm(e.target)||recordForm(area):null}
let dropTimer=0
document.addEventListener('dragover',e=>{
 if(!holdsFiles(e))return
 e.preventDefault()
 const form=attachForm(e)||filesForm(e)
 e.dataTransfer.dropEffect=form?'copy':'none'
 const part=e.target.closest?.('[data-files-for]'),at=form&&part&&partForm(part)===form?part:form
 for(const x of all('form[data-over],[data-files-for][data-over]'))if(x!==at)delete x.dataset.over
 if(!form)return
 at.dataset.over='';clearTimeout(dropTimer);dropTimer=setTimeout(()=>delete at.dataset.over,300)
})
document.addEventListener('drop',e=>{
 if(!holdsFiles(e))return
 e.preventDefault()
 const form=attachForm(e)||filesForm(e)
 for(const x of all('[data-files-for][data-over]'))delete x.dataset.over
 if(form&&e.dataTransfer.files.length){delete form.dataset.over;('attach' in form.dataset?pick:upload)(form,[...e.dataTransfer.files])}
})
// A picture from the clipboard, such as a screenshot.
document.addEventListener('paste',e=>{
 const files=[...e.clipboardData?.files||[]],form=files.length&&(attachForm(e)||filesForm(e))
 if(!form||e.clipboardData.types.includes('text/plain'))return
 e.preventDefault();('attach' in form.dataset?pick:upload)(form,files)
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
  look.addEventListener('keydown',e=>{const step={ArrowRight:1,ArrowLeft:-1}[keyAlong(e)];if(step){e.preventDefault();look.step(step)}})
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
  if(field.puts&&put.dataset.put!=='to')return field.puts(put.value)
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
 if(confirm(say('Replace the text you wrote with this template?')))letter.removeAttribute('data-dirty')
 else e.preventDefault()
})
// A recording of a call is deleted from its own page, and the list is next.
document.addEventListener('click',async e=>{
 const button=e.target.closest?.('[data-delete-recording]')
 if(!button)return
 button.disabled=true
 try{
  const a=await fetch(button.dataset.deleteRecording,{method:'DELETE'})
  if(!a.ok)throw Error((await a.text()).trim())
  location.assign(one('a[data-recordings]')?.href||location.pathname)
 }catch(x){button.disabled=false;notice(x.message)}
})

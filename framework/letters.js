// Writing an email with formatting. The textarea stays the field of the form,
// so drafts, templates and everything else that reads or fills it goes on
// working. Beside it, styled holds the same text with its formatting. The
// server reads that anew and keeps only what an email may hold.
const letterTags={B:'strong',STRONG:'strong',I:'em',EM:'em',S:'s',STRIKE:'s',DEL:'s',CODE:'code',H1:'h1',H2:'h2',H3:'h3',UL:'ul',OL:'ol',LI:'li',BLOCKQUOTE:'blockquote',P:'p',DIV:'div',TR:'div',BR:'br',HR:'hr'}
const letterShapes='strong,b,em,i,s,strike,code,h1,h2,h3,ul,ol,blockquote,a,hr'
const letterSafe=text=>text.replace(/[&<>"]/g,c=>'&#'+c.charCodeAt(0)+';')
const letterLink=text=>{
 text=text.trim()
 if(/^[^\s@/:]+@[^\s@/]+\.[^\s@/]+$/.test(text))text='mailto:'+text
 else if(/^([\p{L}\d-]+\.)+\p{L}{2,}([/?#:]\S*)?$/u.test(text))text='https://'+text
 try{const url=new URL(text);return /^(https?|mailto|tel):$/.test(url.protocol)?url.href:''}catch{return ''}
}
// letterTidy writes what was pasted from a few safe tags, and nothing else.
function letterTidy(node){
 let out=''
 for(const x of node.childNodes){
  if(x.nodeType===3){out+=letterSafe(x.data);continue}
  if(x.nodeType!==1||/^(SCRIPT|STYLE|HEAD|TITLE|TEMPLATE|IFRAME|OBJECT|SVG|MATH|NOSCRIPT|SELECT|TEXTAREA|BUTTON)$/i.test(x.tagName))continue
  const inside=letterTidy(x)
  let name=letterTags[x.tagName]
  if(name==='br'||name==='hr'){out+='<'+name+'>';continue}
  if(x.tagName==='A'){const href=letterLink(x.getAttribute('href')||'');out+=href?'<a href="'+letterSafe(href)+'">'+inside+'</a>':inside;continue}
  if(/^T[DH]$/.test(x.tagName)){out+=inside+' ';continue}
  // Programs wrap everything they copy in one tag that means nothing.
  const weight=/(?:^|;)\s*font-weight\s*:\s*(\w+)/i.exec(x.getAttribute('data-style')||'')?.[1]
  if(name==='strong'&&/^(normal|[1-5]00)$/.test(weight))name=''
  if(x.tagName==='SPAN'&&/^(bold|[6-9]00)$/.test(weight))name='strong'
  out+=name?'<'+name+'>'+inside+'</'+name+'>':inside
 }
 return out
}
// The page applies no styles from elsewhere, so they are only read.
const letterRead=html=>letterTidy(new DOMParser().parseFromString(html.replace(/\sstyle\s*=/gi,' data-style='),'text/html').body)
const letterOf=text=>text.split('\n').map(line=>'<div>'+(letterSafe(line)||'<br>')+'</div>').join('')
const letterIcon=d=>'<svg viewBox="0 0 16 16" width="16" height="16" fill="none" stroke="currentColor" stroke-width="1.5" stroke-linecap="round" aria-hidden="true">'+d+'</svg>'
const letterDots=letterIcon('<path d="M6 4h8M6 8h8M6 12h8"/><path stroke-width="2.4" d="M2.5 4h0M2.5 8h0M2.5 12h0"/>')
const letterNumbers=letterIcon('<path d="M7 4h7M7 8h7M7 12h7"/><path stroke-width="1.2" d="M2 3l1-.7V6M1.8 10.4c.3-.9 2-.8 1.9.2 0 .8-1.9 1.4-1.9 2.4h2"/>')
const letterQuote=letterIcon('<path stroke-width="2.2" d="M3 3v10"/><path d="M7 5h7M7 8h7M7 11h4"/>')
const letterChain=letterIcon('<path d="M7 9.2a2.7 2.7 0 0 0 4 .2l2-2a2.7 2.7 0 0 0-3.8-3.8L8.3 4.5M9 6.8a2.7 2.7 0 0 0-4-.2l-2 2a2.7 2.7 0 0 0 3.8 3.8l.9-.9"/>')
// letterPlain gives the lines of the editor without their formatting.
function letterPlain(root){
 let out='',fresh=true
 const walk=node=>{
  for(const x of node.childNodes){
   if(x.nodeType===3){if(x.data){out+=x.data;fresh=false}}
   else if(x.tagName==='BR'){out+='\n';fresh=true}
   else if(/^(DIV|P|LI|UL|OL|H[1-6]|BLOCKQUOTE|HR)$/.test(x.tagName)){if(!fresh){out+='\n';fresh=true}walk(x);if(!fresh){out+='\n';fresh=true}}
   else walk(x)
  }
 }
 walk(root)
 return out.replace(/\u00a0/g,' ').replace(/\n+$/,'')
}
function letterEditor(area){
 if(area.letter||!area.form)return
 const form=area.form,mac=/Mac|iP/.test(navigator.platform),cmd=mac?'⌘':'Ctrl '
 let shape=form.elements.namedItem('styled')
 if(!shape){shape=make('textarea');shape.name='styled';shape.hidden=true;area.after(shape)}
 const box=make('div','bk-letter'),bar=make('div','bk-letter-bar'),text=make('div','bk-letter-text')
 bar.setAttribute('role','toolbar');bar.setAttribute('aria-label',say('Formatting'))
 text.contentEditable='true';text.spellcheck=true;text.setAttribute('role','textbox');text.setAttribute('aria-multiline','true')
 text.setAttribute('aria-label',area.getAttribute('aria-label')||area.labels?.[0]?.textContent.trim()||say('Text'))
 if(area.dataset.press){text.dataset.press=area.dataset.press;area.removeAttribute('data-press')}
 area.letter=text;area.hidden=true;area.required=false
 area.before(box);box.append(bar,text)
 document.execCommand('defaultParagraphSeparator',false,'div')
 const inside=()=>{const s=getSelection();return s.rangeCount&&text.contains(s.anchorNode)}
 const near=name=>{const n=getSelection().anchorNode;const el=(n?.nodeType===1?n:n?.parentElement)?.closest(name);return el&&text.contains(el)&&el!==text?el:null}
 let own=false,range=null
 // What the editor holds goes to the field, and everybody listening hears it.
 const told=()=>{
  own=true
  write.call(area,letterPlain(text))
  shape.value=one(letterShapes,text)?text.innerHTML:''
  area.dispatchEvent(new Event('input',{bubbles:true}));own=false
  if(shape.value)for(const at of all('[data-mirror="'+area.name+'"]',form))at.innerHTML=letterRead(shape.value)
  text.toggleAttribute('data-nil',!area.value.trim())
 }
 // What others put into the field shows here.
 const taken=()=>{
  if(shape.value){text.innerHTML=letterRead(shape.value)}
  else text.innerHTML=letterOf(area.value)
  text.toggleAttribute('data-nil',!area.value.trim())
 }
 const native=Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype,'value'),write=native.set
 let waits=false
 const later=()=>{if(waits)return;waits=true;queueMicrotask(()=>{waits=false;taken()})}
 for(const field of [area,shape])Object.defineProperty(field,'value',{configurable:true,get(){return native.get.call(this)},set(v){write.call(this,v);if(!own){if(field===area)write.call(shape,'');later()}}})
 area.addEventListener('input',()=>{if(!own){write.call(shape,'');taken()}})
 area.focus=()=>text.focus()
 form.addEventListener('reset',()=>setTimeout(()=>{write.call(shape,'');taken()}))
 const run=(name,value)=>{text.focus();if(range&&!inside())hold();document.execCommand(name,false,value);marks()}
 const hold=()=>{const s=getSelection();s.removeAllRanges();s.addRange(range)}
 const turn=name=>run('formatBlock',near(name)?'div':name)
 // A quote can hold several lines and lists.
 const quote=()=>near('blockquote')?run('outdent'):run('formatBlock','blockquote')
 const buttons=[]
 const add=(label,face,keys,act,on)=>{
  const b=make('button');b.type='button';b.innerHTML=face;b.title=label+(keys?' '+cmd+keys:'');b.setAttribute('aria-label',label);b.tabIndex=buttons.length?-1:0
  b.onpointerdown=e=>e.preventDefault();b.onclick=act;bar.append(b);buttons.push([b,on]);return b
 }
 const state=name=>()=>document.queryCommandState(name)
 add(say('Bold'),'B','B',()=>run('bold'),state('bold')).dataset.face='bold'
 add(say('Italic'),'I','I',()=>run('italic'),state('italic')).dataset.face='italic'
 add(say('Heading'),'H','',()=>turn('h2'),()=>near('h1,h2,h3')).dataset.face='bold'
 add(say('Bulleted list'),letterDots,mac?'⇧8':'Shift 8',()=>run('insertUnorderedList'),state('insertUnorderedList'))
 add(say('Numbered list'),letterNumbers,mac?'⇧7':'Shift 7',()=>run('insertOrderedList'),state('insertOrderedList'))
 add(say('Quote'),letterQuote,'',quote,()=>near('blockquote'))
 const chain=add(say('Link'),letterChain,'K',()=>link(),()=>near('a'))
 const marks=()=>{if(inside()){range=getSelection().getRangeAt(0).cloneRange();for(const [b,on] of buttons)b.setAttribute('aria-pressed',String(!!on()))}}
 bar.onkeydown=e=>{
  const list=buttons.map(x=>x[0]),i=list.indexOf(document.activeElement),to={ArrowRight:i+1,ArrowLeft:i-1,Home:0,End:list.length-1}[keyAlong(e)]
  if(i<0||to===undefined)return
  e.preventDefault();const next=list[(to+list.length)%list.length];for(const b of list)b.tabIndex=b===next?0:-1;next.focus()
 }
 let asks=null
 const link=()=>{
  if(asks){asks.remove();asks=null;text.focus();return}
  marks()
  if(!inside()&&!range){text.focus();getSelection().selectAllChildren(text);getSelection().collapseToEnd();marks()}
  const old=near('a')
  if(old){getSelection().selectAllChildren(old);marks()}
  const words=getSelection().toString()
  // It is no form of its own, because it stands in one.
  const row=asks=make('div','bk-letter-link'),input=make('input'),ok=make('button','',old?say('Change'):say('Link'))
  input.type='text';input.inputMode='url';input.autocomplete='off';input.placeholder=say('Paste or type a link');input.setAttribute('aria-label',say('Link'));input.value=old?.getAttribute('href')||letterLink(words)
  ok.type='button'
  const leave=()=>{row.remove();asks=null;text.focus();if(range)hold()}
  const done=()=>{
   const href=letterLink(input.value)
   if(!href){notice(say('This is no address of a page or a person'));input.focus();return}
   leave()
   if(getSelection().isCollapsed)document.execCommand('insertHTML',false,'<a href="'+letterSafe(href)+'">'+letterSafe(input.value.trim())+'</a>')
   else document.execCommand('createLink',false,href)
   marks()
  }
  ok.onclick=done;row.append(input,ok)
  if(old){const off=make('button','',say('Remove'));off.type='button';off.onclick=()=>{leave();document.execCommand('unlink');marks()};row.append(off)}
  row.addEventListener('input',e=>e.stopPropagation());row.addEventListener('change',e=>e.stopPropagation())
  row.onkeydown=e=>{e.stopPropagation();if(e.key==='Enter'){e.preventDefault();done()}else if(e.key==='Escape'){e.preventDefault();leave()}}
  bar.after(row);input.focus();input.select()
 }
 text.addEventListener('input',e=>{e.stopPropagation();told()})
 text.addEventListener('keydown',e=>{
  const held=mac?e.metaKey:e.ctrlKey
  if(held&&e.key==='Enter'&&'send' in area.dataset){e.preventDefault();e.stopPropagation();form.requestSubmit();return}
  if(held&&!e.altKey&&e.key.toLowerCase()==='k'&&!e.shiftKey){e.preventDefault();e.stopPropagation();link();return}
  if(held&&e.shiftKey&&(e.code==='Digit7'||e.code==='Digit8')){e.preventDefault();run(e.code==='Digit7'?'insertOrderedList':'insertUnorderedList');return}
  if(held&&e.key.toLowerCase()==='u'){e.preventDefault();return}
  if(e.key==='Tab'&&near('li')){e.preventDefault();run(e.shiftKey?'outdent':'indent');return}
  // An empty line ends a quote or a heading.
  if(e.key==='Enter'&&!e.shiftKey&&!e.isComposing){
   const block=near('blockquote,h1,h2,h3')
   if(block&&!near('li')){
    const n=getSelection().anchorNode,line=(n.nodeType===1?n:n.parentElement).closest('div,blockquote,h1,h2,h3')
    if(/^H/.test(block.tagName)){setTimeout(()=>{if(near('h1,h2,h3')&&!near('h1,h2,h3').textContent)run('formatBlock','div')});return}
    if(!line.textContent.trim()){e.preventDefault();run('outdent')}
   }
  }
 })
 // A sign and a space at the start of a line make a list, a heading or a quote.
 text.addEventListener('beforeinput',e=>{
  if(e.inputType!=='insertText'||e.data!==' ')return
  const s=getSelection(),n=s.anchorNode
  if(!s.isCollapsed||n?.nodeType!==3||near('li,blockquote,h1,h2,h3'))return
  const sign=n.data.slice(0,s.anchorOffset),before=n.previousSibling
  const act={'-':'insertUnorderedList','*':'insertUnorderedList','1.':'insertOrderedList','#':'h2','##':'h3','>':'blockquote'}[sign]
  if(!act||before&&before.nodeName!=='BR'||n.parentElement!==text&&n.parentElement.firstChild!==n)return
  e.preventDefault()
  const r=document.createRange();r.setStart(n,0);r.setEnd(n,sign.length);s.removeAllRanges();s.addRange(r);document.execCommand('delete')
  if(act.startsWith('insert'))run(act);else run('formatBlock',act)
 })
 text.addEventListener('paste',e=>{
  const files=e.clipboardData?.files,html=e.clipboardData?.getData('text/html'),plain=e.clipboardData?.getData('text/plain')
  if(files?.length&&!plain)return
  e.preventDefault();e.stopPropagation()
  const href=/^(https?:\/\/|mailto:)\S+$/.test((plain||'').trim())&&letterLink(plain)
  if(href&&!getSelection().isCollapsed)document.execCommand('createLink',false,href)
  else if(html)document.execCommand('insertHTML',false,letterRead(html))
  else if(/\n/.test(plain))document.execCommand('insertHTML',false,letterOf(plain.replace(/\r\n?/g,'\n')))
  else document.execCommand('insertText',false,plain)
 })
 // Dropped text comes from anywhere too.
 text.addEventListener('drop',e=>{if(e.dataTransfer?.types.includes('text/html')||e.dataTransfer?.files.length)e.preventDefault()})
 text.addEventListener('click',e=>{const a=e.target.closest('a');if(a){e.preventDefault();if(e.metaKey||e.ctrlKey)open(a.href,'_blank','noopener')}})
 // Words that a button elsewhere puts in go where somebody last wrote, or after
 // the greeting.
 area.puts=words=>{
  text.focus()
  if(range&&text.contains(range.startContainer))hold()
  else{
   const lines=[...text.children],gap=lines.findIndex(x=>!x.textContent.trim()),at=gap<0?text:lines[gap]
   getSelection().selectAllChildren(at);getSelection().collapseToEnd()
  }
  document.execCommand('insertHTML',false,letterOf(words));marks()
 }
 const watch=()=>{if(!text.isConnected)document.removeEventListener('selectionchange',watch);else marks()}
 document.addEventListener('selectionchange',watch)
 taken()
}
{
 const scan=el=>{if(el.nodeType===1)for(const x of [el,...el.querySelectorAll('textarea[data-styled]')])if(x.matches('textarea[data-styled]'))letterEditor(x)}
 scan(document.documentElement)
 new MutationObserver(list=>{for(const x of list)for(const node of x.addedNodes)scan(node)}).observe(document.body,{subtree:true,childList:true})
}

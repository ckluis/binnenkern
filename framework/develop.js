// Only the dev command adds this script. It brings saved files into a page that
// is already open. Styles are swapped in place. For anything else the page loads
// again, but only when nobody would lose what they are writing.
{
const own=document.currentScript,address=new URL(own.src).pathname
let seen=JSON.parse(own.dataset.files),refused='',asking=false
const written=new Set(),places='bk-develop-places'
for(const name of ['input','change'])document.addEventListener(name,e=>written.add(e.target),true)

function changed(el){
 if(!el.isConnected)return false
 if(el.matches('select'))return Array.from(el.options).some(o=>o.selected!==o.defaultSelected)&&!(el.selectedIndex===0&&!Array.from(el.options).some(o=>o.defaultSelected))
 if(el.type==='checkbox'||el.type==='radio')return el.checked!==el.defaultChecked
 if(el.type==='file')return el.files.length>0
 return 'defaultValue' in el?el.value!==el.defaultValue:el.isContentEditable
}
// Drafts of a closed side panel, and what is being sent or dragged, live in live.js.
const writing=()=>busy||drag||drafts.size>0||document.querySelector('[data-dirty],:popover-open')||Array.from(written).some(changed)

function tell(text){
 let box=document.querySelector('[data-develop]')
 if(!text)return box?.remove()
 if(!box){
  box=document.createElement('output')
  box.dataset.develop=''
  Object.assign(box.style,{position:'fixed',inset:'auto auto 16px 16px',zIndex:99,maxWidth:'min(560px,90vw)',padding:'12px 16px',borderRadius:'8px',background:'#121311',color:'#fff',font:'14px/1.45 system-ui'})
  box.setAttribute('role','status')
 }
 const home=document.querySelector('dialog[open]')||document.body
 if(box.parentNode!==home)home.append(box)
 if(box.textContent!==text)box.textContent=text
}
function restyle(){
 for(const old of document.querySelectorAll('link[rel=stylesheet]')){
  const url=new URL(old.href)
  if(url.origin!==location.origin||!url.pathname.startsWith('/static/'))continue
  url.searchParams.set('saved',Date.now())
  const next=old.cloneNode()
  next.href=url.href
  next.onload=()=>old.remove()
  next.onerror=()=>next.remove()
  old.after(next)
 }
}
const scrolling=()=>Array.from(document.querySelectorAll('[data-scroll]'))
async function look(){
 if(asking||document.hidden)return
 asking=true
 try{
  const response=await fetch(address+'?files')
  if(!response.ok)return
  const now=await response.json()
  if(now.styles!==seen.styles){seen.styles=now.styles;restyle()}
  if(now.pages===seen.pages&&now.others===seen.others){refused='';tell('');return}
  const state=now.pages+now.others
  if(state===refused)return
  if(writing()){tell('A file of this page was saved. It shows once you save what you are writing, or when you refresh.');return}
  // A page that no longer works would take this script along. Say what is wrong instead.
  const page=await fetch(location.href,{headers:{Accept:'text/html','X-By-Itself':'1'}})
  if(!page.ok){refused=state;tell('A saved file does not work yet: '+(await page.text()).slice(0,300));return}
  if(writing())return
  sessionStorage.setItem(places,JSON.stringify([location.href,...scrolling().map(el=>[el.scrollLeft,el.scrollTop])]))
  location.reload()
 }catch{}finally{asking=false}
}
const before=JSON.parse(sessionStorage.getItem(places)||'[]')
sessionStorage.removeItem(places)
if(before[0]===location.href)scrolling().forEach((el,i)=>before[i+1]&&el.scrollTo(...before[i+1]))
setInterval(look,1000)
document.addEventListener('visibilitychange',look)
}

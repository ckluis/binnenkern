// Local-only shell preferences. No CRM data or templates live here.
(()=>{
 const app=document.querySelector('#app'),sidebar=app?.querySelector('workspace-nav')
 if(!sidebar)return
 const toggle=app.querySelector('[data-sidebar]'),mobile=matchMedia('(max-width:899px)')
 function read(k){try{return JSON.parse(localStorage.getItem('bk:'+k))}catch{return null}}
 function store(k,value){try{localStorage.setItem('bk:'+k,JSON.stringify(value))}catch{}}
 function menu(open){
  app.classList.toggle('mobile',mobile.matches&&open)
  app.classList.toggle('collapsed',!mobile.matches&&!open)
  toggle.setAttribute('aria-expanded',String(open))
  if(!mobile.matches)store('collapsed',!open)
 }
 function reset(){menu(!mobile.matches&&!read('collapsed'))}
 toggle.onclick=()=>menu(toggle.getAttribute('aria-expanded')!=='true')
 mobile.onchange=reset;reset()
 document.addEventListener('click',e=>{
  if(!app.classList.contains('mobile')||toggle.contains(e.target)||sidebar.contains(e.target)||e.target.closest('.bk-commands'))return
  menu(false);e.preventDefault();e.stopPropagation()
 },true)
 document.addEventListener('keydown',e=>{
  if(e.key==='Escape')menuIfMobile()

 })
 function menuIfMobile(){if(app.classList.contains('mobile'))menu(false)}
 document.addEventListener('bk-search',menuIfMobile)
 function bookmarks(){
  for(const target of sidebar.querySelectorAll('[data-saved]')){
   const key=target.dataset.saved,items=read(key)||[]
   target.replaceChildren()
   items.forEach(({title,path},i)=>{
    if(!/^\/[a-z]/.test(path))return
    const line=document.querySelector('#saved-link').content.cloneNode(true)
    const link=line.querySelector('a');link.textContent=title;link.href=path
    line.querySelector('button').onclick=()=>{items.splice(i,1);store(key,items);bookmarks()}
    target.append(line)
   })
  }
  const active=new URL(location.href),mount=document.querySelector('script[data-base]')?.dataset
  active.hash=''
  if(mount?.home&&(active.pathname===mount.base||active.pathname===mount.base+'/'))active.pathname=mount.base+mount.home
  for(const link of sidebar.querySelectorAll('a'))link.classList.toggle('current',link.href===active.href)
 }
 bookmarks()
 document.addEventListener('click',e=>{
  const key=e.target.closest('[data-bookmark]')?.dataset.bookmark
  if(!key)return
  const name=key==='pins'?document.querySelector('[outlet] h2')?.textContent:prompt('Name this view')
  if(!name)return
  const path=key==='pins'?new URL(document.querySelector('[data-direct]').href).pathname:location.pathname+location.search
  const items=read(key)||[]
  store(key,items.some(x=>x.path===path)?items.filter(x=>x.path!==path):[...items,{title:name,path}])
  bookmarks()
 })
 document.addEventListener('change',e=>{
  if(e.target.matches('[data-all]'))for(const check of app.querySelectorAll('[name=_rows]'))check.checked=e.target.checked
 })
})()

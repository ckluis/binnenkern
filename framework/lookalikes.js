// A form tells when there is a record like the one somebody writes down. The
// page has an element with data-alike="customers", in the form or beside it,
// with a template for one of them.
;(()=>{
 const waits=new WeakMap(),asked=new WeakMap()
 const boxOf=form=>one('[data-alike]',form)
 const valuesOf=(box,form)=>{
  const out={}
  for(const name of (box.dataset.by||'').split(' ')){
   const field=form.elements[name]
   if(field&&!(field instanceof RadioNodeList)&&field.value)out[name]=field.value
  }
  return out
 }
 function show(box,found){
  const list=one('[data-alike-list]',box),shape=one('template',box)
  list.replaceChildren(...found.map(x=>{
   const row=shape.content.cloneNode(true)
   for(const part of ['title','number','why'])for(const at of all(`[data-${part}]`,row))at.textContent=x[part]
   for(const at of all('a[data-there]',row))at.href=pageBase+x.href
   for(const at of all('a[data-merge]',row)){if(x.merge)at.href=pageBase+x.merge;else at.remove()}
   return row
  }))
  box.hidden=!found.length
 }
 async function look(box,form){
  const values=valuesOf(box,form),text=JSON.stringify(values)
  if(asked.get(box)===text)return
  asked.set(box,text)
  if(text==='{}')return show(box,[])
  const answer=await fetch(service('/api/alike/')+box.dataset.alike,{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({id:Number(box.dataset.id)||0,values})}).catch(()=>null)
  // Without a connection or a right, the form works as if there were none.
  const found=answer?.ok?(await answer.json().catch(()=>({}))).found:null
  if(asked.get(box)===text)show(box,found||[])
 }
 const later=(e,wait)=>{
  const form=e.target.form,box=form&&boxOf(form)
  if(!box||!(box.dataset.by||'').split(' ').includes(e.target.name))return
  clearTimeout(waits.get(form));waits.set(form,setTimeout(()=>look(box,form),wait))
 }
 document.addEventListener('input',e=>later(e,450))
 document.addEventListener('change',e=>later(e,0))
})()

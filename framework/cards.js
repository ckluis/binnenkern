// A table with data-cards="NAME" shows each row as a card where the screen is
// narrow. The heads say how: data-card is number, head, state, amount or plain,
// and data-place the order of the others. A value without one of these stands
// with the name of its column. A table whose heads say nothing starts with its
// first column.
;(()=>{
 const wide='(max-width:640px),(max-width:940px) and (max-height:500px)',narrow=matchMedia(wide),sheet=new CSSStyleSheet()
 document.adoptedStyleSheets=[...document.adoptedStyleSheets,sheet]
 const quoted=text=>'"'+text.replace(/["\\]/g,'\\$&').replace(/\s+/g,' ')+' "'
 const labelOf=head=>head.dataset.label||head.textContent.replace(/[↑↓]\d*/g,'').trim()
 const looks={number:'order:0',state:'order:1;margin-inline-start:auto',head:'order:3;flex:1 1 0;font-weight:570',amount:'order:4;margin-inline-start:auto;font-weight:570;font-variant-numeric:tabular-nums'}
 const open=new Set
 function rulesOf(table){
  const heads=[...(table.tHead?.rows[0]?.cells||[])],name='table[data-cards="'+CSS.escape(table.dataset.cards)+'"]',out=[]
  const plain=!heads.some(x=>x.dataset.card!==undefined)
  let begun=false
  heads.forEach((head,i)=>{
   const pick=one('[data-pick-all]',head),nth=':nth-child('+(i+1)+')',row='>tr:not(:has(>[colspan]))>'+nth
   if(pick)return out.push(name+'>thead>tr>'+nth+':after{content:'+quoted(say('All'))+';position:absolute;inset-inline-start:100%;white-space:nowrap;font-size:13px}')
   if(head.colSpan>1)return
   let slot=head.dataset.card
   if(plain&&!begun&&labelOf(head)){slot='head';begun=true}
   out.push(name+'>:is(tbody,tfoot)'+row+'{'+(looks[slot]||'order:'+(6+(Number(head.dataset.place)||50+i)))+'}')
   // The word for the total stays whole beside many amounts.
   if(slot==='head')out.push(name+'>tfoot'+row+'{flex:none}')
   if(!slot&&labelOf(head))out.push(name+'>tbody'+row+':before{content:'+quoted(labelOf(head))+'}')
   // Below the list each amount needs its name when there are several.
   if(!['number','head'].includes(slot)&&table.tFoot?.rows[0]&&[...table.tFoot.rows[0].cells].filter(x=>x.textContent.trim()).length>2)out.push(name+'>tfoot'+row+':before{content:'+quoted(labelOf(head))+'}')
   if(!head.dataset.name)return
   if(slot)out.push(name+'>tbody>tr[data-card-open]>'+nth+':has(>[data-edit-field]):before{content:'+quoted(labelOf(head))+'}')
   out.push(name+'>tbody>tr[data-card-open][data-edits~="'+CSS.escape(head.dataset.name)+'"]>'+nth+'{display:block!important}')
  })
  return out
 }
 // Without the look of a table, some screen readers forget that it is one.
 const roles=[['table','table'],['thead,tbody,tfoot','rowgroup'],['tr','row'],['th','columnheader'],['td','cell']]
 function named(table){
  if(table.getAttribute('role')==='table'&&!one('tr:not([role])',table))return
  for(const [what,role] of roles)for(const x of what==='table'?[table]:all(what,table))if(x.closest('table')===table&&!x.hasAttribute('role'))x.setAttribute('role',x.scope==='rowgroup'?'cell':role)
 }
 const ready='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M5 12.5l4.5 4.5L19 7.5"/></svg>'
 const pen='<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M4 20l1-4L16.5 4.5a2.1 2.1 0 0 1 3 3L8 19z"/></svg>'
 const namesOf=row=>row.dataset.edits.split(' ').filter(Boolean)
 function pencils(row,table){
  const heads=table.tHead.rows[0].cells,mine=namesOf(row),cells=[...row.cells].filter(x=>mine.includes(heads[x.cellIndex]?.dataset.name))
  if(!cells.length)return
  let holder=one(':scope>.bk-card-edit',row)
  if(!holder){
   const button=document.createElement('button')
   holder=document.createElement('td');holder.className='bk-card-edit';holder.setAttribute('role','cell')
   button.type='button';button.dataset.cardEdit='';button.innerHTML=pen;button.setAttribute('aria-label',say('Edit {1}',(linkIn(row)?.textContent||'').trim()))
   holder.append(button);row.append(holder)
  }
  const on=open.has(row.dataset.for)
  const button=one('button',holder)
  if(button.getAttribute('aria-expanded')!==String(on)){button.setAttribute('aria-expanded',on);button.innerHTML=on?ready:pen}
  row.toggleAttribute('data-card-open',on)
  for(const cell of cells){
   const old=one(':scope>[data-edit-field]',cell)
   if(!on)old?.remove()
   else if(!old){
    const button=document.createElement('button')
    button.type='button';button.dataset.editField='';button.innerHTML=pen;button.setAttribute('aria-label',say('Edit {1}',labelOf(heads[cell.cellIndex])))
    cell.append(button)
   }
  }
 }
 function show(){
  const tables=all('table[data-cards]'),text=tables.length?'@media '+wide+'{'+tables.flatMap(rulesOf).join('\n')+'}':''
  if(sheet.text!==text){sheet.text=text;sheet.replaceSync(text)}
  for(const table of tables){
   if(narrow.matches)named(table)
   if(!table.tHead)continue
   for(const row of all('tr[data-edits]',table))if(row.closest('table')===table){
    if(narrow.matches)pencils(row,table)
    else if(one(':scope>.bk-card-edit',row)){
     one(':scope>.bk-card-edit',row).remove();row.removeAttribute('data-card-open')
     for(const x of all(':scope>td>[data-edit-field]',row))x.remove()
    }
   }
  }
 }
 document.addEventListener('click',e=>{
  const button=e.target.closest?.('[data-card-edit]'),row=button?.closest('tr')
  if(!row)return
  e.preventDefault();e.stopPropagation()
  if(!open.delete(row.dataset.for))open.add(row.dataset.for)
  pencils(row,row.closest('table'))
 },true)
 show()
 narrow.addEventListener('change',show)
 // A page that renews itself brings new rows.
 new MutationObserver(show).observe(document.documentElement,{childList:true,subtree:true})
})()

// Tables in a text. tables.go says how one is kept, and does the same with it
// on the server: what two people do comes together cell by cell.
const cellBreak='\u2028',mostTableRows=300,mostTableColumns=20,gridName=/^[a-z]{4}$/
const inCells=text=>text.replace(/\t/g,' ').replace(/\r\n?|\n/g,cellBreak)
function readGrid(text){
 const [first,...lines]=(text||'').split('\n'),[kind,...names]=first.split('\t')
 if(!names.length||kind!=='head'&&kind!=='plain'||!lines.length)return null
 const g={head:kind==='head',cols:[],right:new Set(),rows:[],cells:{}}
 for(const x of names){
  const name=x.replace(/>$/,'')
  if(!gridName.test(name)||g.cols.includes(name))return null
  g.cols.push(name);if(name!==x)g.right.add(name)
 }
 const seen=new Set()
 for(const line of lines){
  const [name,...cells]=line.split('\t')
  if(!gridName.test(name)||seen.has(name)||cells.length>g.cols.length)return null
  seen.add(name);g.rows.push(name);cells.forEach((x,i)=>{if(x)g.cells[name+g.cols[i]]=x})
 }
 return g
}
const gridText=g=>[[g.head?'head':'plain',...g.cols.map(c=>c+(g.right.has(c)?'>':''))],...g.rows.map(r=>[r,...g.cols.map(c=>g.cells[r+c]||'')])].map(x=>x.join('\t')).join('\n')
const gridCells=g=>g.rows.map(r=>g.cols.map(c=>(g.cells[r+c]||'').replaceAll(cellBreak,'\n')))
function freshName(taken){
 for(;;){let out='';for(let i=0;i<4;i++)out+=String.fromCharCode(97+Math.floor(Math.random()*26));if(!taken.includes(out))return out}
}
function gridOf(cells,head,right=[]){
 const g={head,cols:[],right:new Set(),rows:[],cells:{}}
 for(let i=Math.max(1,...cells.map(x=>x.length));i;i--)g.cols.push(freshName(g.cols))
 g.cols.forEach((c,i)=>{if(right[i])g.right.add(c)})
 for(const line of cells){const r=freshName(g.rows);g.rows.push(r);line.forEach((x,i)=>{x=inCells(x.trim());if(x)g.cells[r+g.cols[i]]=x})}
 return g
}
// tableLeaves gives the paragraphs for some cells: one table, or several when
// they are many.
function tableLeaves(cells,head,right){
 const out=[],most=mostTableColumns
 cells=cells.map(x=>x.slice(0,most))
 const top=head?[cells[0]]:[];let part=[...top],size=0
 const close=()=>{if(part.length>(out.length?top.length:0))out.push({kind:'table',depth:0,checked:false,text:gridText(gridOf(part,head,right))});part=[...top];size=0}
 for(const line of cells.slice(top.length)){
  const n=line.join('').length+line.length+6
  if(part.length>top.length&&(part.length>=mostTableRows||size+n>8000))close()
  part.push(line);size+=n
 }
 close();return out
}
const ruleOfTable=/^\s*\|?\s*:?-+:?\s*(\|\s*:?-+:?\s*)*\|?\s*$/
const barred=line=>{
 const out=['']
 for(const x of line.trim().replace(/^\|/,'').match(/\\\||\||[^|\\]+|\\/g)||[]){if(x==='|')out.push('');else out[out.length-1]+=x==='\\|'?'|':x}
 if(!out.at(-1).trim())out.pop()
 return out.map(x=>x.replace(/<br\s*\/?>/g,'\n'))
}
// tableAt reads a table that starts at a line of plain text, and tells how many
// lines it takes.
function tableAt(lines,i){
 let n=i
 if(/\t/.test(lines[i])){
  while(n<lines.length&&/\t/.test(lines[n]))n++
  return n-i>1?{lines:n-i,leaves:tableLeaves(lines.slice(i,n).map(x=>x.split('\t')),false)}:null
 }
 if(!lines[i].includes('|')||!lines[i+1]?.includes('|')&&!/^\s*\|/.test(lines[i])||!ruleOfTable.test(lines[i+1]||''))return null
 const right=barred(lines[i+1]).map(x=>/[^:]*-:\s*$/.test(x)&&!/^\s*:/.test(x)),cells=[barred(lines[i])]
 for(n=i+2;n<lines.length&&lines[n].includes('|');n++)cells.push(barred(lines[n]))
 const head=cells[0].some(x=>x.trim())||cells.length===1
 return {lines:n-i,leaves:tableLeaves(head?cells:cells.slice(1),head,right)}
}
function markdownOf(g){
 const row=x=>'| '+x.map(y=>y.replace(/\|/g,'\\|').replaceAll('\n','<br>')).join(' | ')+' |',[first,...rest]=gridCells(g)
 return [row(g.head?first:g.cols.map(()=>'')),'| '+g.cols.map(c=>g.right.has(c)?'---:':'---').join(' | ')+' |',...(g.head?rest:[first,...rest]).map(row)].join('\n')
}

function mergedAs(kind,base,theirs,mine){
 if(kind!=='table'||theirs===base||theirs===mine||mine===base)return merged(base,theirs,mine)
 const x=readGrid(theirs),y=readGrid(mine)
 if(!y)return theirs
 if(!x){const r=y.rows.includes('zzzz')?freshName(y.rows):'zzzz';y.rows.push(r);y.cells[r+y.cols[0]]=inCells(theirs);return gridText(y)}
 return gridText(mergedGrid(readGrid(base)||{cols:[],right:new Set(),rows:[],cells:{},head:false},x,y))
}
function mergedGrid(old,theirs,mine){
 const out={head:theirs.head===old.head?mine.head:theirs.head,right:new Set(),cells:{}}
 const wrote=(g,name,column)=>(column?g.rows:g.cols).some(x=>{const at=column?x+name:name+x,text=g.cells[at]||'';return text&&text!==(old.cells[at]||'')&&(column?old.rows:old.cols).includes(x)})
 for(const [part,column] of [['cols',true],['rows',false]]){
  out[part]=mergedNames(old[part],theirs[part],mine[part],(name,there)=>wrote(there?theirs:mine,name,column))
  if(!out[part].length)out[part]=theirs[part]
 }
 for(const c of out.cols){
  if(theirs.right.has(c)===old.right.has(c)&&mine.cols.includes(c)?mine.right.has(c):theirs.right.has(c))out.right.add(c)
  for(const r of out.rows){
   const has=g=>g.rows.includes(r)&&g.cols.includes(c),at=g=>g.cells[r+c]||''
   const text=!has(theirs)?at(mine):!has(mine)?at(theirs):merged(at(old),at(theirs),at(mine))
   if(text)out.cells[r+c]=text
  }
 }
 return out
}
function mergedNames(old,theirs,mine,kept){
 const common=(a,b)=>a.filter(x=>b.includes(x)).join()
 const [first,second]=common(old,mine)===common(mine,old)?[theirs,mine]:[mine,theirs]
 const stays=x=>{const t=theirs.includes(x);return t&&mine.includes(x)||!old.includes(x)||kept(x,t)}
 const out=first.filter(stays)
 second.forEach((x,i)=>{
  if(out.includes(x)||!stays(x))return
  let j=i-1;while(j>=0&&!out.includes(second[j]))j--
  out.splice(j<0?0:out.indexOf(second[j])+1,0,x)
 })
 return out
}

// drawGrid builds a table as the server does.
function drawGrid(g){
 const wide=make('div','bk-wide'),table=make('table','bk-table'),body=make('tbody')
 if(g.head)table.dataset.head=''
 g.rows.forEach((r,i)=>{
  const tr=make('tr');tr.dataset.row=r
  for(const c of g.cols){
   const cell=make(i||!g.head?'td':'th');if(cell.localName==='th')cell.scope='col'
   cell.dataset.col=c;if(g.right.has(c))cell.dataset.right=''
   inlineInto(cell,(g.cells[r+c]||'').replaceAll(cellBreak,'\n'));tr.append(cell)
  }
  body.append(tr)
 })
 table.append(body);wide.append(table);return wide
}
const cellIn=(root,row,col)=>root?.querySelector('tr[data-row="'+row+'"]>[data-col="'+col+'"]')
const fitCell=cell=>{const {text}=readInline(cell);if(!text||text.endsWith('\n'))cell.append(make('br'))}
// showTable brings a table on the page in line, and leaves alone the cell
// somebody writes in as long as it says the same.
function showTable(text,body,x,item){
 const g=readGrid(x.text)
 body.contentEditable='false'
 if(!g){if(body.firstChild?.localName!=='p')body.replaceChildren(make('p','',say('This table is empty.')));return}
 let fresh
 if(item){const box=make('div');box.innerHTML=item.html;fresh=box.firstElementChild}
 if(!fresh?.matches('.bk-wide'))fresh=drawGrid(g)
 for(const cell of all('[data-col]',fresh)){if(text.may)cell.contentEditable='true';fitCell(cell)}
 const shape=JSON.stringify([text.may,g.head,g.cols,[...g.right],g.rows]),old=body.firstElementChild,cell=text.cell?.key===x.key?text.cell:null
 const at=cell&&cell.box?.contains(document.activeElement)&&cell.held(),was=cell?.now.get('cell').text
 if(cell)cell.read(g)
 const back=()=>{
  if(!at||!cell.box)return
  const now=cell.now.get('cell').text,move=p=>({key:'cell',pos:carry(was,now,p.pos)})
  if(document.activeElement!==cell.box)cell.box.focus({preventScroll:true})
  cell.hold({a:move(at.a),b:move(at.b)})
 }
 if(!old||old.shape!==shape){
  const left=old?.scrollLeft;fresh.shape=shape;body.replaceChildren(fresh);if(left)fresh.scrollLeft=left
  if(cell&&!cell.box)text.leaveCell()
  back();tableTools.place();return
 }
 for(const now of all('[data-col]',fresh)){
  const row=now.parentNode.dataset.row,col=now.dataset.col,here=cellIn(old,row,col),words=(g.cells[row+col]||'').replaceAll(cellBreak,'\n'),same=readInline(here).text===words
  if(cell?.box===here){if(!same){cell.draw();back()}}
  else if(!same||item&&here.innerHTML!==now.innerHTML)here.replaceChildren(...now.childNodes)
 }
 tableTools.place()
}

// A cell is a small text of its own with one paragraph. What is written in it
// becomes a change of the table.
class Cell extends Text{
 constructor(owner,box){
  super(null,true)
  Object.assign(this,{owner,about:owner.about,key:owner.keyAt(box),row:box.parentNode.dataset.row,col:box.dataset.col,may:true,ready:true,order:['cell'],now:new Map(),here:'cell'})
  this.read(readGrid(owner.now.get(this.key).text))
 }
 read(g){this.now=new Map([['cell',{key:'cell',kind:'text',depth:0,checked:false,text:(g.cells[this.row+this.col]||'').replaceAll(cellBreak,'\n')}]])}
 get box(){return cellIn(this.owner.block(this.key),this.row,this.col)}
 get root(){return this.box||document.createElement('td')}
 block(){return this.box}
 body(){return this.box}
 keyAt(node){return this.box?.contains(node)?'cell':''}
 has(){return false}
 turn(){}
 deepen(){}
 shortcut(){}
 quiet(change){return this.owner.quiet(change)}
 undo(again){
  const o=this.owner,{key,row,col}=this,g=readGrid(o.now.get(key).text),i=g.rows.indexOf(row),j=g.cols.indexOf(col),k=o.order.indexOf(key)
  again?o.undo(o.future,o.past):o.undo(o.past,o.future)
  // What is taken back may be the cell itself.
  if(document.activeElement===o.root&&o.held()||this.box?.contains(document.activeElement))return
  const now=readGrid(o.now.get(key)?.text)
  if(now)return o.enter(key,now.rows.includes(row)?row:now.rows[Math.min(i,now.rows.length-1)],now.cols.includes(col)?col:now.cols[Math.min(j,now.cols.length-1)],true)
  const near=o.order[Math.min(k,o.order.length-1)]
  o.leaveCell();o.root.focus();o.quiet(()=>o.hold(o.caret(near,o.now.get(near).text.length)))
 }
 point(node,offset){const {text,pos}=readInline(this.box,{node,offset});return {key:'cell',pos:Math.max(0,Math.min(pos,text.length))}}
 draw(){
  const {text}=this.now.get('cell'),box=this.box
  this.quiet(()=>{box.replaceChildren();inlineInto(box,text);if(readInline(box).text!==text)box.textContent=text;fitCell(box)})
 }
 act(change,typing){
  const before=this.now;this.now=new Map(before)
  const caret=change(),{text}=this.now.get('cell')
  if(text!==before.get('cell').text)this.owner.alter(this.key,g=>{g.cells[this.row+this.col]=inCells(text)},typing&&typing+' '+this.row+this.col)
  if(caret&&this.box){if(readInline(this.box).text!==text)this.draw();this.quiet(()=>this.hold(caret))}
 }
 go(rows,cols,end){
  const g=readGrid(this.owner.now.get(this.key).text),r=g.rows[g.rows.indexOf(this.row)+rows],c=g.cols[g.cols.indexOf(this.col)+cols]
  if(!r||!c)return false
  this.owner.enter(this.key,r,c,end);return true
 }
 // next goes on as Tab does. Behind the last cell comes a new row.
 next(step){
  const g=readGrid(this.owner.now.get(this.key).text),i=g.rows.indexOf(this.row)*g.cols.length+g.cols.indexOf(this.col)+step
  if(i<0)return this.owner.leaveTable(this.key,-1)
  if(i>=g.rows.length*g.cols.length){if(g.rows.length>=mostTableRows)return;const r=this.owner.addRow(this.key,g.rows.length);return this.owner.enter(this.key,r,g.cols[0])}
  this.owner.enter(this.key,g.rows[Math.floor(i/g.cols.length)],g.cols[i%g.cols.length],true)
 }
 down(){if(!this.go(1,0,true))this.owner.leaveTable(this.key,1)}
 side(name){
  const h=this.held();if(!h?.single)return false
  if(name==='ArrowLeft'||name==='ArrowRight')return this.edge(h,(name==='ArrowRight')!==mirrored(this.box))
  const r=caretRect(this),b=this.box.getBoundingClientRect(),s=getComputedStyle(this.box)
  return !r||!this.now.get('cell').text||(name==='ArrowUp'?r.top-b.top-parseFloat(s.paddingTop)<r.height*.7:b.bottom-parseFloat(s.paddingBottom)-r.bottom<r.height*.7)
 }
 before(e){
  const type=e.inputType
  if(type==='insertParagraph'){e.preventDefault();return this.down()}
  if(type==='insertLineBreak'){e.preventDefault();return this.write('\n')}
  if(type==='historyUndo'||type==='historyRedo'){e.preventDefault();return this.undo(type==='historyRedo')}
  if(type.startsWith('format')&&!this.own){e.preventDefault();const mark={formatBold:'**',formatItalic:'_',formatStrikeThrough:'~~'}[type];if(mark)this.styled(mark);return}
  if(['insertOrderedList','insertUnorderedList','insertHorizontalRule','insertFromPaste','insertFromDrop','deleteByDrag'].includes(type))e.preventDefault()
 }
 key_(e){
  if(e.isComposing||textMenu.key(e))return
  const mod=e.metaKey||e.ctrlKey,k=e.key.toLowerCase(),done=()=>{e.preventDefault();e.stopPropagation()},arrow=/^Arrow/.test(e.key)
  if(mod&&(k==='z'||k==='y')){done();return this.undo(k==='y'||e.shiftKey)}
  if(mod&&!e.altKey&&!e.shiftKey&&'bie'.includes(k)&&k.length===1){done();return this.styled({b:'**',i:'_',e:'`'}[k])}
  if(mod&&e.shiftKey&&k==='s'){done();return this.styled('~~')}
  if(mod&&k==='k'){const h=this.held();if(h&&!h.single){done();textBar.link(this,h)}return}
  if(mod&&e.shiftKey&&k==='v'){this.raw=true;setTimeout(()=>this.raw=false,500);return}
  if(mod&&e.shiftKey&&arrow){done();return tableTools.move(this.owner,this,{ArrowUp:[-1,0],ArrowDown:[1,0],ArrowLeft:[0,-1],ArrowRight:[0,1]}[keyAlong(e,this.box.closest('.bk-wide'))])}
  if(e.altKey&&e.key==='F10'){done();return tableTools.focus()}
  if(e.key==='Enter'&&mod||e.key==='Escape'){done();return this.owner.leaveTable(this.key,1)}
  if(e.key==='Enter'&&!e.shiftKey){done();return this.down()}
  if(e.key==='Tab'&&!mod&&!e.altKey){done();return this.next(e.shiftKey?-1:1)}
  if(arrow&&!mod&&!e.altKey&&!e.shiftKey&&this.side(e.key)){
   done()
   if(e.key==='ArrowUp')this.go(-1,0,true)||this.owner.leaveTable(this.key,-1)
   else if(e.key==='ArrowDown')this.go(1,0)||this.owner.leaveTable(this.key,1)
   else{const right=keyAlong(e,this.box.closest('.bk-wide'))==='ArrowRight',g=readGrid(this.owner.now.get(this.key).text);this.go(0,right?1:-1,!right)||this.go(right?1:-1,right?1-g.cols.length:g.cols.length-1,!right)||this.owner.leaveTable(this.key,right?1:-1)}
  }
 }
 pasted(e){
  e.preventDefault();e.stopPropagation()
  const data=e.clipboardData,html=data.getData('text/html'),text=data.getData('text/plain').replace(/\r\n?/g,'\n').replace(/\n$/,''),h=this.held()
  if(data.files.length&&!text)return this.owner.addFiles([...data.files],this.key)
  if(this.raw){this.raw=false;return this.write(text)}
  if(h&&!h.single&&/^https?:\/\/[^\s()<>"]+$/.test(text.trim())){h.words=getSelection().toString();return this.link(text,h)}
  const leaves=html&&leavesOf(html)||[]
  let cells=leaves.length===1&&leaves[0].kind==='table'?gridCells(readGrid(leaves[0].text)):!leaves.some(x=>x.text)&&/\t/.test(text)?text.split('\n').map(x=>x.split('\t')):null
  if(!cells||cells.length===1&&cells[0].length===1)return this.write(cells?cells[0][0]:leaves.map(x=>spokenText(x)).join('\n')||text)
  this.owner.fill(this.key,this.row,this.col,cells)
 }
}
// spokenText is a paragraph without what only the framework needs.
const spokenText=x=>x.kind==='table'?gridCells(readGrid(x.text)).map(y=>y.filter(Boolean).join(' | ')).join('\n'):x.text

// What a text does with its tables.
Object.assign(Text.prototype,{
 cellAt(node){const el=(node?.nodeType===1?node:node?.parentElement)?.closest('.bk-table [data-col]');return el&&this.root.contains(el)?el:null},
 // alter changes a table, as one step that can be taken back.
 alter(key,change,typing){this.act(()=>{const g=readGrid(this.now.get(key)?.text);if(!g)return;change(g);this.set(key,{text:gridText(g)})},typing)},
 useCell(box){
  if(this.cell?.box===box)return this.cell
  const old=this.cell;this.cell=new Cell(this,box)
  if(old&&this.now.has(old.key))this.quiet(()=>this.draw(old.key))
  tableTools.show(this);return this.cell
 },
 leaveCell(){
  const old=this.cell;if(!old)return
  this.cell=null;tableTools.hide()
  if(this.now.has(old.key)&&this.block(old.key))this.quiet(()=>this.draw(old.key))
 },
 // enter puts the caret in a cell: the first one unless another is named.
 enter(key,row,col,end){
  const g=readGrid(this.now.get(key)?.text);if(!g)return
  const box=cellIn(this.block(key),row||g.rows[0],col||g.cols[0]);if(!box)return
  box.focus();const cell=this.useCell(box),pos=end?cell.now.get('cell').text.length:0
  this.here=key;this.quiet(()=>cell.hold(cell.caret('cell',pos)))
 },
 leaveTable(key,step){
  const i=this.order.indexOf(key),next=this.order[i+step],x=this.now.get(next)
  if(x?.kind==='table'){const g=readGrid(x.text);if(g)return this.enter(next,step<0?g.rows.at(-1):'',step<0?g.cols.at(-1):'',step<0)}
  this.leaveCell();this.root.focus()
  if(x&&!closedKinds.includes(x.kind))return this.quiet(()=>this.hold(this.caret(next,step<0?x.text.length:0)))
  this.act(()=>this.caret(this.add(step<0?this.order[i-1]||'':key,{}),0))
 },
 addRow(key,at){
  let name;this.alter(key,g=>{name=freshName(g.rows);g.rows.splice(at,0,name)});return name
 },
 // fill puts cells from elsewhere into a table, which grows as needed.
 fill(key,row,col,cells){
  let last
  this.alter(key,g=>{
   const i=g.rows.indexOf(row),j=g.cols.indexOf(col)
   while(g.rows.length<Math.min(i+cells.length,mostTableRows))g.rows.push(freshName(g.rows))
   while(g.cols.length<Math.min(j+Math.max(...cells.map(x=>x.length)),mostTableColumns))g.cols.push(freshName(g.cols))
   cells.forEach((line,y)=>line.forEach((x,z)=>{const r=g.rows[i+y],c=g.cols[j+z];if(r&&c){g.cells[r+c]=inCells(x.trim());last=[r,c]}}))
  })
  if(last)this.enter(key,...last,true)
 }
})
const cellEvents={
 beforeinput:(cell,e)=>cell.before(e),keydown:(cell,e)=>cell.key_(e),paste:(cell,e)=>cell.pasted(e),
 input(cell){cell.owner.telling();const list=cell.owner.watcher.takeRecords();if(list.length)cell.owner.noticed(list);textMenu.look(cell)},
 compositionstart(cell){cell.owner.composing=cell.composing=true},
 compositionend(cell){const o=cell.owner;o.composing=cell.composing=false;o.watcher.takeRecords();cell.typed('cell');const kept=o.kept;o.kept=null;for(const [x,sent] of kept||[])o.take(x,sent)}
}

// The buttons of a table stand above it while somebody is in one of its cells.
const tableTools={box:null,text:null,
 show(text){
  this.text=text
  if(!this.box){
   const box=this.box=make('div','bk-table-bar bk-float');box.setAttribute('role','toolbar');box.setAttribute('aria-label',say('Table'))
   const add=(label,run,menu)=>{const b=make('button','',label);b.type='button';b.onpointerdown=e=>e.preventDefault();b.onclick=()=>run(b);if(menu)b.setAttribute('aria-haspopup','menu');box.append(b);return b}
   add(say('Row'),b=>this.menu(b,this.rowMenu()),true);add(say('Column'),b=>this.menu(b,this.columnMenu()),true)
   this.heading=add(say('Heading'),()=>{const c=this.text.cell;this.text.alter(c.key,g=>{g.head=!g.head});this.back()})
   add('Delete',()=>{const t=this.text,k=t.cell.key;t.leaveTable(k,1);t.act(()=>{t.remove(k)})}).setAttribute('aria-label',say('Delete this table'))
   box.onkeydown=e=>{const list=all('button',box),i=list.indexOf(document.activeElement);if(e.key==='Escape'){e.preventDefault();e.stopPropagation();this.back()}else if(e.key==='ArrowLeft'||e.key==='ArrowRight'){e.preventDefault();list.at((i+(keyAlong(e)==='ArrowRight'?1:-1))%list.length).focus()}}
   this.more=[[say('Add a column'),'bk-table-more'],[say('Add a row'),'bk-table-more']].map(([label,name],i)=>{const b=make('button',name,'+');b.type='button';b.tabIndex=-1;b.dataset.at=i?'below':'beside';b.title=label;b.setAttribute('aria-label',label);b.onpointerdown=e=>e.preventDefault();b.onclick=()=>this.grow(!i);return b})
  }
  const home=text.root.closest('dialog')||document.body
  for(const el of [this.box,...this.more])if(el.parentNode!==home)home.append(el)
  this.place()
 },
 hide(){this.pop?.();this.box?.remove();this.more?.forEach(x=>x.remove());this.text=null},
 focus(){one('button',this.box)?.focus()},
 back(){const c=this.text?.cell;if(c)this.text.enter(c.key,c.row,c.col,true)},
 place(){
  const cell=this.text?.cell,table=cell?.box?.closest('.bk-wide');if(!table)return
  const r=table.getBoundingClientRect(),w=this.box.offsetWidth,h=this.box.offsetHeight,g=readGrid(this.text.now.get(cell.key).text),seen=r.bottom>0&&r.top<innerHeight
  this.heading.setAttribute('aria-pressed',String(!!g?.head))
  for(const el of [this.box,...this.more])el.style.visibility=seen?'':'hidden'
  this.box.style.left=(mirrored(table)?Math.min(innerWidth-8-w,Math.max(r.left,8)):Math.max(8,Math.min(r.right,innerWidth-8)-w))+'px';this.box.style.top=Math.max(8,Math.min(r.top-h-6,r.bottom-h))+'px'
  const [beside,below]=this.more
  Object.assign(beside.style,{left:(mirrored(table)?Math.max(2,r.left-24):Math.min(r.right+4,innerWidth-24))+'px',top:r.top+'px',height:r.height+'px'})
  Object.assign(below.style,{left:r.left+'px',top:r.bottom+4+'px',width:Math.min(r.width,innerWidth-r.left)+'px'})
 },
 grow(column){
  const {text}=this,c=text.cell;if(!c)return
  const g=readGrid(text.now.get(c.key).text)
  this.insert(column,g[column?'cols':'rows'].length)
 },
 insert(column,at){
  const {text}=this,c=text.cell,part=column?'cols':'rows',most=column?mostTableColumns:mostTableRows
  let name
  if(readGrid(text.now.get(c.key).text)[part].length>=most)return notice(column?say('A table has up to {1} columns',most):say('A table has up to {1} rows',most))
  text.alter(c.key,g=>{name=freshName(g[part]);g[part].splice(at,0,name)})
  text.enter(c.key,column?c.row:name,column?name:c.col)
 },
 move(text,cell,[rows,cols]){
  const {row,col,key}=cell,h=cell.held()
  text.alter(key,g=>{for(const [part,name,step] of [['rows',row,rows],['cols',col,cols]]){const i=g[part].indexOf(name),j=i+step;if(step&&j>=0&&j<g[part].length)g[part].splice(j,0,...g[part].splice(i,1))}})
  if(h&&text.cell)text.cell.hold(h)
 },
 remove(column){
  const {text}=this,c=text.cell,part=column?'cols':'rows',g=readGrid(text.now.get(c.key).text),i=g[part].indexOf(column?c.col:c.row)
  if(g[part].length===1){const k=c.key;text.leaveTable(k,1);return text.act(()=>{text.remove(k)})}
  const next=g[part][i+1]||g[part][i-1]
  text.enter(c.key,column?c.row:next,column?next:c.col,true)
  text.alter(c.key,g=>{const [name]=g[part].splice(i,1);for(const at of Object.keys(g.cells))if(at.slice(column?4:0,column?8:4)===name)delete g.cells[at];g.right.delete(name)})
 },
 rowMenu(){
  const c=this.text.cell,g=readGrid(this.text.now.get(c.key).text),i=g.rows.indexOf(c.row),go=step=>()=>this.move(this.text,c,[step,0])
  return [[say('Add above'),'',()=>this.insert(false,i)],[say('Add below'),'',()=>this.insert(false,i+1)],i>0&&[say('Move up'),'',go(-1)],i<g.rows.length-1&&[say('Move down'),'',go(1)],[say('Delete row'),'',()=>this.remove(false)]]
 },
 columnMenu(){
  const c=this.text.cell,g=readGrid(this.text.now.get(c.key).text),i=g.cols.indexOf(c.col),right=g.right.has(c.col),go=step=>()=>this.move(this.text,c,[0,step])
  const sort=down=>()=>this.text.alter(c.key,g=>{
   const top=g.head?g.rows.splice(0,1):[],value=r=>plainInline(g.cells[r+c.col]||''),number=x=>/\d/.test(x)?Number(x.replace(/[^\d.,-]/g,'').replace(/,(?=\d{3}\b)/g,'').replace(',','.')):NaN
   g.rows.sort((a,b)=>{const x=value(a),y=value(b);if(!x||!y)return !x-!y;const n=number(x)-number(y);return (isNaN(n)?x.localeCompare(y,undefined,{numeric:true}):n)*(down?-1:1)})
   g.rows.unshift(...top)
  })
  return [[say('Add to the left'),'',()=>this.insert(true,i)],[say('Add to the right'),'',()=>this.insert(true,i+1)],i>0&&[say('Move left'),'',go(-1)],i<g.cols.length-1&&[say('Move right'),'',go(1)],
   [say('Sort upwards'),'',sort(false)],[say('Sort downwards'),'',sort(true)],[right?say('Put on the left'):say('Put on the right'),'',()=>this.text.alter(c.key,g=>{right?g.right.delete(c.col):g.right.add(c.col)})],[say('Delete column'),'',()=>this.remove(true)]]
 },
 menu(button,items){
  this.pop?.()
  const pop=make('div','bk-suggest bk-float bk-text-actions');pop.setAttribute('role','menu')
  const out=e=>{if(!pop.contains(e.target))leave()},leave=this.pop=()=>{pop.remove();this.pop=null;removeEventListener('pointerdown',out,true)}
  for(const [label,hint,run] of items.filter(Boolean)){const b=make('button');b.type='button';b.setAttribute('role','menuitem');b.append(make('span','',label),make('small','',hint));b.onpointerdown=e=>e.preventDefault();b.onclick=()=>{leave();this.back();run()};pop.append(b)}
  pop.onkeydown=e=>{const list=all('button',pop),i=list.indexOf(document.activeElement);if(e.key==='Escape'){e.preventDefault();e.stopPropagation();leave();this.back()}else if(e.key==='ArrowDown'||e.key==='ArrowUp'){e.preventDefault();list.at((i+(e.key==='ArrowDown'?1:-1))%list.length).focus()}}
  addEventListener('pointerdown',out,true);float(this.text,pop,button.getBoundingClientRect())
  if(button.matches(':focus-visible'))one('button',pop).focus({preventScroll:true})
 }}
document.addEventListener('scroll',()=>tableTools.place(),{capture:true,passive:true})
window.addEventListener('resize',()=>tableTools.place())

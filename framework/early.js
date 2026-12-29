// Loaded before the page shows, because the rest of the scripts come after it.
// On a slow connection somebody can type a message and press Enter before those
// are there. That message is sent as soon as they are, and not left behind.
{
const early=globalThis.bkEarly={held:null,over:false}
document.addEventListener('input',e=>{if(!early.over)e.target.form?.setAttribute('data-dirty','')})
document.addEventListener('keydown',e=>{
 if(early.over||e.key!=='Enter'||e.shiftKey||e.metaKey||e.ctrlKey||e.altKey||e.isComposing||!e.target.matches?.('textarea[data-enter]')||matchMedia('(pointer:coarse)').matches)return
 e.preventDefault()
 if(e.target.value.trim())early.held=e.target
})
// Whoever goes on typing has a new line, and sends it themselves.
document.addEventListener('beforeinput',e=>{
 const area=early.held
 if(early.over||!area||e.target!==area)return
 early.held=null;area.setRangeText('\n',area.selectionStart,area.selectionEnd,'end')
})
}

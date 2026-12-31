// Loaded before the page shows, because the rest of the scripts come after it.
// On a slow connection somebody can type a message and press Enter before those
// are there. That message is sent as soon as they are, and not left behind.
// The same goes for a choice in a form that the server draws again after it.
// Other forms react in ways that could undo what somebody typed since.
{
const early=globalThis.bkEarly={held:null,saved:null,chosen:new Set,over:false}
document.addEventListener('input',e=>{
 if(early.over)return
 e.target.form?.setAttribute('data-dirty','')
 if(e.target.matches?.('[data-rule-part],[data-rule-part] input,[data-own-rules] input,[data-layout] input,[data-layout] select'))early.chosen.add(e.target)
})
// Those forms send a summary that the scripts keep. Saving waits for them.
document.addEventListener('submit',e=>{
 if(early.over||!e.target.matches?.('[data-rule],[data-layout]')&&!e.target.querySelector?.('[data-own-rules]'))return
 e.preventDefault();early.saved=[e.target,e.submitter]
})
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

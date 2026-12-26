document.querySelector('[data-print]')?.addEventListener('click',()=>print())
document.querySelector('[data-goto]')?.addEventListener('change',e=>location.assign(e.target.value))

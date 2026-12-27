// Keeps the pages that work without a connection. The network always goes
// first, so nobody sees an old page while the server answers.
self.addEventListener('install',()=>self.skipWaiting())
self.addEventListener('activate',e=>e.waitUntil(self.clients.claim()))
self.addEventListener('fetch',e=>{
 const r=e.request,u=new URL(r.url),page=r.mode==='navigate'
 if(r.method!=='GET'||u.origin!==self.location.origin||!page&&!['script','style','font','image'].includes(r.destination))return
 e.respondWith(answer(r,page?u.pathname:u.pathname+u.search,page))
})
async function answer(r,path,page){
 const kept=await caches.match(path,{ignoreVary:true}).catch(()=>undefined)
 if(!kept)return fetch(r)
 let timer
 // A connection that hangs is no connection.
 const late=new Promise(done=>{timer=setTimeout(done,page?8000:12000,kept)})
 const net=fetch(r).then(x=>[502,503,504].includes(x.status)?kept:x,()=>kept)
 return Promise.race([net,late]).finally(()=>clearTimeout(timer))
}

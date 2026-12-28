(() => {
 const main=()=>document.querySelector("main[data-wall]"), status=()=>document.getElementById("updates");
 if(!status()||location.pathname==="/oauth/consent")return;let dirty=false,pending=false,generation=0;const note=t=>status().textContent=t;
 async function responseError(r){const doc=new DOMParser().parseFromString(await r.text(),"text/html");return doc.querySelector("[data-wall-error]")?.textContent.trim()||"Request failed ("+r.status+")"}
 async function navigate(url,push=true,force=false){
  if(!force&&dirty){note("New activity. Finish your edit, then reload.");return}const n=++generation;
  try{const r=await fetch(url,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});if(new URL(r.url).pathname==="/login"){location.assign("/login");return}if(!r.ok){if(force){location.assign(url);return}throw Error(await responseError(r))};const doc=new DOMParser().parseFromString(await r.text(),"text/html"),next=doc.querySelector("main[data-wall]");if(!next||n!==generation||(!force&&dirty))return;main().replaceWith(next);document.title=next.dataset.title+" · Wall";if(push)history.pushState({},"",url);dirty=false;note("")}catch(e){note(e.message)}
 }
 document.addEventListener("input",e=>{if(e.target.closest("form[data-async]"))dirty=true});
 document.addEventListener("click",e=>{const a=e.target.closest("a[data-nav]");if(!a||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0)return;e.preventDefault();if(dirty&&!confirm("Discard unsaved edit?"))return;dirty=false;navigate(a.href,true,true)});
 document.addEventListener("submit",async e=>{const f=e.target;if(f.matches("form[data-search]")){e.preventDefault();const u=new URL(f.action);u.search=new URLSearchParams(new FormData(f));navigate(u.href,true,true);return}if(!f.matches("form[data-async]"))return;e.preventDefault();try{const r=await fetch(f.action,{method:"POST",body:new FormData(f),credentials:"same-origin"});if(!r.ok)throw Error(await responseError(r));dirty=false;navigate(r.url,r.url!==location.href,true)}catch(e){note(e.message)}});
 window.addEventListener("popstate",()=>{dirty=false;navigate(location.href,false,true)});
 let reconnect;function connect(){const u=new URL("/ws",location.href);u.protocol=location.protocol==="https:"?"wss:":"ws:";const ws=new WebSocket(u);let beat;ws.onopen=()=>{beat=setInterval(()=>ws.readyState===1&&ws.send("ping"),20000)};ws.onmessage=e=>{const ids=JSON.parse(e.data).ids,id=main().id;if(id==="wall-agents"||(!ids.includes("wall-content")&&!ids.includes(id)))return;if(dirty){note("New activity. Finish your edit, then reload.");return}if(!pending){pending=true;setTimeout(()=>{pending=false;navigate(location.href,false)},250)}};ws.onclose=()=>{clearInterval(beat);clearTimeout(reconnect);reconnect=setTimeout(connect,5000)}}connect();
})();


(() => {
 const main=()=>document.querySelector("main[data-wall]"), status=()=>document.getElementById("updates");
 if(!status()||location.pathname==="/oauth/consent")return;
 let dirty=false,generation=1,pending=null,socket=null,subscribed=null;
 const dirtyForms=new Set();
 let opening=false,readOpening=Promise.resolve();
 function maybeReadOpenedCard(){
  if(!opening||document.visibilityState!=="visible")return;
  opening=false;
  const card=main()?.dataset.card,header=main()?.querySelector(".card-header");
  if(!card||!header||header.dataset.unread!=="true")return;
  const form=new URLSearchParams({csrf:header.dataset.readCsrf,read_state:"opened",through:header.dataset.readThrough});
  readOpening=fetch("/cards/"+card+"/read",{method:"POST",body:form,credentials:"same-origin"}).then(r=>{if(!r.ok)note("Could not mark opened card as read.")}).catch(()=>note("Could not mark opened card as read."));
 }
 function openedCard(){opening=Boolean(main()?.dataset.card);maybeReadOpenedCard()}
 document.addEventListener("visibilitychange",maybeReadOpenedCard);
 const note=t=>status().textContent=t, route=()=>location.pathname+location.search;
 function subscription(){
  const path=location.pathname==="/"||location.pathname==="/guidance"||/^\/cards\/[a-f0-9]{32}$/.test(location.pathname)?route():"";
  subscribed={path,generation};
  if(socket?.readyState===WebSocket.OPEN)socket.send(JSON.stringify({type:"subscribe",...subscribed}));
 }
 function replace(html){
  const doc=new DOMParser().parseFromString(html,"text/html"),next=doc.querySelector("main[data-wall]");
  if(!next)return false;
  main().replaceWith(next);document.title=next.dataset.title+" · Wall";dirty=false;dirtyForms.clear();pending=null;note("");return true;
 }
 function offer(event){
  pending=event;note("New activity. ");
  const button=document.createElement("button");button.type="button";button.textContent="Apply update";
  button.addEventListener("click",()=>{if(dirty&&!confirm("Discard unsaved edit?"))return;if(pending&&pending.generation===generation&&pending.path===route())replace(pending.html)});
  status().append(button);
 }
 async function responseError(r){const doc=new DOMParser().parseFromString(await r.text(),"text/html");return doc.querySelector("[data-wall-error]")?.textContent.trim()||"Request failed ("+r.status+")"}
 async function navigate(url,push=true,force=false,opened=true){
  if(!force&&dirty){note("Finish your edit before navigating.");return}
  const n=++generation;pending=null;
  try{
   const r=await fetch(url,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(new URL(r.url).pathname==="/login"){location.assign("/login");return}
   if(!r.ok){if(force){location.assign(url);return}throw Error(await responseError(r))}
   const html=await r.text();if(n!==generation||(!force&&dirty))return;
   if(!replace(html))return;if(push)history.pushState({},"",url);subscription();if(opened)openedCard();
  }catch(e){note(e.message);subscription()}
 }
 document.addEventListener("input",e=>{const f=e.target.closest("main form");if(f){dirty=true;dirtyForms.add(f)}});
 document.addEventListener("change",e=>{const f=e.target.closest("main form");if(f){dirty=true;dirtyForms.add(f)}});
 document.addEventListener("click",e=>{const a=e.target.closest("a[data-nav]");if(!a||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0)return;e.preventDefault();if(dirty&&!confirm("Discard unsaved edit?"))return;const menu=a.closest("details.account-menu");if(menu)menu.open=false;dirty=false;dirtyForms.clear();navigate(a.href,true,true)});
 document.addEventListener("submit",async e=>{
  const f=e.target;
  if(f.matches("form[data-search]")){e.preventDefault();const u=new URL(f.action);u.search=new URLSearchParams(new FormData(f));navigate(u.href,true,true);return}
  if(!f.matches("form[data-async]"))return;
  e.preventDefault();if(f.matches('form[action$="/read"]'))await readOpening;if(f.closest(".card-header")&&[...dirtyForms].some(other=>other!==f)&&!confirm("Discard other unsaved edits?"))return;dirty=true;
  try{const r=await fetch(f.action,{method:"POST",body:new FormData(f,e.submitter),credentials:"same-origin"});if(!r.ok)throw Error(await responseError(r));dirty=false;dirtyForms.clear();navigate(r.url,r.url!==location.href,true,false)}catch(e){note(e.message)}
 });
 function closeCardMenu(menu){
  for(const f of menu.querySelectorAll("form")){f.reset();dirtyForms.delete(f)}
  dirty=dirtyForms.size>0;menu.open=false;menu.querySelector("summary").focus();
 }
 document.addEventListener("click",e=>{const button=e.target.closest("[data-close-card-menu]");if(button){e.preventDefault();closeCardMenu(button.closest("details.card-menu"))}});
 document.addEventListener("keydown",e=>{if(e.key!=="Escape")return;const menu=e.target.closest("details.card-menu[open]");if(menu){e.preventDefault();closeCardMenu(menu)}});
 window.addEventListener("popstate",()=>{dirty=false;dirtyForms.clear();navigate(location.href,false,true)});
 let reconnect;
 function connect(){
  const u=new URL("/ws",location.href);u.protocol=location.protocol==="https:"?"wss:":"ws:";
  const ws=new WebSocket(u);socket=ws;let beat;
  ws.onopen=()=>{subscription();beat=setInterval(()=>ws.readyState===1&&ws.send("ping"),20000)};
  ws.onmessage=e=>{
   if(socket!==ws)return;
   let event;try{event=JSON.parse(e.data)}catch{return}
   if(event.type==="heartbeat"||!subscribed||event.generation!==generation||event.path!==route()||event.path!==subscribed.path)return;
   if(event.type==="fragment_error"){note("Cannot refresh this view live. Reload when ready.");return}
   if(event.type!=="fragment"||typeof event.html!=="string")return;
   if(dirty)offer(event);else replace(event.html);
  };
  ws.onclose=()=>{clearInterval(beat);clearTimeout(reconnect);reconnect=setTimeout(connect,5000)};
 }
 connect();
 openedCard();
})();

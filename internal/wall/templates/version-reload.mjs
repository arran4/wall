// A server restart does not necessarily require new browser assets. Only a
// verified version mismatch qualifies, and never interrupt local work to
// automatically reload. /healthz is public even after version-bound login
// sessions have been invalidated, and exposes no account information.
export function protectedDOM(doc){
 const active=doc.activeElement;
 if(active?.matches("input:not([type=button]):not([type=submit]):not([type=reset]),textarea,select,[contenteditable=true]")||active?.isContentEditable)return true;
 const selection=doc.getSelection?.();
 if(selection&&!selection.isCollapsed)return true;
 if(doc.querySelector("dialog[open],details[data-dialog-editor][open],[data-local-menu][open],details.footer-menu[open],details.account-menu[open],details.queue-query-picker[open]"))return true;
 // A failed or not-yet-applied search can remain edited even after blur.
 for(const field of doc.querySelectorAll("form[data-search] input:not([type=hidden]),form[data-search] textarea")){
  if(field.value!==field.defaultValue)return true;
 }
 return false;
}

export function installVersionReload({version,protectedState,doc=document,request=fetch,reload=()=>location.reload()}){
 let pendingVersion="",checking=false,reloading=false,timer=null;
 function tryReload(){
  if(!pendingVersion||reloading)return false;
  if(doc.visibilityState!=="visible"||protectedState())return false;
  reloading=true;
  clearInterval(timer);
  reload();
  return true;
 }
 function showNotice(){
  if(doc.getElementById("wall-version-notice"))return;
  const notice=doc.createElement("div"),text=doc.createElement("span"),button=doc.createElement("button");
  notice.id="wall-version-notice";notice.className="updates-bar";notice.setAttribute("role","status");
  text.textContent="Wall has been updated. This page will reload when local work is clear. Save or copy unsent work first; the upgrade may require signing in again.";
  button.type="button";button.textContent="Reload now";
  button.addEventListener("click",()=>{
   if(reloading)return;
   if(protectedState()&&!globalThis.confirm("Reload now? Unsent edits, including drafts on other cards, may be lost. Save or copy them before proceeding."))return;
   reloading=true;clearInterval(timer);timer=null;reload();
   // The existing beforeunload warning may still be cancelled (e.g. a
   // staged file). If this old document survives, release the manual
   // attempt latch and resume waiting; never strand the Retry button.
   setTimeout(()=>{
    reloading=false;
    if(pendingVersion&&!timer)timer=setInterval(tryReload,500);
   },1000);
  });
  notice.append(text," ",button);doc.querySelector("#updates").after(notice);
 }
 async function check(){
  if(!version||checking||pendingVersion||reloading)return;
  checking=true;
  try{
   const r=await request("/healthz",{cache:"no-store",credentials:"omit",redirect:"error"});
   const remote=r.ok?r.headers.get("X-Wall-Version"):"";
   if(!remote||remote===version)return;
   pendingVersion=remote;
   if(!tryReload()){
    showNotice();
    timer=setInterval(tryReload,500);
   }
  }catch{/* Offline or unavailable is not proof of changed assets. */}
  finally{checking=false}
 }
 doc.addEventListener("visibilitychange",()=>{if(doc.visibilityState==="visible"){tryReload();check()}});
 globalThis.addEventListener?.("focus",check);
 return {check,pending:()=>Boolean(pendingVersion),tryReload};
}

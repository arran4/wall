// Same-origin image attachments only. Pan/zoom follows the project's blog
// viewer: scale around the pointer, pointer capture and two-pointer pinch.
export function attachmentImageURL(raw, origin) {
 try {
  const u=new URL(raw,origin);
  if(u.origin!==origin||u.username||u.password||u.search||u.hash||!/^\/(images|attachments)\/[a-f0-9]{32}$/.test(u.pathname))return null;
  return u;
 } catch {return null}
}
export function zoomAround(scale,x,y,factor,px=0,py=0) {
 const next=Math.min(32,Math.max(.01,scale*factor)),ratio=next/scale;
 return {scale:next,x:px-(px-x)*ratio,y:py-(py-y)*ratio};
}
export function quarterTurn(turns, delta) {return ((turns+delta)%4+4)%4}
export function fitImageScale(viewWidth,viewHeight,width,height,turns=0){
 if(turns%2)[width,height]=[height,width];
 if(!width||!height||!viewWidth||!viewHeight)return 1;
 return Math.min(32,viewWidth/width,viewHeight/height);
}
export function measurePointers(pointers) {
 const p=[...pointers.values()];
 if(!p.length)return null;
 if(p.length===1)return {...p[0],d:0};
 return {x:(p[0].x+p[1].x)/2,y:(p[0].y+p[1].y)/2,d:Math.hypot(p[0].x-p[1].x,p[0].y-p[1].y)};
}
// The browser normally restores the opener synchronously. A delayed
 // close event is only a fallback for lost focus, not authority to steal
 // focus from a control the user has subsequently chosen.
export function restoreViewerFocus(doc,dialog,trigger){
 if(dialog.open)return false;
 const active=doc.activeElement;
 if(active?.isConnected&&active!==doc.body&&active!==doc.documentElement&&!dialog.contains(active))return false;
 const target=trigger?.isConnected?trigger:doc.querySelector("a.brand");
 target?.focus({preventScroll:true});
 return Boolean(target);
}
export function installImageViewer(doc) {
 if(typeof HTMLDialogElement==="undefined"||!HTMLDialogElement.prototype.showModal)return;
 const dialog=doc.querySelector("#wall-image-viewer");
 if(!dialog)return;
 const stage=dialog.querySelector(".image-stage"),image=stage.querySelector("img"),status=dialog.querySelector("[data-image-status]");
 const title=dialog.querySelector("#wall-image-title"),original=dialog.querySelector("[data-image-original]"),download=dialog.querySelector("[data-image-download]");
 let scale=1,x=0,y=0,turns=0,fitMode=true,trigger=null,generation=0,gesture=null;
 const pointers=new Map();
 const local=el=>attachmentImageURL(el.getAttribute("src"),location.origin);
 const linkFor=el=>{const a=el.closest("a[href]");return a&&a.href===local(el)?.href?a:null};
 function equip(root){
  if(!(root instanceof Element))return;
  const images=root.matches(".post img,[data-card-evidence] img,[data-card-reference-body] img")?[root]:root.querySelectorAll(".post img,[data-card-evidence] img,[data-card-reference-body] img");
  for(const el of images){
   if(!local(el))continue;
   if(el.dataset.wallPreviewEquipped!==undefined)continue;
   el.dataset.wallPreviewEquipped="";
   let control=linkFor(el)||el;
   const anchor=el.closest("a[href]");
   if(anchor&&control===el){
    control=doc.createElement("button");control.type="button";control.textContent="View image";
    control.imageAttachment=el;anchor.after(control);
   }
   control.dataset.wallViewImage="";
   control.setAttribute("aria-haspopup","dialog");
   if(control===el){el.tabIndex=0;el.setAttribute("role","button");el.setAttribute("aria-label","View image: "+(el.alt||"attachment"))}
  }
 }
 equip(doc.body);
 new MutationObserver(records=>{for(const record of records)for(const added of record.addedNodes)equip(added)}).observe(doc.body,{childList:true,subtree:true});
 function transform(){
  image.style.transform="translate("+x+"px,"+y+"px) scale("+scale+") rotate("+(turns*90)+"deg)";
  status.textContent=Math.round(scale*100)+"% · "+image.naturalWidth+" × "+image.naturalHeight+" · "+(turns*90)+"°";
 }
 function reset(fit=true){
  fitMode=fit;x=y=0;scale=fit?fitImageScale(stage.clientWidth,stage.clientHeight,image.naturalWidth,image.naturalHeight,turns):1;transform();
 }
 function rotate(delta){turns=quarterTurn(turns,delta);if(fitMode)reset(true);else transform()}
 function zoom(factor,px=0,py=0){({scale,x,y}=zoomAround(scale,x,y,factor,px,py));fitMode=false;transform()}
 function open(el,control){
  const u=local(el);if(!u||dialog.open)return;
  turns=0;trigger=control;title.textContent=el.alt||"Image attachment";image.alt=el.alt;
  original.href=u.href;download.href=u.href;
  if(u.pathname.startsWith("/attachments/"))download.href=u.href+"?download=1";
  const id=++generation;image.onload=()=>{if(id===generation)reset(true)};
  image.onerror=()=>{if(id===generation)status.textContent="Unable to load image. Open the original link."};
  control.focus({preventScroll:true});dialog.showModal();reset(true);image.src=u.href;stage.focus();
 }
 function activate(e){
  const control=e.target.closest("[data-wall-view-image]");if(!control||e.ctrlKey||e.altKey||e.metaKey||e.shiftKey)return;
  if(e.type==="click"&&e.button!==0)return;
  if(e.type==="keydown"&&control.tagName==="A")return;
  if(e.type==="keydown"&&e.key!=="Enter"&&e.key!==" ")return;
  const el=control.imageAttachment||(control.tagName==="IMG"?control:control.querySelector("img"));
  if(!el||!local(el))return;e.preventDefault();open(el,control);
 }
 doc.addEventListener("click",activate);doc.addEventListener("keydown",activate);
 function act(action){
  switch(action){
  case "in":zoom(1.25);break;case "out":zoom(.8);break;
  case "fit":reset(true);break;case "actual":reset(false);break;
  case "rotate-left":rotate(-1);break;case "rotate-right":rotate(1);break;
  case "close":dialog.close();break;
  }
 }
 for(const b of dialog.querySelectorAll("[data-image-action]"))b.addEventListener("click",()=>act(b.dataset.imageAction));
 stage.addEventListener("wheel",e=>{e.preventDefault();const r=stage.getBoundingClientRect();zoom(Math.exp(-e.deltaY*.0015),e.clientX-r.left-r.width/2,e.clientY-r.top-r.height/2)},{passive:false});
 stage.addEventListener("pointerdown",e=>{if(e.pointerType==="mouse"&&e.button!==0)return;
  // Panning is a pointer gesture, not native text/drag selection.
  e.preventDefault();stage.focus({preventScroll:true});stage.setPointerCapture(e.pointerId);pointers.set(e.pointerId,{x:e.clientX,y:e.clientY});gesture=measurePointers(pointers)});
 stage.addEventListener("pointermove",e=>{
  if(!pointers.has(e.pointerId))return;
  pointers.set(e.pointerId,{x:e.clientX,y:e.clientY});const next=measurePointers(pointers);
  if(gesture&&next){x+=next.x-gesture.x;y+=next.y-gesture.y;fitMode=false;
   if(next.d&&gesture.d){const r=stage.getBoundingClientRect();zoom(next.d/gesture.d,next.x-r.left-r.width/2,next.y-r.top-r.height/2)}else transform()
  }
  gesture=next;
 });
 for(const ev of ["pointerup","pointercancel","lostpointercapture"])stage.addEventListener(ev,e=>{pointers.delete(e.pointerId);gesture=measurePointers(pointers)});
 stage.addEventListener("keydown",e=>{
  if(e.ctrlKey||e.altKey||e.metaKey)return;
  const action=e.key.toLowerCase()==="r"?(e.shiftKey?"rotate-left":"rotate-right"):{"+":"in","=":"in","-":"out","f":"fit","0":"actual"}[e.key.toLowerCase()];
  if(action){e.preventDefault();act(action);return}
  const delta={"ArrowLeft":[40,0],"ArrowRight":[-40,0],"ArrowUp":[0,40],"ArrowDown":[0,-40]}[e.key];
  if(delta){e.preventDefault();x+=delta[0];y+=delta[1];fitMode=false;transform()}
 });
 dialog.addEventListener("close",()=>{if(dialog.open)return;generation++;pointers.clear();gesture=null;image.removeAttribute("src");restoreViewerFocus(doc,dialog,trigger);trigger=null});
 // The available stage also changes when the toolbar or footer wraps.
 const refit=()=>{if(dialog.open&&fitMode&&image.naturalWidth)reset(true)};
 if(typeof ResizeObserver!=="undefined")new ResizeObserver(refit).observe(stage);
 else window.addEventListener("resize",refit);
}


// Install post controls before SPA navigation or live discussion fragments.
import "./post-blocks.mjs";
import { installImageViewer } from "./image-viewer.mjs";
import { installChipEditor } from "./chip-editor.mjs";
import { patchDiscussion, patchQueue, sameServerFragment, rememberDiscussion } from "./discussion-fragments.mjs";
import { installAttachmentEditor, submitAttachmentEditor } from "./attachment-editor.mjs";
(() => {
 const main=()=>document.querySelector("main[data-wall]"), status=()=>document.getElementById("updates");
 if(!status()||location.pathname==="/oauth/consent")return;
 rememberDiscussion(main());
 let explicitPostAnchor="";
 function openPostAnchor(){
  const hash=location.hash;explicitPostAnchor=hash;if(hash==="#reply"){const composer=document.querySelector("details#reply");if(composer)composer.open=true;return}if(!/^#post-[0-9]+$/.test(hash))return;
  const post=document.getElementById(hash.slice(1));
  if(post?.matches("details.resolved-post"))post.open=true;
  post?.scrollIntoView({block:"nearest"});
 }
 window.addEventListener("hashchange",openPostAnchor);
 installImageViewer(document);
 installAttachmentEditor(document);
 installChipEditor(document);
 let dirty=false,generation=1,pending=null,socket=null,subscribed=null;
 const dirtyForms=new Set();
 let opening=false,readOpening=Promise.resolve();
 function maybeReadOpenedCard(){
  if(!opening||document.visibilityState!=="visible")return;
  opening=false;
  const card=main()?.dataset.card,header=main()?.querySelector("[data-wall-frame=thread]")&&main()?.querySelector(".card-header");
  if(!card||!header||(header.dataset.unread!=="true"&&!header.dataset.attentionPosts))return;
  const form=new URLSearchParams({csrf:header.dataset.readCsrf,read_state:"opened",through:header.dataset.readThrough});
  for(const id of (header.dataset.attentionPosts||"").split(",").filter(Boolean))form.append("attention_post",id);
  readOpening=fetch("/cards/"+card+"/read",{method:"POST",body:form,credentials:"same-origin"}).then(r=>{if(!r.ok)note("Could not mark opened card as read.")}).catch(()=>note("Could not mark opened card as read."));
 }
 function openedCard(){opening=Boolean(main()?.dataset.card);maybeReadOpenedCard()}
 document.addEventListener("visibilitychange",maybeReadOpenedCard);
 const forkDialog=()=>main()?.querySelector("#fork-dialog");
 const forkOpen=()=>Boolean(forkDialog()?.open);
 let forkTrigger=null,forkSubmitting=false,editor=null,globalCapture=null,captureLoading=false,parentPreview=null,parentLoading=false;
 function closeEditor(reset=true){
  if(!editor||editor.submitting)return;
  const {details,summary,dialog,content}=editor;editor=null;
  if(reset)for(const f of content.querySelectorAll("form")){f.reset();dirtyForms.delete(f)}
  if(details.hasAttribute("data-comment-menu"))for(const section of content.querySelectorAll("details"))section.open=false;
  for(const picker of content.querySelectorAll("[data-supersede-picker]")){picker.querySelector("[data-supersede-result]").replaceChildren();picker.querySelector("p").hidden=false;picker.querySelector("[data-supersede-error]").hidden=true;}
  dialog.close();for(const node of [...content.childNodes])details.insertBefore(node,dialog);
  dialog.remove();details.open=false;dirty=dirtyForms.size>0;summary.focus();
 }
 document.addEventListener("click",e=>{
  const summary=e.target.closest("details[data-dialog-editor]>summary");
  if(!summary||editor||forkOpen()||typeof HTMLDialogElement==="undefined"||!HTMLDialogElement.prototype.showModal)return;
  e.preventDefault();
  const details=summary.parentElement,dialog=document.createElement("dialog"),heading=document.createElement("h2"),content=document.createElement("div"),cancel=document.createElement("button");
  dialog.className="wall-editor-dialog";dialog.setAttribute("aria-labelledby","wall-editor-title");heading.id="wall-editor-title";heading.textContent=summary.textContent.trim();
  if(details.hasAttribute("data-comment-menu")){const post=details.closest(".post")?.closest("[id^=post-]");if(post)heading.textContent+=" · #"+post.id.slice(5)}
  cancel.type="button";cancel.className="dialog-close";cancel.textContent="Close";
  details.open=true;for(const node of [...details.childNodes])if(node!==summary)content.append(node);
  if(!content.querySelector("[data-close-card-menu]"))dialog.append(heading,content,cancel);else dialog.append(heading,content);
  details.append(dialog);editor={details,summary,dialog,content};dialog.showModal();
  cancel.addEventListener("click",()=>closeEditor());
  dialog.addEventListener("cancel",event=>{event.preventDefault();closeEditor()});
 });

 document.addEventListener("keydown",e=>{
  const summary=e.target.closest("[data-comment-menu] > summary");
  if(!summary||!["Enter"," "].includes(e.key)||e.repeat||editor||typeof HTMLDialogElement==="undefined"||!HTMLDialogElement.prototype.showModal)return;
  e.preventDefault();summary.click();
 });
 const note=t=>status().textContent=t, route=()=>location.pathname+location.search;
 function closeParentPreview(){
  if(!parentPreview)return;
  const {dialog,trigger}=parentPreview;parentPreview=null;
  dialog.close();dialog.remove();
  if(trigger.isConnected)trigger.focus();
 }
 async function parentContent(url){
  const r=await fetch(url,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
  if(!r.ok||r.redirected)throw Error("Parent context is no longer available. Open the original link to retry.");
  const section=new DOMParser().parseFromString(await r.text(),"text/html").querySelector("[data-parent-context-content]");
  if(!section)throw Error("Parent context is unavailable.");
  return section;
 }
 document.addEventListener("click",async e=>{
  const trigger=e.target.closest("a[data-parent-context]");
  const page=e.target.closest("a[data-parent-context-page]");
  const back=e.target.closest("a[data-parent-context-back]");
  if(e.button!==0||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||typeof HTMLDialogElement==="undefined"||!HTMLDialogElement.prototype.showModal)return;
  if(back&&parentPreview){e.preventDefault();closeParentPreview();return}
  if(page&&parentPreview){
   e.preventDefault();if(parentLoading)return;parentLoading=true;
   const active=parentPreview;
   try{const content=await parentContent(page.href);if(parentPreview===active){active.dialog.querySelector("[data-parent-context-content]").replaceWith(content);active.dialog.scrollTop=0;active.dialog.querySelector("button").focus()}}
   catch(error){if(parentPreview===active){active.dialog.querySelector("[data-parent-context-content]")?.remove();active.dialog.querySelector("[role=alert]").textContent=error.message}}
   finally{parentLoading=false}
   return;
  }
  if(!trigger)return;
  e.preventDefault();
  if(parentLoading||parentPreview||editor||globalCapture||forkOpen())return;
  parentLoading=true;const openedAt=generation;
  try{
   const content=await parentContent(trigger.href);if(openedAt!==generation||!trigger.isConnected)return;
   const dialog=document.createElement("dialog"),close=document.createElement("button"),alert=document.createElement("p");
   dialog.className="parent-context-dialog";dialog.id="parent-context-dialog";dialog.setAttribute("aria-label","Parent context (read-only)");
   close.type="button";close.textContent="Close";close.dataset.parentContextClose="";alert.setAttribute("role","alert");
   dialog.append(close,alert,content);document.body.append(dialog);
   parentPreview={dialog,trigger};dialog.showModal();close.focus();
   close.addEventListener("click",closeParentPreview);
   dialog.addEventListener("cancel",event=>{event.preventDefault();closeParentPreview()});
  }catch(error){note(error.message)}
  finally{parentLoading=false}
 });

 function refreshComposeLink(){
  const link=document.querySelector("a[data-new-discussion]"),url=main()?.dataset.composeUrl;
  if(link&&url&&link.getAttribute("href")!==url)link.setAttribute("href",url);
 }
 refreshComposeLink();
 function replyError(f,message){
  const composer=f.closest("details#reply");if(composer)composer.open=true;const alert=f.querySelector("[data-reply-error]");alert.textContent=message;alert.hidden=false;
  f.querySelector("[data-reply-recovery]").hidden=false;note(message);
 }
 document.addEventListener("click",async e=>{
  const button=e.target.closest("[data-reply-refresh]");if(!button)return;
  const f=button.closest("form[data-reply]");if(!f||f.dataset.replySubmitting==="true"||f.dataset.uploading==="true")return;
  button.disabled=true;
  try{
   // Fetch a fresh same-origin authenticated form without replacing the
   // draft, changing its original revision, or consuming its event token.
   const path=new URL(f.action);path.pathname=path.pathname.replace(/\/posts$/,"");
   const r=await fetch(path.href,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(!r.ok||new URL(r.url).pathname==="/login")throw Error("Sign in separately, then refresh the security token.");
   const doc=new DOMParser().parseFromString(await r.text(),"text/html"),fresh=doc.querySelector("form[data-reply]");
   if(!fresh||new URL(fresh.getAttribute("action"),location.href).href!==f.action)throw Error("Could not refresh the exact card form.");
   f.elements.csrf.value=fresh.elements.csrf.value;
   replyError(f,"Security token refreshed. Your original draft, revision and event ID are unchanged; retry after reviewing the card.");
  }catch(err){replyError(f,err.message)}finally{button.disabled=false}
 });
 function captureReason(form){
  if(!form?.matches('form[action="/cards"]'))return;
  const reason=form.querySelector("[data-capture-reason]"),status=form.elements.status;
  if(!reason||!status)return;
  const required=["abandoned","failed","skipped"].includes(status.value);
  reason.hidden=!required;reason.querySelector("input").disabled=!required;reason.querySelector("input").required=required;
 }
 function captureReasons(root=document){for(const form of root.querySelectorAll('form[action="/cards"]'))captureReason(form)}
 function statusReason(form){
  const status=form.elements.status.value,reason=form.elements.status_reason;
  const needed=["abandoned","failed","skipped"].includes(status)||(status==="done"&&form.dataset.closeReasonRequired==="true");
  form.querySelector("[data-status-reason]").hidden=!needed;
  reason.disabled=!needed;reason.required=needed;
  form.querySelector("[data-status-change]").disabled=!status||status===form.dataset.currentStatus;
 }
 function statusForms(root=document){for(const form of root.querySelectorAll("[data-status-form]"))statusReason(form)}
 function clearStatusError(form){
  const alert=form.querySelector("[data-status-error]");alert.textContent="";alert.hidden=true;
  form.elements.status.removeAttribute("aria-invalid");form.elements.status_reason.removeAttribute("aria-invalid");
 }
 function statusError(form,message,field=form.elements.status){
  const alert=form.querySelector("[data-status-error]");alert.textContent=message;alert.hidden=false;
  field.setAttribute("aria-invalid","true");field.focus({preventScroll:true});
 }
 document.addEventListener("change",e=>{
  const form=e.target.closest("[data-status-form]");
  if(form){clearStatusError(form);statusReason(form)}
 });
 document.addEventListener("invalid",e=>{
  const form=e.target.closest("[data-status-form]");
  if(form&&e.target.name==="status_reason")statusError(form,"Enter a reason for this status change.",e.target);
 },true);

 document.addEventListener("change",e=>{if(e.target.name==="status")captureReason(e.target.form)});
 document.addEventListener("reset",e=>queueMicrotask(()=>captureReason(e.target)));
 captureReasons();statusForms();
 function captureError(message){
  if(!globalCapture){note(message);return}
  const alert=globalCapture.dialog.querySelector("[data-capture-error]");alert.textContent=message;alert.hidden=false;
 }
 function closeCapture(discard=true){
  if(!globalCapture)return;
  const {dialog,trigger,form}=globalCapture;
  if(discard&&form.dataset.uploading==="true"){captureError("Wait for the attachment upload to finish.");return}
  if(discard&&dirtyForms.has(form)&&!confirm("Discard the new card draft?"))return;
  globalCapture=null;dirtyForms.delete(form);dirty=dirtyForms.size>0;
  dialog.close();dialog.remove();
  if(trigger.isConnected)trigger.focus();
 }
 document.addEventListener("click",async e=>{
  const trigger=e.target.closest("a[data-new-discussion]");
  if(!trigger||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0||typeof HTMLDialogElement==="undefined"||!HTMLDialogElement.prototype.showModal)return;
  e.preventDefault();
  if(captureLoading||globalCapture||editor||forkOpen())return;
  if(uploading()){note("Wait for the attachment upload to finish.");return}
  captureLoading=true;const openedAt=generation;
  try {
   const response=await fetch(trigger.href,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(!response.ok||new URL(response.url).pathname==="/login"){location.assign(trigger.href);return}
   const content=new DOMParser().parseFromString(await response.text(),"text/html").querySelector("[data-wall-frame=capture]");
   if(openedAt!==generation)return;
   if(!content){location.assign(trigger.href);return}
   const dialog=document.createElement("dialog"),heading=document.createElement("h2"),alert=document.createElement("p"),cancel=document.createElement("button");
   dialog.className="wall-editor-dialog";dialog.id="global-capture-dialog";dialog.setAttribute("aria-labelledby","global-capture-title");
   heading.id="global-capture-title";heading.textContent="New card";
   alert.hidden=true;alert.setAttribute("role","alert");alert.dataset.captureError="";
   cancel.type="button";cancel.textContent="Cancel";cancel.dataset.captureCancel="";
   const form=content.querySelector("form"),actions=form?.querySelector(".capture-actions");
   if(!form||!actions){location.assign(trigger.href);return}
   // The fetched standalone page has its own disclosure. A modal already
   // supplies a heading; move the form intact, preserving all input names.
   content.replaceChildren(form);actions.append(cancel);dialog.append(heading,alert,content);document.body.append(dialog);captureReason(form);
   globalCapture={dialog,trigger,form};dialog.showModal();form.elements.body.focus();
   cancel.addEventListener("click",()=>closeCapture());
   dialog.addEventListener("cancel",event=>{event.preventDefault();closeCapture()});
  }catch(error){note(error.message)}
  finally{captureLoading=false}
 });

 function syncOrigin(){
  const token=main()?.dataset.origin;
  if(!token||!/^\/cards\/[a-f0-9]{32}$/.test(location.pathname))return;
  const url=new URL(location.href);
  if(url.searchParams.get("origin")!==token){url.searchParams.set("origin",token);history.replaceState({}, "",url)}
 }
 syncOrigin();

 const uploading=()=>Boolean(document.querySelector("main [data-uploading=true],#global-capture-dialog [data-uploading=true]"));
 function subscription(){
  const path=location.pathname==="/"||location.pathname==="/guidance"||location.pathname==="/projects"||location.pathname.startsWith("/collections/")||/^\/cards\/[a-f0-9]{32}$/.test(location.pathname)?route():"";
  subscribed={path,generation};
  if(socket?.readyState===WebSocket.OPEN)socket.send(JSON.stringify({type:"subscribe",...subscribed}));
 }
 function replace(html,live=false,forceFrames=[],preserveFrames=[]){
  const doc=new DOMParser().parseFromString(html,"text/html"),next=doc.querySelector("main[data-wall]");
  if(!next)return false;
  if(live&&!forceFrames.length&&sameServerFragment(main(),next))return true;
  if(preserveFrames.length){
   if(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor,preserveFrames)){note("Comment saved. Your reply draft is retained; finish or discard it before refreshing.");return false}
   for(const f of dirtyForms)if(!f.isConnected)dirtyForms.delete(f);
   dirty=dirtyForms.size>0;
  }else{
   if(!live||(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor)&&!patchQueue(main(),next,forceFrames))){main().replaceWith(next);rememberDiscussion(next)}
   dirty=false;dirtyForms.clear();
  }
  document.title=next.dataset.title+" · Wall";refreshComposeLink();captureReasons(main());statusForms(main());pending=null;note("");return true;
 }
 function offer(event){
  pending=event;note("New activity. ");
  const button=document.createElement("button");button.type="button";button.textContent="Apply update";
  button.addEventListener("click",()=>{if(uploading()){note("Wait for the attachment upload to finish.");return}if(editor||globalCapture||parentPreview||main()?.querySelector("[data-local-menu][open]")){note("Close the editor before applying updates.");return}if(dirty&&!confirm("Discard unsaved edit?"))return;if(pending&&pending.generation===generation&&pending.path===route())replace(pending.html,!dirty)});
  status().append(button);
 }
 async function responseError(r){const doc=new DOMParser().parseFromString(await r.text(),"text/html");return doc.querySelector("[data-wall-error]")?.textContent.trim()||"Request failed ("+r.status+")"}
 async function navigate(url,push=true,force=false,opened=true,forceFrames=[],preserveFrames=[]){
  if(uploading()){note("Wait for the attachment upload to finish.");return}
  if(!force&&dirty){note("Finish your edit before navigating.");return}
  const dest=new URL(url,location.href);
  if(dest.origin===location.origin&&/^\/cards\/[a-f0-9]{32}(\/fork)?$/.test(dest.pathname)&&!dest.searchParams.has("origin")&&main()?.dataset.origin){dest.searchParams.set("origin",main().dataset.origin);url=dest.href}
  if(parentPreview)closeParentPreview();const n=++generation;pending=null;
  try{
   const r=await fetch(url,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(new URL(r.url).pathname==="/login"){if(preserveFrames.length){note("Session expired. Your reply draft is retained.");return}location.assign(new URL(r.url).pathname+new URL(r.url).search);return}
   if(!r.ok){if(force&&!preserveFrames.length){location.assign(url);return}throw Error(await responseError(r))}
   const html=await r.text();if(n!==generation||(!force&&dirty))return;
   if(!replace(html,forceFrames.length>0,forceFrames,preserveFrames))return;if(push)history.pushState({},"",r.redirected?r.url:url);syncOrigin();if(opened)openPostAnchor();else explicitPostAnchor="";subscription();if(opened)openedCard();
  }catch(e){note(e.message);subscription()}
 }
 document.addEventListener("input",e=>{const f=e.target.closest("main form,#global-capture-dialog form");if(f&&!e.target.closest("#fork-dialog")){dirty=true;dirtyForms.add(f)}});
 document.addEventListener("change",e=>{const f=e.target.closest("main form,#global-capture-dialog form");if(f&&!e.target.closest("#fork-dialog")){dirty=true;dirtyForms.add(f)}});
 document.addEventListener("click",e=>{
  const reply=e.target.closest("a[data-comment-reply]");
  if(!reply||e.button!==0||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey)return;
  const target=main()?.querySelector("#reply textarea");
  if(!target)return;
  e.preventDefault();
  if(editor?.details===reply.closest("[data-comment-menu]")){
   if(editor.submitting)return;
   if([...dirtyForms].some(f=>editor.content.contains(f))&&!confirm("Discard the unfinished comment action?"))return;
   closeEditor();
  }
  const composer=target.closest("details#reply");if(composer)composer.open=true;target.focus();target.scrollIntoView({block:"nearest"});
 });
 document.addEventListener("click",e=>{
  const trigger=e.target.closest("a[data-fork-trigger]");
  if(trigger&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey&&!e.altKey&&e.button===0){
   const dialog=forkDialog();
   if(!dialog?.showModal)return; // Follow the normal link without dialog support.
   const menu=trigger.closest("[data-comment-menu]"),returnTrigger=menu?.querySelector("summary")||trigger;
   if(editor?.details===menu){if(editor.submitting)return;if([...dirtyForms].some(f=>editor.content.contains(f))&&!confirm("Discard the unfinished comment action?")){e.preventDefault();return}closeEditor()}
   e.preventDefault();
   if(uploading()){note("Wait for the attachment upload to finish.");return;}
   const form=dialog.querySelector("form");
   form.reset();form.elements.post_id.value=trigger.dataset.postId||"0";
   dialog.querySelector("#fork-heading").textContent=trigger.dataset.postId?"Fork comment #"+trigger.dataset.postId:"Fork card";
   dialog.querySelector("[data-fork-private]").hidden=!trigger.hasAttribute("data-private");
   const error=dialog.querySelector("[data-fork-error]");error.hidden=true;error.textContent="";
   forkTrigger=returnTrigger;dialog.showModal();form.elements.title.focus();
   return;
  }
  if(e.target.closest("[data-fork-cancel]")&&!forkSubmitting)forkDialog()?.close();
 });
 document.addEventListener("cancel",e=>{if(e.target.id==="fork-dialog"&&forkSubmitting)e.preventDefault()},true);
 document.addEventListener("close",e=>{
  if(e.target.id!=="fork-dialog")return;
  const trigger=forkTrigger;forkTrigger=null;
  if(trigger?.isConnected)trigger.focus();
 },true);
 document.addEventListener("click",e=>{const a=e.target.closest("a[data-nav]");if(!a||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0)return;e.preventDefault();if(uploading()){note("Wait for the attachment upload to finish.");return}if(dirty&&!confirm("Discard unsaved edit?"))return;const menu=a.closest("details.account-menu");if(menu)menu.open=false;if(editor)closeEditor();dirty=false;dirtyForms.clear();navigate(a.href,true,true)});
 function prepareReplacementPicker(form){
  if(!form)return;
  const reason=form.querySelector("[data-replacement-reason]"),chosen=Boolean(form.elements.follow_up_post_id.value);
  if(reason){reason.hidden=!chosen;for(const input of reason.querySelectorAll("input,button"))input.disabled=!chosen;}
 }
 document.addEventListener("change",e=>{
  const form=e.target.closest("[data-replacement-form]");
  if(form&&e.target.name==="follow_up_post_id")prepareReplacementPicker(form);
 });
 document.addEventListener("toggle",e=>{
  const picker=e.target;
  if(picker.matches?.("[data-supersede-picker]")&&picker.open&&editor?.content.contains(picker)&&!picker.dataset.loading&&!picker.querySelector("[data-replacement-content]"))picker.querySelector("a[data-supersede-load]")?.click();
 },true);
 document.addEventListener("click",async e=>{
  const link=e.target.closest("a[data-supersede-load]");
  const picker=link?.closest("[data-supersede-picker]");
  if(!picker||!editor?.content.contains(picker)||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey)return;
  e.preventDefault();
  if(picker.dataset.loading)return;
  const active=editor,output=picker.querySelector("[data-supersede-result]"),error=picker.querySelector("[data-supersede-error]");
  if(output.querySelector("form")&&dirtyForms.has(output.querySelector("form"))&&!confirm("Choose another page and discard this unsaved replacement selection?"))return;
  picker.dataset.loading="true";error.hidden=true;error.textContent="";
  try{
   const r=await fetch(link.href,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(!r.ok||r.redirected)throw Error(await responseError(r));
   const form=new DOMParser().parseFromString(await r.text(),"text/html").querySelector("[data-replacement-content]");
   if(!form)throw Error("No replacement choices returned.");
   if(editor===active){const old=output.querySelector("form");if(old)dirtyForms.delete(old);const replacementForm=form.querySelector("[data-replacement-form]");replacementForm?.setAttribute("data-comment-action","");prepareReplacementPicker(replacementForm);form.querySelector("[data-replacement-back]")?.remove();output.replaceChildren(form);dirty=dirtyForms.size>0;picker.querySelector("p").hidden=true;output.querySelector("select, a")?.focus();}
  }catch(err){if(editor===active){error.hidden=false;error.textContent=err.message}}
  finally{delete picker.dataset.loading}
 });
 document.addEventListener("submit",async e=>{
  const f=e.target;
  if(globalCapture?.form===f&&[...dirtyForms].some(other=>other!==f)&&!confirm("Discard other unsaved edits and open the new card?")){e.preventDefault();return}
  if(f.matches("#fork-dialog form[data-fork-form]")){
   e.preventDefault();if(forkSubmitting)return;
   if(dirty&&!confirm("Fork and leave the unsaved edit on this card?"))return;
   const dialog=forkDialog(),error=dialog.querySelector("[data-fork-error]");
   forkSubmitting=true;error.hidden=true;error.textContent="";
   const buttons=Array.from(f.querySelectorAll("button"));buttons.forEach(b=>b.disabled=true);
   try{
    const r=await fetch(f.action,{method:"POST",body:new FormData(f),credentials:"same-origin"});
    if(new URL(r.url).pathname==="/login"){location.assign(new URL(r.url).pathname+new URL(r.url).search);return}
    if(!r.ok)throw Error(await responseError(r));
    // The explicit fork navigates away. Keep any unrelated draft intact
    // until the owner confirms they want to leave it.
    dialog.close();dirty=false;navigate(r.url,true,true);
   }catch(e){error.textContent=e.message;error.hidden=false;f.elements.title.focus()}
   finally{forkSubmitting=false;buttons.forEach(b=>b.disabled=false)}
   return;
  }
  if(f.matches("form[data-comment-action]")){
   e.preventDefault();
   if(f.dataset.commentSubmitting==="true"||editor?.submitting)return;
   if(uploading()){note("Wait for the attachment upload to finish.");return}
   const local=f.closest("[data-local-comment-menu]");
   const preserveReply=Boolean(local&&[...dirtyForms].some(other=>other.matches("form[data-reply]")));
   if([...dirtyForms].some(other=>other!==f&&!(local&&other.matches("form[data-reply]")))&&!confirm("Discard other unsaved edits and apply this comment action?"))return;
   const menu=f.closest("[data-comment-menu],[data-comment-label-editor],[data-comment-role-editor]"),post=f.closest(".post")?.closest("[id^=post-]"),postID=post?.id;
   const labelEditor=Boolean(menu?.hasAttribute("data-comment-label-editor"));
   const index=menu&&post?Array.from(post.querySelectorAll("[data-comment-menu]")).indexOf(menu):0;
   const active=editor?.details===menu?editor:null;
   let alert=local?.querySelector("[data-comment-error]")||active?.dialog.querySelector("[data-comment-error]");
   if(active&&!alert){alert=document.createElement("p");alert.dataset.commentError="";alert.setAttribute("role","alert");active.dialog.prepend(alert)}
   if(alert){alert.hidden=true;alert.textContent=""}
   const buttons=[...f.querySelectorAll("button")];const body=new FormData(f,e.submitter);
   f.dataset.commentSubmitting="true";dirty=true;dirtyForms.add(f);
   if(active)active.submitting=true;buttons.forEach(b=>b.disabled=true);
   try{
    const r=await fetch(f.action,{method:"POST",body,credentials:"same-origin"});
    if(new URL(r.url,location.href).pathname==="/login")throw Error("Session expired. Sign in separately before retrying.");
    if(!r.ok)throw Error(await responseError(r));
    if(!r.redirected||new URL(r.url).pathname!==location.pathname)throw Error("No comment action redirect received. Check the card before retrying.");
    if(active){active.submitting=false;closeEditor(false)}
    if(local)local.open=false;
    if(preserveReply){for(const other of dirtyForms)if(!other.matches("form[data-reply]"))dirtyForms.delete(other);dirty=dirtyForms.size>0}else{dirty=false;dirtyForms.clear()}
    const dest=new URL(r.url);if(postID)dest.hash=postID;
    await navigate(dest.href,dest.href!==location.href,true,false,postID?[postID]:[],preserveReply?["reply"]:[]);
    const fresh=postID&&document.getElementById(postID);
    if(fresh){
     const target=fresh.matches("details:not([open])")?fresh.querySelector(":scope > summary"):labelEditor?fresh.querySelector("[data-comment-label-editor] > summary"):local?fresh.querySelector("[data-comment-role-editor] > summary"):fresh.querySelectorAll("[data-comment-menu] > summary")[Math.max(0,index)];
     target?.focus();
    }
   }catch(error){if(alert){alert.textContent=error.message;alert.hidden=false}note(error.message)}
   finally{delete f.dataset.commentSubmitting;if(active)active.submitting=false;buttons.forEach(b=>b.disabled=false)}
   return;
  }
  if(f.matches("form[data-search]")){e.preventDefault();const u=new URL(f.action);u.search=new URLSearchParams(new FormData(f,e.submitter));navigate(u.href,true,true);return}
  if(!f.matches("form[data-async]"))return;
  if(f.matches("form[data-attachment-editor]")&&f.elements.attachment.files.length){
   e.preventDefault();dirty=true;dirtyForms.add(f);
   if(f.dataset.uploading==="true")return;
   try{
    const url=await submitAttachmentEditor(f);
    if(editor&&editor.content.contains(f))closeEditor(false);
    if(globalCapture?.form===f)closeCapture(false);
    dirty=false;dirtyForms.clear();navigate(url,url!==location.href,true,false,f.closest("#reply")?["reply"]:[]);
   }catch(e){if(globalCapture?.form===f)captureError(e.message);else if(f.matches("[data-reply]")){replyError(f,e.message)}else note(e.message)}
   return;
  }
  e.preventDefault();if(f.dataset.replySubmitting==="true"||f.dataset.statusSubmitting==="true")return;if(uploading()){note("Wait for the attachment upload to finish.");return}if(f.matches('form[action$="/read"]'))await readOpening;
  const statusForm=f.matches("[data-status-form]"),keepReply=Boolean(statusForm&&[...dirtyForms].some(other=>other.matches("form[data-reply]")));
  if((statusForm||f.closest(".card-header,.queue-label-editor,form[data-close-next]"))&&[...dirtyForms].some(other=>other!==f&&!(statusForm&&other.matches("form[data-reply]")))&&!confirm("Discard other unsaved edits?"))return;
  if(statusForm){clearStatusError(f);f.dataset.statusSubmitting="true";dirtyForms.add(f)}dirty=true;
  try{const reply=f.matches("[data-reply]");if(reply){f.dataset.replySubmitting="true";dirtyForms.add(f)}
    const r=await fetch(f.getAttribute("action"),{method:"POST",body:new FormData(f,e.submitter),credentials:"same-origin",headers:reply?{"X-Wall-Reply":"1"}:{}});
    if(!r.ok)throw Error(await responseError(r));
    if(statusForm&&(!r.redirected||new URL(r.url).pathname==="/login"))throw Error("Status not confirmed. Sign in or reload before retrying.");
    let dest=r.url;
    if(reply){
      if(r.url&&new URL(r.url).pathname==="/login")throw Error("Session expired. Your draft is retained; sign in separately before retrying.");
      if(r.status!==204||!r.headers.get("X-Wall-Reply-Location")||!r.headers.get("X-Wall-Reply-Post"))throw Error("No save receipt received. Draft retained. Check the card or retry the same submission.");
      dest=new URL(r.headers.get("X-Wall-Reply-Location"),location.href).href;
    }
    const frame=f.closest("[data-wall-frame],#reply");if(editor&&editor.content.contains(f))closeEditor(false);if(globalCapture?.form===f)closeCapture(false);
    if(statusForm)f.closest("[data-status-editor]").open=false;
    if(keepReply){for(const other of dirtyForms)if(!other.matches("form[data-reply]"))dirtyForms.delete(other);dirty=dirtyForms.size>0}else{dirty=false;dirtyForms.clear()}
    await navigate(dest,dest!==location.href,true,false,frame?[frame.dataset.wallFrame||frame.id]:[],keepReply?["reply"]:[]);
    if(statusForm)main()?.querySelector("[data-status-editor] > summary")?.focus({preventScroll:true});
   }catch(e){if(globalCapture?.form===f)captureError(e.message);else if(f.matches("[data-reply]")){replyError(f,e.message)}else if(statusForm)statusError(f,e.message);else note(e.message)}finally{delete f.dataset.replySubmitting;delete f.dataset.statusSubmitting}
 });
 function closeCardMenu(menu){
  if(!menu||menu.querySelector("[data-comment-submitting=true],[data-status-submitting=true]"))return;
  if(editor?.details===menu){closeEditor();return}
  for(const f of menu.querySelectorAll("form")){f.reset();dirtyForms.delete(f);if(f.matches("[data-status-form]")){clearStatusError(f);statusReason(f)}}
  for(const alert of menu.querySelectorAll("[data-comment-error]")){alert.hidden=true;alert.textContent=""}
  dirty=dirtyForms.size>0;menu.open=false;menu.querySelector("summary").focus();
 }
 document.addEventListener("click",e=>{const button=e.target.closest("[data-close-card-menu]");if(button){e.preventDefault();closeCardMenu(button.closest("details.card-menu"))}});
 document.addEventListener("keydown",e=>{
  const summary=e.target.closest("[data-local-menu] > summary");
  if(!summary||!["Enter"," "].includes(e.key)||e.repeat)return;
  e.preventDefault();summary.click();
 });
 document.addEventListener("toggle",e=>{
  const menu=e.target;
  if(menu.matches?.("[data-local-menu]")&&menu.open&&!menu.contains(document.activeElement))menu.querySelector(":scope > summary")?.focus();
 },true);
 document.addEventListener("click",e=>{
  for(const menu of main()?.querySelectorAll("[data-local-menu][open]")||[]){
   if(menu.contains(e.target)||menu.querySelector("[data-comment-submitting=true],[data-status-submitting=true]"))continue;
   menu.open=false;
  }
 });
 document.addEventListener("keydown",e=>{if(e.key!=="Escape")return;const menu=e.target.closest("details.card-menu[open]");if(menu){e.preventDefault();closeCardMenu(menu)}});
 window.addEventListener("beforeunload",e=>{if(dirty&&(globalCapture||main()?.querySelector("form[data-attachment-editor]"))){e.preventDefault();e.returnValue=""}});
 window.addEventListener("popstate",()=>{
  if(uploading()||(dirty&&!confirm("Discard unsaved edit?"))){
   if(subscribed?.path)history.pushState({},"",subscribed.path);
   if(uploading())note("Wait for the attachment upload to finish.");
   return;
  }
  if(globalCapture)closeCapture(false);dirty=false;dirtyForms.clear();navigate(location.href,false,true)
 });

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
   const next=new DOMParser().parseFromString(event.html,"text/html").querySelector("main[data-wall]");
   if(sameServerFragment(main(),next)){if(pending){pending=null;note("")}return;}
   if(dirty||forkOpen()||editor||globalCapture||parentPreview||main()?.querySelector("[data-local-menu][open]"))offer(event);else replace(event.html,true);
  };
  ws.onclose=()=>{clearInterval(beat);clearTimeout(reconnect);reconnect=setTimeout(connect,5000)};
 }
 connect();
 openPostAnchor();
 openedCard();
})();

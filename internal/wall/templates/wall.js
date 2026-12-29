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
  const schedule=content.querySelector("[data-schedule-preview]");if(schedule){content.querySelector("[data-schedule-confirm]")?.remove();schedule.hidden=false;const err=schedule.querySelector("[data-schedule-error]");if(err)err.textContent="";}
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
  const summary=e.target.closest("details[data-dialog-editor] > summary");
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
 document.addEventListener("change",e=>{if(e.target.name==="status")captureReason(e.target.form)});
 document.addEventListener("reset",e=>queueMicrotask(()=>captureReason(e.target)));
 captureReasons();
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
 // A live update must not turn a currently displayed navigation control into
 // a different mutation under the pointer. New navigation reads the stored
 // preference again; live changes can only retain or demote to safe Next.
 function prepareLiveFooter(current,next){
  if(!current?.dataset.card||current.dataset.card!==next.dataset.card)return null;
  const old=current.querySelector('.footer-actions'),fresh=next.querySelector('.footer-actions');if(!old||!fresh)return null;
  if(old.dataset.footerFrozen==='true'||old.dataset.footerPreference!==fresh.dataset.footerPreference||old.dataset.footerPrimaryChoice!==fresh.dataset.footerPrimaryChoice){
   fresh.dataset.footerFrozen='true';
   if(fresh.dataset.footerPrimaryChoice!=='next'){
    const slot=fresh.querySelector('[data-footer-primary-slot]'),safe=fresh.querySelector('template[data-footer-safe-next]');
    if(slot&&safe){slot.replaceChildren(safe.content.cloneNode(true));fresh.dataset.footerPrimaryChoice='next'}
    let reason=fresh.querySelector('.footer-reason');if(!reason){reason=document.createElement('small');reason.className='footer-reason';reason.setAttribute('role','status');fresh.append(reason)}
    reason.textContent='Action choice changed. Navigation only on this card; use the menu for an explicit action.';
   }
  }
  const oldMenu=old.querySelector('.footer-menu'),active=document.activeElement,wasOpen=Boolean(oldMenu?.open),focused=old.contains(active);
  if(!focused&&!wasOpen)return null;
  const value=focused&&active.matches('button[name=footer_action]')?active.value:null,wasSummary=focused&&active.matches('.footer-menu>summary'),wasPrimary=focused&&active.matches('.footer-primary');
  return ()=>{const nav=main()?.querySelector('.footer-actions');if(!nav)return;const menu=nav.querySelector('.footer-menu');if(wasOpen&&menu)menu.open=true;if(!focused||active.isConnected)return;const target=wasSummary?menu?.querySelector('summary'):wasPrimary?nav.querySelector('.footer-primary'):value?[...nav.querySelectorAll('button[name=footer_action]')].find(b=>b.value===value&&!b.disabled):null;(target?.matches('button,a,summary')?target:menu?.querySelector('summary'))?.focus({preventScroll:true})}
 }
 function replace(html,live=false,forceFrames=[]){
  const doc=new DOMParser().parseFromString(html,"text/html"),next=doc.querySelector("main[data-wall]");
  if(!next)return false;
  const restoreFooter=live?prepareLiveFooter(main(),next):null;
  if(live&&!forceFrames.length&&sameServerFragment(main(),next))return true;
  if(!live||(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor)&&!patchQueue(main(),next,forceFrames))){main().replaceWith(next);rememberDiscussion(next)}document.title=next.dataset.title+" · Wall";refreshComposeLink();captureReasons(main());restoreFooter?.();dirty=false;dirtyForms.clear();pending=null;note("");return true;
 }
 function offer(event){
  pending=event;note("New activity. ");
  const button=document.createElement("button");button.type="button";button.textContent="Apply update";
  button.addEventListener("click",()=>{if(uploading()){note("Wait for the attachment upload to finish.");return}if(editor||globalCapture||parentPreview){note("Close the dialog before applying updates.");return}if(dirty&&!confirm("Discard unsaved edit?"))return;if(pending&&pending.generation===generation&&pending.path===route())replace(pending.html,!dirty)});
  status().append(button);
 }
 async function responseError(r){const doc=new DOMParser().parseFromString(await r.text(),"text/html");return doc.querySelector("[data-wall-error]")?.textContent.trim()||"Request failed ("+r.status+")"}
 async function navigate(url,push=true,force=false,opened=true,forceFrames=[]){
  if(uploading()){note("Wait for the attachment upload to finish.");return}
  if(!force&&dirty){note("Finish your edit before navigating.");return}
  const dest=new URL(url,location.href);
  if(dest.origin===location.origin&&/^\/cards\/[a-f0-9]{32}(\/fork)?$/.test(dest.pathname)&&!dest.searchParams.has("origin")&&main()?.dataset.origin){dest.searchParams.set("origin",main().dataset.origin);url=dest.href}
  if(parentPreview)closeParentPreview();const n=++generation;pending=null;
  try{
   const r=await fetch(url,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(new URL(r.url).pathname==="/login"){location.assign(new URL(r.url).pathname+new URL(r.url).search);return}
   if(!r.ok){if(force){location.assign(url);return}throw Error(await responseError(r))}
   const html=await r.text();if(n!==generation||(!force&&dirty))return;
   if(!replace(html,forceFrames.length>0,forceFrames))return;if(push)history.pushState({},"",r.redirected?r.url:url);syncOrigin();if(opened)openPostAnchor();else explicitPostAnchor="";subscription();if(opened)openedCard();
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
 function footerHasDraft(f){const reply=main()?.querySelector('#reply form');return [...dirtyForms].some(other=>other!==f)||Boolean(reply?.elements.body?.value||reply?.elements.attachment?.files?.length||reply?.querySelector('[data-staged-files]:not([hidden])'))}
 document.addEventListener("keydown",e=>{const menu=e.target.closest('.footer-menu[open]');if(e.key==='Escape'&&menu){e.preventDefault();menu.open=false;menu.querySelector('summary').focus()}});
 document.addEventListener("click",e=>{const a=e.target.closest("a[data-nav]");if(!a||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0)return;e.preventDefault();if(uploading()){note("Wait for the attachment upload to finish.");return}if((dirty||a.closest(".footer-actions")&&footerHasDraft(null))&&!confirm("Discard unsaved edit?"))return;const menu=a.closest("details.account-menu");if(menu)menu.open=false;if(editor)closeEditor();dirty=false;dirtyForms.clear();navigate(a.href,true,true)});
 function prepareReplySchedule(f){
  if(f.dataset.uploading==="true"||f.dataset.replySubmitting==="true")return;
  const option=f.querySelector("[data-reply-schedule-option]");
  if(option&&!option.dataset.unavailable)option.disabled=false;
  const panel=f.querySelector("[data-reply-schedule]");
  if(!panel)return;
  const active=f.elements.reply_disposition.value==="schedule";
  panel.hidden=!active;
  const confirmed=Boolean(f.elements.reply_schedule_token.value);
  panel.querySelector("[data-reply-schedule-choose]").hidden=confirmed;
  panel.querySelector("[data-reply-schedule-confirm]").hidden=!confirmed;
  const button=f.querySelector("[data-reply-submit]");const label=active?(confirmed?"Post reply and schedule":"Preview exact wake time"):"Post reply";if(button.textContent!==label)button.textContent=label;
 }
 // A newly swapped reply frame has native controls disabled until enhanced.
 const enableReplySchedules=()=>{for(const f of document.querySelectorAll("form[data-reply]"))prepareReplySchedule(f)};
 new MutationObserver(enableReplySchedules).observe(document.body,{childList:true,subtree:true});
 enableReplySchedules();
 document.addEventListener("change",e=>{
  const f=e.target.closest("form[data-reply]");
  if(f&&e.target.name==="reply_disposition")prepareReplySchedule(f);
 });
 document.addEventListener("click",e=>{
  const edit=e.target.closest("[data-reply-schedule-edit]");if(!edit)return;
  const f=edit.closest("form[data-reply]");f.elements.reply_schedule_token.value="";
  prepareReplySchedule(f);f.elements.due_preset.focus();
 });
 async function previewReplySchedule(f){
  if(f.dataset.replyPreviewing)return;
  f.dataset.replyPreviewing="true";dirty=true;dirtyForms.add(f);
  const button=f.querySelector("[data-reply-submit]");button.disabled=true;
  try{
   const fields=new URLSearchParams({csrf:f.elements.csrf.value,expected_revision:f.elements.reply_revision.value});
   for(const k of ["preference_version","due_preset","due_local","return_status","return_actor"])fields.set(k,f.elements[k].value);
   const selection=fields.toString();
   const r=await fetch(f.action.replace(/\/posts$/,"/schedule/preview"),{method:"POST",body:fields,credentials:"same-origin",headers:{"X-Wall-Fragment":"1"}});
   if(!r.ok||r.redirected)throw Error(await responseError(r));
   const panel=new DOMParser().parseFromString(await r.text(),"text/html").querySelector("[data-schedule-confirm]");
   const token=panel?.querySelector("input[name=schedule_token]")?.value;
   if(!token)throw Error("No exact wake time returned. Your reply is retained.");
   if(f.elements.reply_disposition.value!=="schedule")return;
   for(const k of ["preference_version","due_preset","due_local","return_status","return_actor"])fields.set(k,f.elements[k].value);
   if(fields.toString()!==selection)throw Error("Wake choice changed. Preview the current choice again.");
   // Never render arbitrary server markup in the reply editor.
   f.querySelector("[data-reply-schedule-time]").textContent=[...panel.querySelectorAll(":scope > p:not([role=alert])")].map(p=>p.textContent.trim()).join(" ");
   f.elements.reply_schedule_token.value=token;
   f.querySelector("[data-reply-error]").hidden=true;
   prepareReplySchedule(f);
  }catch(err){replyError(f,err.message)}
  finally{delete f.dataset.replyPreviewing;button.disabled=false;if(f.elements.reply_schedule_token.value)button.focus()}
 }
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
  if(f.matches("form[data-reply]")&&f.elements.reply_disposition.value==="schedule"&&!f.elements.reply_schedule_token.value){
   e.preventDefault();await previewReplySchedule(f);return;
  }
  if(f.matches("form[data-schedule-preview]")&&editor?.content.contains(f)){
   e.preventDefault();if(f.dataset.previewing)return;const active=editor;f.dataset.previewing="1";
   const alert=f.querySelector("[data-schedule-error]");alert.textContent="";
   try{const r=await fetch(f.action,{method:"POST",body:new FormData(f),credentials:"same-origin",headers:{"X-Wall-Fragment":"1"}});if(!r.ok||r.redirected)throw Error(await responseError(r));const panel=new DOMParser().parseFromString(await r.text(),"text/html").querySelector("[data-schedule-confirm]");if(!panel)throw Error("No schedule preview returned.");if(editor===active){f.hidden=true;f.after(panel);dirtyForms.delete(f);dirty=dirtyForms.size>0;panel.querySelector("button").focus();}}
   catch(err){if(editor===active)alert.textContent=err.message}finally{delete f.dataset.previewing}return;
  }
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
   if([...dirtyForms].some(other=>other!==f)&&!confirm("Discard other unsaved edits and apply this comment action?"))return;
   const menu=f.closest("[data-comment-menu],[data-comment-label-editor]"),post=f.closest(".post")?.closest("[id^=post-]"),postID=post?.id;
   const labelEditor=Boolean(menu?.hasAttribute("data-comment-label-editor"));
   const index=menu&&post?Array.from(post.querySelectorAll("[data-comment-menu]")).indexOf(menu):0;
   const active=editor?.details===menu?editor:null;
   let alert=active?.dialog.querySelector("[data-comment-error]");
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
    dirty=false;dirtyForms.clear();
    const dest=new URL(r.url);if(postID)dest.hash=postID;
    await navigate(dest.href,dest.href!==location.href,true,false,postID?[postID]:[]);
    const fresh=postID&&document.getElementById(postID);
    if(fresh){
     const target=fresh.matches("details:not([open])")?fresh.querySelector(":scope > summary"):labelEditor?fresh.querySelector("[data-comment-label-editor] > summary"):fresh.querySelectorAll("[data-comment-menu] > summary")[Math.max(0,index)];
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
  e.preventDefault();if(f.dataset.replySubmitting==="true")return;if(uploading()){note("Wait for the attachment upload to finish.");return}if(f.matches('form[action$="/read"]'))await readOpening;const footer=f.matches('form[data-footer-action]'),footerNav=footer?f.closest('.footer-actions'):null;if(footerNav?.dataset.submitting)return;if((footer?footerHasDraft(f):f.closest(".card-header,.card-actions-menu,.queue-label-editor,form[data-close-next]")&&[...dirtyForms].some(other=>other!==f))&&!confirm("Discard other unsaved edits and continue?"))return;if(footerNav)footerNav.dataset.submitting="true";dirty=true;
  try{const reply=f.matches("[data-reply]");if(reply){f.dataset.replySubmitting="true";dirtyForms.add(f)}
    const r=await fetch(f.getAttribute("action"),{method:"POST",body:new FormData(f,e.submitter),credentials:"same-origin",headers:reply?{"X-Wall-Reply":"1"}:{}});
    if(!r.ok)throw Error(await responseError(r));
    let dest=r.url;
    if(reply){
      if(r.url&&new URL(r.url).pathname==="/login")throw Error("Session expired. Your draft is retained; sign in separately before retrying.");
      if(r.status!==204||!r.headers.get("X-Wall-Reply-Location")||!r.headers.get("X-Wall-Reply-Post"))throw Error("No save receipt received. Draft retained. Check the card or retry the same submission.");
      dest=new URL(r.headers.get("X-Wall-Reply-Location"),location.href).href;
    }
    const frame=f.closest("[data-wall-frame],#reply");if(editor&&editor.content.contains(f))closeEditor(false);if(globalCapture?.form===f)closeCapture(false);dirty=false;dirtyForms.clear();navigate(dest,dest!==location.href,true,false,frame?[frame.dataset.wallFrame||frame.id]:[])}catch(e){if(globalCapture?.form===f)captureError(e.message);else if(f.matches("[data-reply]")){replyError(f,e.message)}else if(f.closest("[data-schedule-confirm]")){f.closest("[data-schedule-confirm]").querySelector("[data-schedule-confirm-error]").textContent=e.message}else note(e.message)}finally{delete f.dataset.replySubmitting;if(footerNav)delete footerNav.dataset.submitting}
 });
 function closeCardMenu(menu){
  if(editor?.details===menu){closeEditor();return}
  for(const f of menu.querySelectorAll("form")){f.reset();dirtyForms.delete(f)}
  dirty=dirtyForms.size>0;menu.open=false;menu.querySelector("summary").focus();
 }
 document.addEventListener("click",e=>{const edit=e.target.closest("[data-schedule-edit]");if(edit&&editor?.content.contains(edit)){e.preventDefault();edit.closest("[data-schedule-confirm]").remove();const form=editor.content.querySelector("[data-schedule-preview]");form.hidden=false;form.querySelector("select").focus()}});
 document.addEventListener("click",e=>{const button=e.target.closest("[data-close-card-menu]");if(button){e.preventDefault();closeCardMenu(button.closest("details.card-menu"))}});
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
   if(dirty||forkOpen()||editor||globalCapture||parentPreview)offer(event);else replace(event.html,true);
  };
  ws.onclose=()=>{clearInterval(beat);clearTimeout(reconnect);reconnect=setTimeout(connect,5000)};
 }
 connect();
 openPostAnchor();
 openedCard();
})();

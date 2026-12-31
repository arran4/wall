// Install post controls before SPA navigation or live discussion fragments.
import "./post-blocks.mjs";
import {isCurrentSearch,isSearchFragment,searchFields,searchQuery,restoreStartupSearch} from "./live-search.mjs";
import {installShortcutEditor} from "./shortcut-editor.mjs";
import {installBulkRead} from "./bulk-read.mjs";
import {createSessionDrafts} from "./session-drafts.mjs";
import {replySubmitLabel} from "./reply-navigation.mjs";
import {splitCardOrigin,originHistory,historyOrigin,fragmentHeaders,queueReturnDestination} from "./queue-origin.mjs";
import {installCardCopy} from "./card-copy.mjs";
import { installImageViewer } from "./image-viewer.mjs";
import { openRuleEditor, markRuleError } from "./rule-editor.mjs";
import { installChipEditor } from "./chip-editor.mjs";
import { patchDiscussion, patchQueue, patchCatalogue, sameServerFragment, rememberDiscussion } from "./discussion-fragments.mjs";
import { installAttachmentEditor, submitAttachmentEditor } from "./attachment-editor.mjs";
(() => {
 const main=()=>document.querySelector("main[data-wall]"), status=()=>document.getElementById("updates");
 if(!status()||location.pathname==="/oauth/consent")return;
 const tab=typeof history.state?.wallTab==="string"&&/^[a-f0-9]{32}$/.test(history.state.wallTab)?history.state.wallTab:Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,"0")).join("");
 history.replaceState({...history.state,wallTab:tab},"");
 const drafts=createSessionDrafts(main,tab,t=>status().textContent=t);
 rememberDiscussion(main());
 // Keep the existing header and tab frames independent for WSS patching.
 // Avoid pinning an unusually tall context (many labels or a small viewport).
 let observedCardChrome=[];
 const measureCardChrome=()=>{
  const view=main(),header=view?.querySelector(".card-header"),tabs=view?.querySelector(".card-tabs");
  if(!view||!header||!tabs)return;
  const headerHeight=header.getBoundingClientRect().height,tabsHeight=tabs.getBoundingClientRect().height;
  const height=headerHeight+tabsHeight;
  view.toggleAttribute("data-card-sticky",height>0&&height<=innerHeight*0.4);
  view.style.setProperty("--card-header-height",headerHeight+"px");
  view.style.setProperty("--card-context-height",height+"px");
 };
 const cardChromeObserver=new ResizeObserver(measureCardChrome);
 function observeCardChrome(){
  const view=main(),elements=[view?.querySelector(".card-header"),view?.querySelector(".card-tabs")].filter(Boolean);
  if(elements.length!==observedCardChrome.length||elements.some((element,i)=>element!==observedCardChrome[i])){
   cardChromeObserver.disconnect();
   observedCardChrome=elements;
   for(const element of elements)cardChromeObserver.observe(element);
  }
  measureCardChrome();
 }
 window.addEventListener("resize",measureCardChrome);
 observeCardChrome();
 let explicitPostAnchor="";
 function openPostAnchor(){
  const hash=location.hash;explicitPostAnchor=hash;if(hash==="#reply"){const composer=document.querySelector("details#reply");if(composer)composer.open=true;return}if(/^#rule-[0-9]+$/.test(hash)){document.getElementById(hash.slice(1))?.scrollIntoView({block:"nearest"});return}if(!/^#post-[0-9]+$/.test(hash))return;
  const post=document.getElementById(hash.slice(1));
  if(post?.matches("details.resolved-post"))post.open=true;
  post?.scrollIntoView({block:"nearest"});
 }
 window.addEventListener("hashchange",openPostAnchor);
 installCardCopy(document);
 installImageViewer(document);
 installAttachmentEditor(document);
 installChipEditor(document);
 let dirty=false,generation=1,pending=null,socket=null,subscribed=null;
 let liveSearch=null,searchTimer=null,searchTimeout=null;
 const dirtyForms=new Set();
 installShortcutEditor(document,form=>{dirtyForms.delete(form);dirty=dirtyForms.size>0});
 installBulkRead(document);
 const replyForm=()=>main()?.querySelector("form[data-reply]");
 const searchForm=()=>main()?.querySelector("form[data-search]");
 const dirtyReply=()=>{const f=replyForm();return f&&dirtyForms.has(f)?f:null};
 function restoreDrafts(oldReply=null,wasDirty=false){
  const f=replyForm();
  if(f&&(f===oldReply?wasDirty:drafts.restoreReply(f)))dirtyForms.add(f);
  dirty=dirtyForms.size>0;
 }
 function preserveReply(){
  const f=dirtyReply();
  return !f||drafts.saveReply(f);
 }
 function otherDirty(except=null){return [...dirtyForms].some(f=>f.isConnected&&f!==except&&!f.matches("form[data-reply],form[data-search]"))}
 function canLeave(message="Discard unsaved edit?"){
  if(uploading()||replyForm()?.dataset.replySubmitting==="true"){note("Wait for the current submission to finish.");return false}
  if(!preserveReply()){if(!confirm("The reply draft could not be saved. Discard it?"))return false;drafts.clearReply(replyForm(),true);dirtyForms.delete(replyForm())}
  return !otherDirty()||confirm(message);
 }

 let opening=false,readOpening=Promise.resolve();
 function maybeReadOpenedCard(){
  if(!opening||document.visibilityState!=="visible")return;
  opening=false;
  const card=main()?.dataset.card,header=main()?.querySelector("[data-wall-frame=thread]")&&main()?.querySelector(".card-header");
  if(!card||!header||(header.dataset.unread!=="true"&&header.dataset.readRecorded==="true"&&!header.dataset.attentionPosts))return;
  const form=new URLSearchParams({csrf:header.dataset.readCsrf,read_state:"opened",through:header.dataset.readThrough});
  for(const id of (header.dataset.attentionPosts||"").split(",").filter(Boolean))form.append("attention_post",id);
  readOpening=fetch("/cards/"+card+"/read",{method:"POST",body:form,credentials:"same-origin"}).then(r=>{if(!r.ok)note("Could not mark opened card as read.")}).catch(()=>note("Could not mark opened card as read."));
 }
 // Browser presentations use individual post IDs, never the notification
 // watermark. Only a visible, intersecting comment body is evidence of a view.
 const presentationRequests=new Set();
 let presentationObserver;
 function observePresentedPosts(){
  presentationObserver?.disconnect();
  const card=main()?.dataset.card,header=main()?.querySelector(".card-header");
  if(!card||!header||document.visibilityState!=="visible"||typeof IntersectionObserver==="undefined")return;
  presentationObserver=new IntersectionObserver(entries=>{
   const ids=[];
   if(document.visibilityState!=="visible")return;
   for(const entry of entries){
    const post=entry.target.closest("[data-unseen-post]");
    if(!entry.isIntersecting||!entry.intersectionRect.width||!entry.intersectionRect.height||!post?.isConnected||main()?.dataset.card!==card)continue;
    const id=post.dataset.unseenPost,key=card+":"+id;
    if(presentationRequests.has(key))continue;
    presentationRequests.add(key);ids.push(id);
   }
   if(!ids.length)return;
   const fields=new URLSearchParams({csrf:header.dataset.readCsrf,read_state:"presented"});
   for(const id of ids)fields.append("presented_post",id);
   fetch("/cards/"+card+"/read",{method:"POST",body:fields,credentials:"same-origin",keepalive:true}).then(r=>{
    if(!r.ok)throw Error("presentation failed");
   }).catch(()=>{for(const id of ids)presentationRequests.delete(card+":"+id)});
  });
  for(const body of main().querySelectorAll("[data-wall-frame=thread] [data-unseen-post] .post-body"))presentationObserver.observe(body);
 }
 document.addEventListener("visibilitychange",observePresentedPosts);
 function openedCard(){opening=Boolean(main()?.dataset.card);maybeReadOpenedCard();observePresentedPosts()}
 document.addEventListener("visibilitychange",maybeReadOpenedCard);
 const forkDialog=()=>main()?.querySelector("#fork-dialog");
 const forkOpen=()=>Boolean(forkDialog()?.open);
 let forkTrigger=null,forkSubmitting=false,editor=null,globalCapture=null,captureLoading=false,parentPreview=null,parentLoading=false;
 function closeEditor(reset=true){
  if(!editor||editor.submitting)return;
  const {details,summary,dialog,content,ruleCleanup}=editor;editor=null;ruleCleanup?.();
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
  details.append(dialog);editor={details,summary,dialog,content};const ruleForm=content.querySelector("[data-rule-editor]");if(ruleForm){cancel.textContent="Cancel";editor.ruleCleanup=openRuleEditor(ruleForm)}dialog.showModal();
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
 async function parentContent(url,token){
  const d=splitCardOrigin(url,location.href,token);const r=await fetch(d.url,{headers:fragmentHeaders(d.origin),credentials:"same-origin"});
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
   try{const content=await parentContent(page.href,page.dataset.wallOrigin);if(parentPreview===active){active.dialog.querySelector("[data-parent-context-content]").replaceWith(content);active.dialog.scrollTop=0;active.dialog.querySelector("button").focus()}}
   catch(error){if(parentPreview===active){active.dialog.querySelector("[data-parent-context-content]")?.remove();active.dialog.querySelector("[role=alert]").textContent=error.message}}
   finally{parentLoading=false}
   return;
  }
  if(!trigger)return;
  e.preventDefault();
  if(parentLoading||parentPreview||editor||globalCapture||forkOpen())return;
  parentLoading=true;const openedAt=generation;
  try{
   const content=await parentContent(trigger.href,trigger.dataset.wallOrigin);if(openedAt!==generation||!trigger.isConnected)return;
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

 function queueReturnKey(){const scope=main()?.dataset.draftScope;return scope?"wall.queueReturn:"+tab+":"+scope:""}
 function refreshQueueReturn(){
  if(!main()?.dataset.composeUrl)return;
  const valid=value=>queueReturnDestination(value,location.href);
  let url=valid(main()?.dataset.queueReturn);
  const key=queueReturnKey();
  try{if(key){if(url)sessionStorage.setItem(key,url);else url=valid(sessionStorage.getItem(key))}}catch{}

  if(url)for(const link of document.querySelectorAll("[data-queue-return-link]")){if(link.getAttribute("href")!==url)link.setAttribute("href",url)}
 }
 function refreshComposeLink(){
  const link=document.querySelector("a[data-new-discussion]"),url=main()?.dataset.composeUrl;
  if(link&&url&&link.getAttribute("href")!==url)link.setAttribute("href",url);
 }
 refreshComposeLink();refreshQueueReturn();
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
  const required=["abandoned","failed","skipped"].includes(status.value),show=required||status.value==="blocked";
  reason.hidden=!show;reason.querySelector("input").disabled=!show;reason.querySelector("input").required=required;
  const pill=form.querySelector("[data-capture-status-pill]");
  if(pill){pill.className="pill state-pill "+status.value;pill.textContent=status.selectedOptions[0]?.textContent||"Inbox"}
  const option=form.elements.assignment?.selectedOptions[0],agent=form.querySelector("[data-capture-agent-pill]"),access=form.querySelector("[data-capture-assignment-access]");
  if(agent)agent.textContent=option?.dataset.agentName?"Triage: "+option.dataset.agentName:"Unassigned";
  if(access){const tag=option?.dataset.accessTag||"";access.hidden=!tag;access.textContent=tag?tag+" (triage)":"";access.title="Access granted by the selected triage assignment on create";}
  const title=form.elements.title,body=form.elements.body;
  if(title&&body){const first=body.value.split("\n").map(s=>s.trim()).find(Boolean)||"";title.placeholder=first?Array.from(first).slice(0,79).join("")+(Array.from(first).length>79?"…":""):"Defaults to the first line of your post"}
  if(form.elements.attachment?.files.length)form.querySelector("[data-capture-files]")?.setAttribute("open","");
 }
 function captureReasons(root=document){for(const form of root.querySelectorAll('form[action="/cards"]'))captureReason(form)}
 function setScheduleNavigation(menu,mode){
  const f=menu?.querySelector("[data-route-schedule] form[data-schedule-preview]");
  if(!f?.elements.schedule_navigation)return;
  f.elements.schedule_navigation.value=mode;
  const notice=f.querySelector("[data-schedule-next-notice]");if(notice)notice.hidden=mode!=="next";
 }
 function statusReason(form){
  const status=form.elements.status.value,reason=form.elements.status_reason,menu=form.closest("[data-status-editor]");
  const required=["abandoned","failed","skipped"].includes(status)||(status==="done"&&form.dataset.closeReasonRequired==="true");
  const source=form.elements.blocker_source,linked=status==="blocked"&&Boolean(source?.value.trim());
  const needed=required||(status==="blocked"&&!linked);
  form.querySelector("[data-status-reason]").hidden=!needed;
  reason.disabled=!needed;reason.required=required;
  const routeFields=form.querySelector("[data-route-agent-fields]");
  if(routeFields){const active=status==="route_agent";routeFields.hidden=!active;form.elements.send_agent.disabled=!active;form.elements.send_agent.required=active}
  const blocker=form.querySelector("[data-status-blocker]");if(blocker){blocker.hidden=status!=="blocked";if(source){source.disabled=status!=="blocked";form.elements.blocker_return_actor.disabled=status!=="blocked"||!linked}}
  const opt=form.querySelector("[data-route-schedule-option]");if(opt)opt.disabled=false;
  const schedule=menu?.querySelector("[data-route-schedule]");
  if(schedule)schedule.hidden=!(status==="route_schedule"||(!status&&form.dataset.currentStatus==="scheduled"));
  const change=form.querySelector("[data-status-change]");
  change.disabled=!status||status==="route_schedule"||(status===form.dataset.currentStatus&&!(status==="blocked"&&(reason.value.trim()||linked)));
  change.hidden=status==="route_schedule";
 }
 function statusForms(root=document){for(const form of root.querySelectorAll("[data-status-form]"))statusReason(form)}
 // Reuse the scoped relation-card search; debounce and ignore stale replies.
 const blockerSearches=new WeakMap();
 document.addEventListener("input",e=>{
  const input=e.target.closest("[data-blocker-picker]");if(!input)return;
  const prior=blockerSearches.get(input);if(prior){clearTimeout(prior.timer);prior.controller.abort()}
  const controller=new AbortController(),q=input.value,form=input.closest("form"),list=input.list,status=form.querySelector("[data-blocker-picker-status]");
  list?.replaceChildren();if(!q.trim()){if(status)status.textContent="";return}
  const work={controller,timer:setTimeout(async()=>{
    try{const r=await fetch("/cards/"+encodeURIComponent(input.dataset.blockerPicker)+"/relations/candidates?"+new URLSearchParams({q}),{credentials:"same-origin",signal:controller.signal});if(!r.ok||r.redirected)throw Error("Search unavailable; paste an exact Wall card URL or ID.");const rows=await r.json();if(controller.signal.aborted||!input.isConnected||input.value!==q)return;for(const c of rows){const o=document.createElement("option");o.value=c.id;o.label=c.title+" · "+c.status;list?.append(o)}if(status)status.textContent=rows.length?"Choose a matching card, or paste its exact URL or ID.":"No matching cards.";
    }catch(err){if(!controller.signal.aborted&&input.isConnected&&input.value===q&&status)status.textContent=err.message}
  },250)};blockerSearches.set(input,work)
 });
 function clearStatusError(form){
  const alert=form.querySelector("[data-status-error]");alert.textContent="";alert.hidden=true;
  form.elements.status.removeAttribute("aria-invalid");form.elements.status_reason.removeAttribute("aria-invalid");form.elements.send_agent?.removeAttribute("aria-invalid");form.elements.blocker_source?.removeAttribute("aria-invalid");
 }
 function statusError(form,message,field=form.elements.status){
  const alert=form.querySelector("[data-status-error]");alert.textContent=message;alert.hidden=false;
  field.setAttribute("aria-invalid","true");field.focus({preventScroll:true});
 }
 document.addEventListener("input",e=>{if(["status_reason","blocker_source"].includes(e.target.name)){const f=e.target.closest("[data-status-form]");if(f)statusReason(f)}});
 document.addEventListener("change",e=>{
  const form=e.target.closest("[data-status-form]");
  if(form){if(e.target.name==="status")setScheduleNavigation(form.closest("[data-status-editor]"),"stay");clearStatusError(form);statusReason(form)}
 });
 document.addEventListener("invalid",e=>{
  const form=e.target.closest("[data-status-form]");
  if(form&&e.target.name==="status_reason")statusError(form,"Enter a reason for this status change.",e.target);
 },true);


 for(const event of ["input","change"])document.addEventListener(event,e=>captureReason(e.target.form));
 for(const event of ["paste","drop"])document.addEventListener(event,e=>{
  if(!(e.clipboardData||e.dataTransfer)?.files.length)return;
  const form=e.target.closest?.('form[action="/cards"]');
  form?.querySelector("[data-capture-files]")?.setAttribute("open","");
 },true);
 document.addEventListener("reset",e=>queueMicrotask(()=>captureReason(e.target)));
 captureReasons();statusForms();
 function captureError(message){
  if(!globalCapture){note(message);return}
  const alert=globalCapture.dialog.querySelector("[data-capture-error]");alert.textContent=message;alert.hidden=false;
 }
 function captureFormError(form,message){
  if(globalCapture?.form===form){captureError(message);return}
  const alert=form.querySelector("[data-capture-inline-error]");
  if(alert){alert.textContent=message;alert.hidden=false}else note(message);
 }
 function closeCapture(discard=true){
  if(!globalCapture)return;
  const {dialog,trigger,form}=globalCapture;
  if(discard&&(form.dataset.uploading==="true"||form.dataset.captureSubmitting==="true")){captureError("Wait for the card submission to finish.");return}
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

 const initialURL=splitCardOrigin(location.href,location.href);
 const initialHistoryOrigin=initialURL.card&&!new URL(location.href).searchParams.has("origin")?historyOrigin(history.state,main()?.dataset.draftScope,location.href,location.href):"";
 function syncOrigin(){
  const d=splitCardOrigin(location.href,location.href,main()?.dataset.origin||"");
  if(!d.card)return;
  const state=originHistory(main()?.dataset.draftScope,d.url,location.href,d.origin);
  history.replaceState({...state,wallTab:tab},"",d.url);
 }

 const uploading=()=>Boolean(document.querySelector("main [data-uploading=true],#global-capture-dialog [data-uploading=true]"));
 // Live card-list search shares the existing scoped fragment subscription.
 // Changing the input invalidates the generation immediately (not after the
 // debounce), so neither a slow old result nor an old error can touch the DOM.
 const liveQueueForm=form=>form?.matches("form[data-live-search-fields]");
 function searchNote(form,message){const status=form?.querySelector("[data-live-search-status]");if(status)status.textContent=message;}
 function cancelSearch(){
  clearTimeout(searchTimer);clearTimeout(searchTimeout);
  liveSearch?.controller.abort();liveSearch=null;
 }
 function currentSearch(request){
  return isCurrentSearch(liveSearch,request,generation,route());
 }
 function failSearch(request,message){
  if(!currentSearch(request))return;
  searchNote(request.form,message);cancelSearch();++generation;subscription();
 }
 function applySearch(request,html){
  if(!currentSearch(request))return;
  if(dirty||forkOpen()||editor||globalCapture||parentPreview||main()?.querySelector("[data-local-menu][open]")){
   failSearch(request,"Close the edit or dialog, then retry Find.");return;
  }
  const fresh=new DOMParser().parseFromString(html,"text/html").querySelector("main[data-wall]");
  const restoreFooter=fresh?prepareLiveFooter(main(),fresh):null;
  if(!fresh||!(patchQueue(main(),fresh,[],true)||patchCatalogue(main(),fresh,[],true)||patchDiscussion(main(),fresh,[],"",[],true))){failSearch(request,"Could not update these results. Try Find again.");return}
  const from=request.from,path=request.path;
  if(path!==from){
   const state={...originHistory(main()?.dataset.draftScope,path,location.href,request.origin),wallTab:tab,wallLiveSearch:true};
   if(history.state?.wallLiveSearch)history.replaceState(state,"",path);else history.pushState(state,"",path);
  }
  // The origin links and cards are server-generated for the query actually
  // applied. Drop only the old search draft after a successful read-only result.
  drafts.clearSearch(from);searchNote(request.form,"");cancelSearch();++generation;pending=null;
  document.title=fresh.dataset.title+" · Wall";refreshComposeLink();refreshQueueReturn();captureReasons(main());statusForms(main());restoreFooter?.();
  subscription();note("");
 }
 async function fallbackSearch(request){
  if(!currentSearch(request)||request.fallback)return;
  request.fallback=true;
  try{
   const response=await fetch(request.path,{headers:fragmentHeaders(request.origin),credentials:"same-origin",signal:request.controller.signal});
   if(!currentSearch(request))return;
   if(!response.ok||response.redirected){failSearch(request,"Search expression or session is invalid. Previous results retained.");return}
   const html=await response.text();applySearch(request,html);
  }catch(error){if(currentSearch(request))failSearch(request,"Search unavailable. Previous results retained.");}
 }
 function dispatchSearch(request){
  if(!currentSearch(request))return;
  clearTimeout(searchTimer);clearTimeout(searchTimeout);
  if(socket?.readyState===WebSocket.OPEN){
   subscribed={path:request.path,generation:request.generation,origin:request.origin};
   socket.send(JSON.stringify({type:"subscribe",...subscribed}));
   searchTimeout=setTimeout(()=>fallbackSearch(request),4000);
  }else fallbackSearch(request);
 }
 function queueSearch(form,immediate=false){
  cancelSearch();const generationAtInput=++generation;pending=null;
  const url=new URL(form.action,location.href);url.search=searchQuery(form);
  const request={form,generation:generationAtInput,from:route(),path:url.pathname+url.search,query:searchQuery(form),origin:main()?.dataset.origin||"",controller:new AbortController()};
  liveSearch=request;searchNote(form,"Searching…");
  if(immediate)dispatchSearch(request);else searchTimer=setTimeout(()=>dispatchSearch(request),250);
 }
 function subscription(){
  if(liveSearch){dispatchSearch(liveSearch);return}
  const path=location.pathname==="/"||location.pathname==="/guidance"||location.pathname==="/settings/guidance"||location.pathname==="/projects"||location.pathname==="/groups"||/^\/groups\/[a-f0-9]{32}$/.test(location.pathname)||location.pathname.startsWith("/collections/")||/^\/cards\/[a-f0-9]{32}$/.test(location.pathname)?route():"";
  subscribed={path,generation,origin:main()?.dataset.card?main().dataset.origin||"":""};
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
 function replace(html,live=false,forceFrames=[],preserveFrames=[],hydrateOrigin=false){
  const doc=new DOMParser().parseFromString(html,"text/html"),next=doc.querySelector("main[data-wall]");
  if(!next)return false;
  const incremental=live||hydrateOrigin;
  const restoreFooter=live?prepareLiveFooter(main(),next):null;
  if(incremental&&!forceFrames.length&&sameServerFragment(main(),next))return true;
  const oldReply=replyForm(),oldSearch=searchForm(),wasDirty=dirtyForms.has(oldReply);
  if(preserveFrames.length){
    if(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor,preserveFrames)){note("Comment saved. Your reply draft is retained; finish or discard it before refreshing.");return false}
  }else if(!incremental||(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor)&&!patchQueue(main(),next,forceFrames)&&!patchCatalogue(main(),next,forceFrames))){main().replaceWith(next);rememberDiscussion(next)}
  observeCardChrome();
  document.title=next.dataset.title+" · Wall";refreshComposeLink();refreshQueueReturn();captureReasons(main());statusForms(main());restoreFooter?.();if(preserveFrames.length){for(const f of dirtyForms)if(!f.isConnected)dirtyForms.delete(f);dirty=dirtyForms.size>0;}else{dirtyForms.clear();restoreDrafts(oldReply,wasDirty);}
  if(live&&searchForm()&&searchForm()!==oldSearch)drafts.restoreSearch(searchForm(),route());
  pending=null;note("");observePresentedPosts();return true;
 }
 function offer(event){
  pending=event;note("New activity. ");
  const button=document.createElement("button");button.type="button";button.textContent="Apply update";
  button.addEventListener("click",()=>{if(uploading()){note("Wait for the attachment upload to finish.");return}if(editor||globalCapture||parentPreview||main()?.querySelector("[data-local-menu][open]")){note("Close the dialog before applying updates.");return}const discardOther=otherDirty();if(!canLeave())return;if(pending&&pending.generation===generation&&pending.path===route())replace(pending.html,!discardOther)});
  status().append(button);
 }
 async function responseError(r){const doc=new DOMParser().parseFromString(await r.text(),"text/html");return doc.querySelector("[data-wall-error]")?.textContent.trim()||"Request failed ("+r.status+")"}
 async function navigate(url,push=true,force=false,opened=true,forceFrames=[],tokenHint=undefined,preserveFrames=[],hydrateOrigin=false){
  if(uploading()){note("Wait for the attachment upload to finish.");return}
  if(!force&&dirty){note("Finish your edit before navigating.");return}
  let dest=splitCardOrigin(url,location.href,tokenHint||"");
  if(dest.card&&!dest.origin&&tokenHint===undefined)dest=splitCardOrigin(dest.url,location.href,main()?.dataset.origin||"");
  if(parentPreview)closeParentPreview();cancelSearch();const n=++generation;pending=null;
  try{
   const r=await fetch(dest.url,{headers:fragmentHeaders(dest.origin),credentials:"same-origin"});
   if(new URL(r.url).pathname==="/login"){if(preserveFrames.length){note("Session expired. Your reply draft is retained.");return}location.assign(new URL(r.url).pathname+new URL(r.url).search);return}
   if(!r.ok){if(force&&!preserveFrames.length){location.assign(dest.url);return}throw Error(await responseError(r))}
   const html=await r.text();if(n!==generation||(!force&&dirty))return;
   if(!replace(html,forceFrames.length>0,forceFrames,preserveFrames,hydrateOrigin))return;
   if(push)history.pushState({wallTab:tab},"",splitCardOrigin(r.redirected?r.url:dest.url,location.href).url);
   syncOrigin();if(searchForm())drafts.restoreSearch(searchForm(),route());if(opened)openPostAnchor();else explicitPostAnchor="";subscription();if(opened)openedCard();
  }catch(e){note(e.message);subscription()}
 }

 function edited(e){
  const f=e.target.closest("main form,#global-capture-dialog form");
  if(!f||e.target.closest("#fork-dialog"))return;
  if(f.matches("form[data-search]")){drafts.saveSearch(f,route());if(liveQueueForm(f)&&searchFields(f).includes(e.target.name)){if(e.isComposing){cancelSearch();++generation}else queueSearch(f)}return}
  dirty=true;dirtyForms.add(f);
  if(f.matches("form[data-reply]"))drafts.saveReply(f);
 }
 document.addEventListener("input",edited);
 document.addEventListener("change",edited);
 document.addEventListener("click",e=>{
  const button=e.target.closest("[data-discard-reply-draft]");
  if(!button)return;const f=button.closest("form[data-reply]");
  if(f&&confirm("Discard this card's saved unsent draft?")){drafts.clearReply(f,true);dirtyForms.delete(f);dirty=dirtyForms.size>0;f.elements.body.focus()}
 });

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
   dialog.querySelector("#fork-heading").textContent=trigger.dataset.postId?"Fork comment #"+trigger.dataset.postId:"Duplicate card";
   dialog.querySelector("[data-fork-submit]").textContent=trigger.dataset.postId?"Fork into a new card":"Duplicate card";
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
 document.addEventListener("click",e=>{const a=e.target.closest("a[data-nav],a[data-wall-origin]");if(e.defaultPrevented||!a||a.matches("[data-supersede-load]")||(a.target&&a.target!=="_self")||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0)return;e.preventDefault();if(uploading()){note("Wait for the attachment upload to finish.");return}if(!canLeave())return;const menu=a.closest("details.account-menu");if(menu)menu.open=false;if(editor)closeEditor();navigate(a.href,true,true,true,[],a.dataset.wallOrigin)});
 function prepareReplySchedule(f){
  if(f.dataset.uploading==="true"||f.dataset.replySubmitting==="true")return;
  const option=f.querySelector("[data-reply-schedule-option]");
  if(option&&!option.dataset.unavailable)option.disabled=false;
  const disposition=f.elements.reply_disposition.value;
  const picker=f.querySelector("[data-reply-agent-picker]");if(picker)picker.hidden=disposition!=="queue_agent";
  const panel=f.querySelector("[data-reply-schedule]");
  const active=disposition==="schedule";
  const button=f.querySelector("[data-reply-submit]");
  if(!active){const label=replySubmitLabel(disposition,f.elements.reply_navigation?.value);if(button.textContent!==label)button.textContent=label}
  if(!panel)return;
  panel.hidden=!active;
  const confirmed=Boolean(f.elements.reply_schedule_token.value);
  panel.querySelector("[data-reply-schedule-choose]").hidden=confirmed;
  panel.querySelector("[data-reply-schedule-confirm]").hidden=!confirmed;
  if(active){const label=replySubmitLabel(disposition,f.elements.reply_navigation?.value,confirmed);if(button.textContent!==label)button.textContent=label;}
 }
 // A newly swapped reply frame has native controls disabled until enhanced.
 const enableReplySchedules=()=>{for(const f of document.querySelectorAll("form[data-reply]"))prepareReplySchedule(f)};
 new MutationObserver(enableReplySchedules).observe(document.body,{childList:true,subtree:true});
 enableReplySchedules();
 document.addEventListener("change",e=>{
  const f=e.target.closest("form[data-reply]");
  if(f&&["reply_disposition","reply_agent","reply_navigation"].includes(e.target.name))prepareReplySchedule(f);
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
  if(f.matches('form[action="/logout"]')){try{sessionStorage.removeItem(queueReturnKey())}catch{};drafts.clearAll();dirtyForms.clear();dirty=false;return}
  if(globalCapture?.form===f&&(!preserveReply()||(otherDirty(f)&&!confirm("Discard other unsaved edits and open the new card?")))){e.preventDefault();return}
  if(f.matches("form[data-reply]")&&f.elements.reply_disposition.value==="schedule"&&!f.elements.reply_schedule_token.value){
   e.preventDefault();await previewReplySchedule(f);return;
  }
  if(f.matches("form[data-schedule-preview]")&&(editor?.content.contains(f)||f.closest("[data-route-schedule]"))){
   e.preventDefault();if(f.dataset.previewing)return;const active=editor,local=f.closest("[data-status-editor]");f.dataset.previewing="1";
   const alert=f.querySelector("[data-schedule-error]");alert.textContent="";
   try{const r=await fetch(f.action,{method:"POST",body:new FormData(f),credentials:"same-origin",headers:{"X-Wall-Fragment":"1"}});if(!r.ok||r.redirected)throw Error(await responseError(r));const panel=new DOMParser().parseFromString(await r.text(),"text/html").querySelector("[data-schedule-confirm]");if(!panel)throw Error("No schedule preview returned.");if((local?.isConnected&&local.open)||(!local&&editor===active)){f.hidden=true;f.after(panel);dirtyForms.delete(f);dirty=dirtyForms.size>0;panel.querySelector("button").focus();}}
   catch(err){if((local?.isConnected&&local.open)||(!local&&editor===active))alert.textContent=err.message}finally{delete f.dataset.previewing}return;
  }
  if(f.matches("#fork-dialog form[data-fork-form]")){
   e.preventDefault();if(forkSubmitting)return;
   if(!canLeave("Fork and discard other unsaved edits?"))return;
   const dialog=forkDialog(),error=dialog.querySelector("[data-fork-error]");
   forkSubmitting=true;error.hidden=true;error.textContent="";
   const buttons=Array.from(f.querySelectorAll("button"));buttons.forEach(b=>b.disabled=true);
   try{
    const r=await fetch(f.action,{method:"POST",body:new FormData(f),credentials:"same-origin"});
    if(new URL(r.url).pathname==="/login"){location.assign(new URL(r.url).pathname+new URL(r.url).search);return}
    if(!r.ok)throw Error(await responseError(r));
    // The explicit fork navigates away. Keep any unrelated draft intact
    // until the owner confirms they want to leave it.
    dialog.close();navigate(r.url,true,true,true,[],f.elements.origin?.value);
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
    await navigate(dest.href,dest.href!==location.href,true,false,postID?[postID]:[],f.elements.origin?.value,preserveReply?["reply"]:[]);
    const fresh=postID&&document.getElementById(postID);
    if(fresh){
     const target=fresh.matches("details:not([open])")?fresh.querySelector(":scope > summary"):labelEditor?fresh.querySelector("[data-comment-label-editor] > summary"):local?fresh.querySelector("[data-comment-role-editor] > summary"):fresh.querySelectorAll("[data-comment-menu] > summary")[Math.max(0,index)];
     target?.focus();
    }
   }catch(error){if(alert){alert.textContent=error.message;alert.hidden=false}note(error.message)}
   finally{delete f.dataset.commentSubmitting;if(active)active.submitting=false;buttons.forEach(b=>b.disabled=false)}
   return;
  }
  if(f.matches("form[data-rule-editor]")){
   e.preventDefault();const active=editor?.content.contains(f)?editor:null;if(active?.submitting||f.dataset.ruleSubmitting)return;
   const alert=f.querySelector("[data-rule-error]");alert.hidden=true;alert.textContent="";
   const body=new FormData(f,e.submitter),buttons=[...f.querySelectorAll("button")];
   const event=body.get("rule_event");let committed=false;
   dirty=true;dirtyForms.add(f);f.dataset.ruleSubmitting="true";if(active)active.submitting=true;buttons.forEach(b=>b.disabled=true);
   try{
    const r=await fetch(f.action,{method:"POST",body,credentials:"same-origin",headers:{"X-Wall-Rule":"1"}});
    if(new URL(r.url,location.href).pathname==="/login")throw Error("Session expired. Sign in separately before retrying.");
    if(!r.ok)throw Error(await responseError(r));
    const id=r.headers.get("X-Wall-Rule-ID"),dest=new URL(r.headers.get("X-Wall-Rule-Location")||"",location.href);
    if(r.status!==204||!/^\d+$/.test(id||"")||dest.origin!==location.origin||dest.pathname!==location.pathname||dest.searchParams.get("tab")!=="rules"||(event!==null&&r.headers.get("X-Wall-Rule-Event")!==event))throw Error(event!==null?"No rule save receipt received. Retry the unchanged submission or check the card.":"No rule save receipt received. Check the card before retrying.");
    committed=true;
    if(event!==null){
     // Confirmed commit only: a deliberate subsequent new rule gets a
     // new token even if the fragment refresh is delayed or unavailable.
     f.reset();const nextEvent=Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,"0")).join("");
     f.elements.rule_event.defaultValue=nextEvent;f.elements.rule_event.value=nextEvent;
    }
    if(active){active.submitting=false;closeEditor(false)}
    dirty=false;dirtyForms.clear();
    // Prefer the committed WSS snapshot; only fetch if the socket is delayed
    // or disconnected. Never replace the draft before the save receipt.
    const rowID="rule-"+id,currentGeneration=generation;
    if(pending?.generation===generation&&pending.path===route()&&new DOMParser().parseFromString(pending.html,"text/html").getElementById(rowID))replace(pending.html,true,["rules"]);
    if(!document.getElementById(rowID))await new Promise(resolve=>setTimeout(resolve,600));
    if(currentGeneration===generation&&!document.getElementById(rowID))await navigate(dest.href,dest.href!==location.href,true,false,["rules"]);
   }catch(err){const message=committed?"Rule saved; refresh this card to see the committed result.":event!==null&&err instanceof TypeError?"Rule save not confirmed. Retry the unchanged submission or check the card.":err.message;alert.textContent=message;alert.hidden=false;markRuleError(f,message,true);note(message)}
   finally{delete f.dataset.ruleSubmitting;if(active)active.submitting=false;buttons.forEach(b=>b.disabled=false)}
   return;
  }
  if(f.matches("form[data-search]")){e.preventDefault();if(liveQueueForm(f)){queueSearch(f,true);return}drafts.clearSearch(route());const u=new URL(f.action);const data=new FormData(f,e.submitter);if(f.matches("[data-query-compose]")){data.delete("field");data.delete("value");data.delete("add")}u.search=new URLSearchParams(data);navigate(u.href,true,true);return}
  const actionURL=new URL(f.action,location.href);
  const contextual=f.method.toLowerCase()==="post"&&actionURL.origin===location.origin&&/^\/cards\/[a-f0-9]{32}(?:\/.*)?$/.test(actionURL.pathname)&&Boolean(f.elements.origin?.value);
  if(!f.matches("form[data-async]")&&!contextual){dirtyForms.delete(f);dirty=dirtyForms.size>0;return;}
  if(f.matches("form[data-reply]")&&!drafts.readyReply(f)){e.preventDefault();return}
  if(f.matches("form[data-attachment-editor]")&&f.elements.attachment.files.length){
   e.preventDefault();dirty=true;dirtyForms.add(f);
   if(f.dataset.uploading==="true"||f.dataset.captureSubmitting==="true")return;
   const capture=f.matches('form[action="/cards"]');
   if(capture)f.dataset.captureSubmitting="true";
   try{
    if(f.matches("form[data-reply]"))drafts.saveReply(f,true);
    const url=await submitAttachmentEditor(f);
    if(capture){
     if(!/^\/cards\/[a-f0-9]{32}$/.test(new URL(url,location.href).pathname))throw Error("No card creation receipt received. Draft retained; check the queue before retrying.");
     const submit=f.querySelector(".capture-actions button:not([data-capture-cancel])");if(submit)submit.disabled=true;
    }
    if(f.matches("form[data-reply]")){drafts.clearReply(f);dirtyForms.delete(f)}
    if(editor&&editor.content.contains(f))closeEditor(false);
    if(globalCapture?.form===f)closeCapture(false);
    dirtyForms.delete(f);dirty=dirtyForms.size>0;const sameCard=new URL(url,location.href).pathname===location.pathname;navigate(url,splitCardOrigin(url,location.href).url!==location.href,true,!sameCard&&f.matches("[data-reply]"),sameCard&&f.closest("#reply")?["reply"]:[],f.elements.origin?.value||f.elements.compose_context?.value);
   }catch(e){if(capture){delete f.dataset.captureSubmitting;captureFormError(f,e.message)}else if(f.matches("[data-reply]")){replyError(f,e.message)}else note(e.message)}
   return;
  }
  e.preventDefault();if(f.dataset.replySubmitting==="true"||f.dataset.statusSubmitting==="true"||f.dataset.captureSubmitting==="true")return;if(uploading()){note("Wait for the attachment upload to finish.");return}if(f.matches('form[action$="/read"]'))await readOpening;const statusForm=f.matches("[data-status-form]"),keepReply=Boolean((statusForm||f.matches("[data-routing-preference]")||f.closest("[data-route-schedule]"))&&[...dirtyForms].some(other=>other.matches("form[data-reply]")));const footer=f.matches('form[data-footer-action]'),footerNav=footer?f.closest('.footer-actions'):null;if(footerNav?.dataset.submitting)return;if((footer?footerHasDraft(f):f.closest(".card-header,.card-actions-menu,.queue-label-editor,form[data-close-next]")&&(!preserveReply()||otherDirty(f)))&&!confirm("Discard other unsaved edits and continue?"))return;if(footerNav)footerNav.dataset.submitting="true";if(statusForm){clearStatusError(f);f.dataset.statusSubmitting="true";dirtyForms.add(f)}dirty=true;
  const scheduleSave=Boolean(f.elements.schedule_token&&f.closest("[data-schedule-confirm]"));if(scheduleSave){f.dataset.statusSubmitting="true";dirtyForms.add(f)}
  const isCapture=f.matches('form[action="/cards"]'),captureSubmit=isCapture?f.querySelector(".capture-actions button:not([data-capture-cancel])"):null;
  let captureSaved=false;
  try{const reply=f.matches("[data-reply]");if(reply){f.dataset.replySubmitting="true";dirtyForms.add(f);drafts.saveReply(f,true)}
    const body=new FormData(f,e.submitter);
    if(isCapture){f.dataset.captureSubmitting="true";dirtyForms.add(f);f.querySelector("[data-capture-inline-error]")?.setAttribute("hidden","");globalCapture?.dialog.querySelector("[data-capture-error]")?.setAttribute("hidden","");if(captureSubmit)captureSubmit.disabled=true}
    const r=await fetch(f.getAttribute("action"),{method:"POST",body,credentials:"same-origin",headers:reply?{"X-Wall-Reply":"1"}:scheduleSave?{"X-Wall-Schedule":"1"}:{}});
    if(!r.ok)throw Error(await responseError(r));
    if(statusForm&&(!r.redirected||new URL(r.url).pathname==="/login"))throw Error("Status not confirmed. Sign in or reload before retrying.");
    let dest=r.url;
    const post=actionURL.pathname.match(/\/posts\/(\d+)\/(done|kind|labels)$/);
    if(post){const u=new URL(dest,location.href);if(!u.hash)u.hash="post-"+post[1];dest=u.href}
    if(isCapture){
      if(!r.redirected||!/^\/cards\/[a-f0-9]{32}$/.test(new URL(r.url,location.href).pathname))throw Error("No card creation receipt received. Your draft is retained; sign in separately if needed or check the queue before retrying.");
      captureSaved=true;
    }
    if(reply){
      if(r.url&&new URL(r.url).pathname==="/login")throw Error("Session expired. Your draft is retained; sign in separately before retrying.");
      if(r.status!==204||!r.headers.get("X-Wall-Reply-Location")||!r.headers.get("X-Wall-Reply-Post"))throw Error("No save receipt received. Draft retained. Check the card or retry the same submission.");
      dest=new URL(r.headers.get("X-Wall-Reply-Location"),location.href).href;drafts.clearReply(f);dirtyForms.delete(f);
    }
    if(scheduleSave){if(r.status!==204||!r.headers.get("X-Wall-Schedule-Location")||!r.headers.get("X-Wall-Schedule-Timer"))throw Error("No timer save receipt received. Stay here and retry the same confirmed preview.");dest=new URL(r.headers.get("X-Wall-Schedule-Location"),location.href).href;}
    const sameCard=new URL(dest,location.href).pathname===location.pathname;
    const frame=f.closest("[id^=post-]")||f.closest("[data-wall-frame],#reply");if(editor&&editor.content.contains(f))closeEditor(false);if(globalCapture?.form===f)closeCapture(false);if(statusForm)f.closest("[data-status-editor]").open=false;dirtyForms.delete(f);dirty=dirtyForms.size>0;await navigate(dest,splitCardOrigin(dest,location.href).url!==location.href,true,!sameCard&&(reply||scheduleSave),sameCard&&frame?[frame.dataset.wallFrame||frame.id]:[],f.elements.origin?.value||f.elements.compose_context?.value,sameCard&&keepReply?["reply"]:[]);if(statusForm)main()?.querySelector("[data-status-editor] > summary")?.focus({preventScroll:true})}catch(e){if(isCapture)captureFormError(f,e.message);else if(f.matches("[data-reply]")){replyError(f,e.message)}else if(statusForm)statusError(f,e.message,f.elements.status.value==="route_agent"?f.elements.send_agent:f.elements.status.value==="blocked"&&f.elements.blocker_source?.value?f.elements.blocker_source:f.elements.status);else if(f.closest("[data-schedule-confirm]")){f.closest("[data-schedule-confirm]").querySelector("[data-schedule-confirm-error]").textContent=e.message}else note(e.message)}finally{delete f.dataset.replySubmitting;delete f.dataset.statusSubmitting;if(!captureSaved){delete f.dataset.captureSubmitting;if(captureSubmit)captureSubmit.disabled=false};if(footerNav)delete footerNav.dataset.submitting}
 });
 function closeCardMenu(menu){
  if(!menu||menu.querySelector("[data-comment-submitting=true],[data-status-submitting=true]"))return;
  if(editor?.details===menu){closeEditor();return}
  const localSchedule=menu.querySelector("[data-route-schedule]");if(localSchedule){localSchedule.querySelector("[data-schedule-confirm]")?.remove();const preview=localSchedule.querySelector("[data-schedule-preview]");if(preview)preview.hidden=false;setScheduleNavigation(menu,"stay");}
  for(const f of menu.querySelectorAll("form")){f.reset();dirtyForms.delete(f);if(f.matches("[data-status-form]")){clearStatusError(f);statusReason(f)}}
  for(const alert of menu.querySelectorAll("[data-comment-error]")){alert.hidden=true;alert.textContent=""}
  dirty=dirtyForms.size>0;menu.open=false;menu.querySelector("summary").focus();
 }
 document.addEventListener("click",e=>{const edit=e.target.closest("[data-schedule-edit]"),local=edit?.closest("[data-route-schedule]");if(edit&&(editor?.content.contains(edit)||local)){e.preventDefault();edit.closest("[data-schedule-confirm]").remove();const form=(local||editor.content).querySelector("[data-schedule-preview]");form.hidden=false;form.querySelector("select").focus()}});
 document.addEventListener("click",e=>{const button=e.target.closest("[data-close-card-menu]");if(button){e.preventDefault();closeCardMenu(button.closest("details.card-menu"))}});
 document.addEventListener("click",e=>{
  const trigger=e.target.closest("[data-open-routing]");if(!trigger)return;
  e.preventDefault();trigger.closest(".card-actions-menu,.footer-menu")?.removeAttribute("open");
  queueMicrotask(()=>{
   const menu=main()?.querySelector(".card-header [data-status-editor]"),form=menu?.querySelector("[data-status-form]");
   if(!menu||!form)return;menu.open=true;
   if(trigger.dataset.openRouting==="preference"){const pref=menu.querySelector(".routing-preference");if(pref){pref.open=true;pref.querySelector("select")?.focus({preventScroll:true})}}
   else {form.elements.status.value=trigger.dataset.openRouting;statusReason(form);if(trigger.dataset.openRouting==="route_schedule"){const local=menu.querySelector("[data-route-schedule]");local?.querySelector("[data-schedule-confirm]")?.remove();const preview=local?.querySelector("[data-schedule-preview]");if(preview)preview.hidden=false;setScheduleNavigation(menu,trigger.hasAttribute("data-snooze-next")?"next":"stay")}form.elements.status.focus({preventScroll:true})}
  });
 });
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
 window.addEventListener("beforeunload",e=>{
  const f=dirtyReply();
  if(f)drafts.saveReply(f);
  if((otherDirty()&&(globalCapture||main()?.querySelector("form[data-attachment-editor]")))||(f&&!drafts.reloadSafe(f))||uploading()){e.preventDefault();e.returnValue=""}
 });
 window.addEventListener("popstate",()=>{
  if(!canLeave()){
   if(subscribed?.path)history.pushState({...originHistory(main()?.dataset.draftScope,subscribed.path,location.href,subscribed.origin),wallTab:tab},"",subscribed.path);
   return;
  }
  if(globalCapture)closeCapture(false);
  navigate(location.href,false,true,true,[],historyOrigin(history.state,main()?.dataset.draftScope,location.href,location.href))
 });

 let reconnect;
 function connect(){
  const u=new URL("/ws",location.href);u.protocol=location.protocol==="https:"?"wss:":"ws:";
  const ws=new WebSocket(u);socket=ws;let beat;
  ws.onopen=()=>{subscription();beat=setInterval(()=>ws.readyState===1&&ws.send("ping"),20000)};
  ws.onmessage=e=>{
   if(socket!==ws)return;
   let event;try{event=JSON.parse(e.data)}catch{return}
   if(isSearchFragment(liveSearch,event)){
    const request=liveSearch;
    if(event.type==="fragment_error"){failSearch(request,"Search expression is invalid or unavailable. Previous results retained.");return}
    if(event.type==="fragment"&&typeof event.html==="string"){applySearch(request,event.html);return}
   }
   if(event.type==="heartbeat"||!subscribed||event.generation!==generation||event.path!==route()||event.path!==subscribed.path)return;
   if(event.type==="fragment_error"){note("Cannot refresh this view live. Reload when ready.");return}
   if(event.type!=="fragment"||typeof event.html!=="string")return;
   const next=new DOMParser().parseFromString(event.html,"text/html").querySelector("main[data-wall]");
   if(sameServerFragment(main(),next)){if(pending){pending=null;note("")}return;}
   if(dirty||forkOpen()||editor||globalCapture||parentPreview||main()?.querySelector("[data-local-menu][open]"))offer(event);else replace(event.html,true);
  };
  ws.onclose=()=>{clearInterval(beat);clearTimeout(reconnect);reconnect=setTimeout(connect,5000)};
 }
 restoreDrafts();
 const earlySearch=restoreStartupSearch(searchForm(),route(),drafts);
 const startConnection=()=>{
  connect();
  if(earlySearch&&liveQueueForm(searchForm()))queueSearch(searchForm());
 };
 if(initialHistoryOrigin&&initialHistoryOrigin!==main()?.dataset.origin){
  // Restore cached origin on the same DOM as the initial server view. Do
  // not subscribe before restoring: an old-origin fragment can otherwise
  // race the hydration request and a full replacement discards early clicks.
  navigate(location.href,false,true,true,[],initialHistoryOrigin,[],true).finally(startConnection);
 }else{startConnection();syncOrigin();openPostAnchor();openedCard()}

})();

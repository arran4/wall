// Install post controls before SPA navigation or live discussion fragments.
import "./post-blocks.mjs";
import {installVersionReload, protectedDOM} from "./version-reload.mjs";
import {isCurrentSearch,isSearchFragment,searchFields,searchQuery,restoreStartupSearch} from "./live-search.mjs";
import {installWordQuerySuggestions} from "./word-query.mjs";
import {installShortcutEditor} from "./shortcut-editor.mjs";
import {installBulkRead} from "./bulk-read.mjs";
import {createSessionDrafts} from "./session-drafts.mjs";
import {replySubmitLabel,optionSubmitLabel,createFooterChoiceModel,resolveFooterAgent} from "./reply-navigation.mjs";
import {splitCardOrigin,originHistory,historyOrigin,fragmentHeaders,queueReturnDestination} from "./queue-origin.mjs";
import {installCardCopy} from "./card-copy.mjs";
import { installImageViewer } from "./image-viewer.mjs";
import { openRuleEditor, markRuleError } from "./rule-editor.mjs";
import { installChipEditor } from "./chip-editor.mjs";
import { patchDiscussion, patchQueue, patchCatalogue, sameServerFragment, rememberDiscussion, liveFragmentImpact, protectedFragmentImpact } from "./discussion-fragments.mjs";
import { installAttachmentEditor, submitAttachmentEditor } from "./attachment-editor.mjs";
import {installScheduleFields} from "./schedule-fields.mjs";

import {installKeyboardShortcuts} from "./keyboard-shortcuts.mjs";
import {installActivityExpiry} from "./activity-lease.mjs";
import {createLiveConnection} from "./live-connection.mjs";
import {createCardTitleCounter} from "./card-title-counter.mjs";
(() => {
 const main=()=>document.querySelector("main[data-wall]"), status=()=>document.getElementById("updates");
 if(!status()||location.pathname==="/oauth/consent")return;
 const titleCounter=createCardTitleCounter();
 const tabActive=()=>document.visibilityState==="visible"&&document.hasFocus();
 function observeCardTitle(snapshot){
  const card=snapshot?.hasAttribute("data-other-post-count")?snapshot.dataset.card:"";
  titleCounter.observe(card,Number(snapshot?.dataset.otherPostCount),tabActive());
 }
 function renderCardTitle(view=main()){
  if(view)document.title=titleCounter.title(view.dataset.title||"");
 }
 function syncCardTitle(view=main()){
  observeCardTitle(view);renderCardTitle(view);
 }
 function acknowledgeCardTitle(){
  if(tabActive()){titleCounter.acknowledge();renderCardTitle()}
 }
 syncCardTitle();
 window.addEventListener("focus",acknowledgeCardTitle);
 document.addEventListener("visibilitychange",acknowledgeCardTitle);
 window.addEventListener("pageshow",acknowledgeCardTitle);
 installActivityExpiry();
 installKeyboardShortcuts(document);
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
  const hash=location.hash;explicitPostAnchor=hash;if(hash==="#reply"){const composer=document.querySelector("#reply");if(composer)setFooterMode(composer,"reply");return}if(/^#rule-[0-9]+$/.test(hash)){document.getElementById(hash.slice(1))?.scrollIntoView({block:"nearest"});return}if(!/^#post-[0-9]+$/.test(hash))return;
  const post=document.getElementById(hash.slice(1));
  if(post?.matches("details.resolved-post"))post.open=true;
  post?.scrollIntoView({block:"nearest"});
 }
 window.addEventListener("hashchange",openPostAnchor);
 installCardCopy(document);
 installImageViewer(document);
 installAttachmentEditor(document);
 installChipEditor(document);
 const syncScheduleFields=installScheduleFields(document);
 let dirty=false,generation=1,pending=null,socket=null,subscribed=null;
 let liveSearch=null,searchTimer=null,searchTimeout=null;
 const dirtyForms=new Set(), liveSubmitting=new Set();
 installWordQuerySuggestions(document);
 installShortcutEditor(document,form=>{dirtyForms.delete(form);dirty=dirtyForms.size>0});
 installBulkRead(document);
 const replyForm=()=>main()?.querySelector("form[data-reply]");
 const searchForm=()=>main()?.querySelector("form[data-search]");
 const dirtyReply=()=>{const f=replyForm();return f&&dirtyForms.has(f)?f:null};
 function restoreDrafts(oldReply=null,wasDirty=false){
  const f=replyForm();
  if(f&&(f===oldReply?wasDirty:drafts.restoreReply(f)))dirtyForms.add(f);
  if(f?.dataset.replyRestoredAttempt==="true"&&f!==oldReply)f.closest("#reply").dataset.footerMode="reply";
  syncScheduleFields();
  syncFooter();
  dirty=dirtyForms.size>0;
 }
 function preserveReply(){
  const f=dirtyReply();
  return !f||drafts.saveReply(f);
 }
 function otherDirty(except=null){return [...dirtyForms].some(f=>f.isConnected&&f!==except&&!f.matches("form[data-reply],form[data-search]"))}
 function canLeave(message="Discard unsaved edit?"){
  if(footerAttempt&&footerAttempt.card===main()?.dataset.card){note("Retry the pending Options action before leaving this card.");return false}
  if(uploading()||replyForm()?.dataset.replySubmitting==="true"){note("Wait for the current submission to finish.");return false}
  if(!preserveReply()){if(!confirm("The reply draft could not be saved. Discard it?"))return false;drafts.clearReply(replyForm(),true);dirtyForms.delete(replyForm())}
  return !otherDirty()||confirm(message);
 }

 let opening=false,readOpening=Promise.resolve();
 function maybeReadOpenedCard(){
  if(!opening||document.visibilityState!=="visible")return;
  opening=false;
  const card=main()?.dataset.card,header=main()?.querySelector("[data-wall-frame=thread]")&&main()?.querySelector(".card-header");
  if(!card||!header||(header.dataset.unread!=="true"&&header.dataset.readRecorded==="true"))return;
  const form=new URLSearchParams({csrf:header.dataset.readCsrf,read_state:"opened",through:header.dataset.readThrough});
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
  if(!editor||editor.submitting||(reset&&editor.content.querySelector("[data-status-submitting=true]")))return;
  const {details,summary,dialog,content,ruleCleanup,returnFocus,queueConflict}=editor;editor=null;ruleCleanup?.();
  const schedule=content.querySelector("[data-schedule-preview]");if(schedule){content.querySelector("[data-schedule-confirm]")?.remove();schedule.hidden=false;const err=schedule.querySelector("[data-schedule-error]");if(err)err.textContent="";}
  if(reset)for(const f of content.querySelectorAll("form")){f.reset();dirtyForms.delete(f);const sharing=f.querySelector("[data-sharing-search]");if(sharing){sharing.setCustomValidity("");f.elements.selection.value="";f.elements.snapshot.value="";for(const button of f.querySelectorAll("button[name=action]"))button.disabled=true;f.querySelector("[data-sharing-preview]").textContent="Choose a connection to review every agent covered by its exact tag.";} for(const error of f.querySelectorAll("[data-card-edit-error]")){error.hidden=true;error.textContent=""}}
  if(details.hasAttribute("data-comment-menu")||details.hasAttribute("data-queue-row-menu")||details.hasAttribute("data-card-edit")||details.hasAttribute("data-sharing-editor"))for(const section of content.querySelectorAll("details"))section.open=false;
  if(details.hasAttribute("data-queue-row-menu")){const error=content.querySelector("[data-queue-action-error]");if(error){error.hidden=true;error.textContent=""}}
  for(const picker of content.querySelectorAll("[data-supersede-picker]")){picker.querySelector("[data-supersede-result]").replaceChildren();picker.querySelector("p").hidden=false;picker.querySelector("[data-supersede-error]").hidden=true;}
  dialog.close();for(const node of [...content.childNodes])details.insertBefore(node,dialog);
  dialog.remove();details.open=false;dirty=dirtyForms.size>0;(returnFocus?.isConnected?returnFocus:summary).focus();
  if(reset&&queueConflict&&!dirty){if(pending?.generation===generation&&pending.path===route())offer(pending);else void refreshRejectedQueue(details.dataset.queueRowMenu);}
 }
 document.addEventListener("click",e=>{
  const summary=e.target.closest("details[data-dialog-editor]>summary");
  if(!summary||editor||forkOpen()||typeof HTMLDialogElement==="undefined"||!HTMLDialogElement.prototype.showModal)return;
  e.preventDefault();
  const details=summary.parentElement,dialog=document.createElement("dialog"),heading=document.createElement("h2"),content=document.createElement("div"),cancel=document.createElement("button");
  dialog.className="wall-editor-dialog";dialog.setAttribute("aria-labelledby","wall-editor-title");heading.id="wall-editor-title";heading.textContent=details.hasAttribute("data-card-schedule-editor")?"Snooze / Schedule":details.hasAttribute("data-sharing-editor")?"Access / Sharing":summary.hasAttribute("aria-label")&&details.hasAttribute("data-queue-row-menu")?summary.getAttribute("aria-label"):summary.textContent.trim();
  if(details.hasAttribute("data-comment-menu")){const post=details.closest(".post")?.closest("[id^=post-]");if(post)heading.textContent+=" · #"+post.id.slice(5)}
  cancel.type="button";cancel.className="dialog-close";cancel.textContent="Close";
  details.open=true;for(const node of [...details.childNodes])if(node!==summary)content.append(node);
  if(!content.querySelector("[data-close-card-menu]"))dialog.append(heading,content,cancel);else dialog.append(heading,content);
  details.append(dialog);editor={details,summary,dialog,content};const ruleForm=content.querySelector("[data-rule-editor]");if(ruleForm){cancel.textContent="Cancel";editor.ruleCleanup=openRuleEditor(ruleForm)}dialog.showModal();
  cancel.addEventListener("click",()=>closeEditor());
  dialog.addEventListener("cancel",event=>{event.preventDefault();closeEditor()});
 });

 document.addEventListener("click",e=>{
  const trigger=e.target.closest("[data-sharing-trigger]");if(!trigger)return;
  e.preventDefault();if(editor?.details.hasAttribute("data-card-edit")){if(!canLeave())return;closeEditor();}
  if(editor)return;
  const target=[...document.querySelectorAll("[data-sharing-editor]")].find(el=>el.dataset.sharingEditor===trigger.dataset.sharingTrigger);
  const summary=target?.querySelector(":scope > summary");if(!summary)return;summary.click();
  if(editor?.details!==target)return;
  editor.returnFocus=trigger.closest("[data-card-edit]")?summary:trigger;
  if(trigger.dataset.sharingFocus){
   const row=[...editor.content.querySelectorAll("[data-sharing-row]")].find(el=>el.dataset.sharingRow===trigger.dataset.sharingFocus);
   row?.scrollIntoView({block:"nearest"});row?.focus({preventScroll:true});
  }
 });
 document.addEventListener("input",e=>{
  const input=e.target.closest("[data-sharing-search]");if(!input)return;
  const form=input.form,catalog=document.getElementById("sharing-agent-catalog"),option=[...catalog?.options||[]].find(o=>o.value===input.value);
  form.elements.selection.value=option?.dataset.selection||"";form.elements.snapshot.value=option?.dataset.snapshot||"";
  input.setCustomValidity(input.value&&!option?"Choose an existing agent connection from the suggestions.":"");
  for(const button of form.querySelectorAll("button[name=action]"))button.disabled=!option;
  form.querySelector("[data-sharing-preview]").textContent=option?"Exact tag "+option.dataset.tag+" covers: "+option.dataset.agents:"Choose a connection to review every agent covered by its exact tag.";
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
  const composer=f.closest("#reply");if(composer)setFooterMode(composer,"reply");const alert=f.querySelector("[data-reply-error]");alert.textContent=message;alert.hidden=false;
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
 document.addEventListener("click",async e=>{
  const button=e.target.closest("[data-reply-rebase]");if(!button)return;
  const f=button.closest("form[data-reply]");
  if(!f||f.dataset.replySubmitting==="true"||f.dataset.uploading==="true")return;
  if(otherDirty(f)){replyError(f,"Finish or discard the other unfinished edit before reviewing this reply.");return}
  const here=route(),g=generation,scope=main()?.dataset.draftScope,id=main()?.dataset.card;
  const token=f.elements.reply_event.value,revision=f.elements.reply_revision.value;
  f.dataset.replySubmitting="true";liveSubmitting.add(f);button.disabled=true;
  try{
   const fields=new URLSearchParams({csrf:f.elements.csrf.value,reply_event:token,reply_revision:revision});
   const checked=await fetch("/cards/"+id+"/reply-recovery",{method:"POST",body:fields,credentials:"same-origin",headers:{"X-Wall-Reply":"1"}});
   if(checked.status!==204||checked.headers.get("X-Wall-Reply-Recovery")!=="stale_uncommitted")throw Error(await responseError(checked));
   const r=await fetch(here,{headers:fragmentHeaders(main()?.dataset.origin||""),credentials:"same-origin"});
   if(!r.ok||r.redirected)throw Error("Could not load the latest card. Your original draft is retained.");
   const html=await r.text(),doc=new DOMParser().parseFromString(html,"text/html"),next=doc.querySelector("main[data-wall]"),fresh=next?.querySelector("form[data-reply]");
   if(!f.isConnected||g!==generation||here!==route()||scope!==next?.dataset.draftScope||id!==next?.dataset.card||!fresh||fresh.elements.reply_event.value===token||BigInt(fresh.elements.reply_revision.value)<=BigInt(revision)||otherDirty(f))throw Error("The view changed. Your original draft is retained.");
   if(!drafts.prepareReplyAgain(f))throw Error("Could not preserve the reply draft. Your original draft is retained.");
   // Normal replacement restores the draft from the same tab's memory,
   // including staged File objects; never submit or select a route here.
   ++generation;pending=null;
   if(!replace(html,false))throw Error("Could not open the latest card.");
   const current=replyForm();setFooterMode(current.closest("#reply"),"reply");
   const alert=current.querySelector("[data-reply-draft-status]");alert.hidden=false;alert.textContent="Previous attempt was not saved. Review the latest card and choose the reply disposition again. Nothing was submitted. "+alert.textContent;
   current.elements.body.focus({preventScroll:true});syncOrigin();subscription();
  }catch(error){if(f.isConnected)replyError(f,error.message)}
  finally{liveSubmitting.delete(f);delete f.dataset.replySubmitting;button.disabled=false}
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
  const f=menu?.querySelector("form[data-schedule-preview]");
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
  if(form){clearStatusError(form);statusReason(form);if(e.target.name==="status"&&e.target.value==="route_schedule"&&main()?.querySelector("[data-card-schedule-editor]"))setTimeout(()=>{if(form.isConnected&&form.elements.status.value==="route_schedule")openCardSchedule("stay",form.closest("[data-status-editor]")?.querySelector(":scope > summary"))},0)}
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
 const versionReload=installVersionReload({
  version:document.documentElement.dataset.wallVersion,
  protectedState:()=>dirty||dirtyForms.size>0||drafts.hasReplyDrafts()||uploading()||forkOpen()||editor||globalCapture||captureLoading||parentPreview||parentLoading||forkSubmitting||liveSearch||protectedDOM(document),
 });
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
  if(!fresh||!(patchQueue(main(),fresh,[],true)||patchCatalogue(main(),fresh,[],true)||patchDiscussion(main(),fresh,[],"",[],true))){failSearch(request,"Could not update these results. Try Find again.");return}
  const from=request.from,path=request.path;
  if(path!==from){
   const state={...originHistory(main()?.dataset.draftScope,path,location.href,request.origin),wallTab:tab,wallLiveSearch:true};
   if(history.state?.wallLiveSearch)history.replaceState(state,"",path);else history.pushState(state,"",path);
  }
  // The origin links and cards are server-generated for the query actually
  // applied. Drop only the old search draft after a successful read-only result.
  drafts.clearSearch(from);searchNote(request.form,"");cancelSearch();++generation;pending=null;
  syncCardTitle(fresh);refreshComposeLink();refreshQueueReturn();captureReasons(main());statusForms(main());syncFooter();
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
 function replace(html,live=false,forceFrames=[],preserveFrames=[],hydrateOrigin=false){
  const doc=new DOMParser().parseFromString(html,"text/html"),next=doc.querySelector("main[data-wall]");
  if(!next)return false;
  const incremental=live||hydrateOrigin;
  if(incremental&&!forceFrames.length&&sameServerFragment(main(),next))return true;
  const oldReply=replyForm(),oldSearch=searchForm(),wasDirty=dirtyForms.has(oldReply);
  const sameCard=Boolean(main()?.dataset.card&&main().dataset.card===next.dataset.card);
  const rapidSelection=sameCard?oldReply?.elements.option_post_id?.value:"";
  const rapidMode=sameCard&&oldReply?.closest("#reply")?.dataset.footerMode==="options";
  const rapidFresh=sameCard?next.querySelector("[data-rapid-actions]")?.cloneNode(true):null;
  if(preserveFrames.length){
    if(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor,preserveFrames)){note("Comment saved. Your reply draft is retained; finish or discard it before refreshing.");return false}
  }else if(!incremental||(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor)&&!patchQueue(main(),next,forceFrames)&&!patchCatalogue(main(),next,forceFrames))){main().replaceWith(next);rememberDiscussion(next)}
  // Rapid target choices describe current server state independently from
  // the unsent reply editor. Refresh only that panel on a guarded same-card
  // receipt; a draft's original text, attachments and reply revision stay.
  if(sameCard&&preserveFrames.includes("reply")&&rapidFresh&&replyForm()===oldReply){
   oldReply?.querySelector("[data-rapid-actions]")?.replaceWith(rapidFresh);
  }
  if(rapidMode&&replyForm())replyForm().closest("#reply").dataset.footerMode="options";
  if(rapidSelection){const selected=replyForm()?.elements.option_post_id;if(selected&&[...selected.options].some(o=>o.value===rapidSelection))selected.value=rapidSelection;}
  observeCardChrome();
  syncCardTitle(next);refreshComposeLink();refreshQueueReturn();captureReasons(main());statusForms(main());if(preserveFrames.length||live){for(const f of dirtyForms)if(!f.isConnected)dirtyForms.delete(f);restoreDrafts(oldReply,wasDirty);dirty=dirty||liveSubmitting.size>0;}else{dirtyForms.clear();restoreDrafts(oldReply,wasDirty);}
  if(live&&searchForm()&&searchForm()!==oldSearch)drafts.restoreSearch(searchForm(),route());
  pending=null;note("");observePresentedPosts();return true;
 }
 let pendingTimer;
 function clearLiveNotice(){
  if(status().querySelector("[data-apply-live-update]"))note("");
 }
 function validPending(event){return Boolean(event&&!versionReload.pending()&&!document.getElementById("wall-version-notice")&&event.generation===generation&&event.path===route()&&event.path===subscribed?.path)}
 function localProtection(){
  const nodes=[...dirtyForms].filter(f=>f.isConnected);
  if(footerAttempt?.card===main()?.dataset.card&&replyForm())nodes.push(replyForm());
  if(editor?.details?.isConnected)nodes.push(editor.details);
  if(forkOpen())nodes.push(forkDialog());
  for(const menu of main()?.querySelectorAll("[data-local-menu][open]")||[])nodes.push(menu);
  const active=document.activeElement;
  if(active&&typeof active.selectionStart==="number"&&active.selectionStart!==active.selectionEnd)nodes.push(active);
  return {nodes,selection:document.getSelection()};
 }
 function schedulePending(){
  if(pendingTimer)return;
  pendingTimer=setTimeout(()=>{pendingTimer=null;if(validPending(pending))applyLive(pending);else{pending=null;clearLiveNotice()}},250);
 }
 function offer(event){
  pending=event;
  if(!status().querySelector("[data-apply-live-update]")){
   note("New activity. ");
   const button=document.createElement("button");button.type="button";button.textContent="Apply update";button.dataset.applyLiveUpdate="";
   button.addEventListener("click",()=>{
    if(!validPending(pending))return;
    const next=new DOMParser().parseFromString(pending.html,"text/html").querySelector("main[data-wall]");
    if(!next)return;
    const impact=liveFragmentImpact(main(),next),affected=node=>node&&protectedFragmentImpact(impact,[node],null);
    if(footerAttempt?.card===main()?.dataset.card&&affected(replyForm())){note("Retry the pending Options action before applying the affected update.");schedulePending();return}
    if((uploading()&&[...dirtyForms].some(affected))||[...liveSubmitting].some(affected)){note("Wait for the affected submission to finish.");schedulePending();return}
    if(affected(editor?.details)||(forkOpen()&&affected(forkDialog()))||[...main().querySelectorAll("[data-local-menu][open]")].some(affected)){note("Close the affected editor before applying updates.");schedulePending();return}
    const selection=document.getSelection();
    if(protectedFragmentImpact(impact,[],selection)&&!confirm("Apply update and clear the current selection?"))return;
    if(affected(dirtyReply())&&!preserveReply()){
     if(!confirm("The affected reply draft could not be saved. Discard it?"))return;
     drafts.clearReply(replyForm(),true);dirtyForms.delete(replyForm());
    }
    if([...dirtyForms].some(f=>f.isConnected&&!f.matches("form[data-reply],form[data-search]")&&affected(f))&&!confirm("Discard affected unsaved edits and apply update?"))return;
    if(validPending(pending)&&replace(pending.html,true)){pending=null;clearLiveNotice()}
   });
   status().append(button);
  }
  schedulePending();
 }
 function applyLive(event){
  if(!validPending(event))return;
  const next=new DOMParser().parseFromString(event.html,"text/html").querySelector("main[data-wall]");
  if(!next){pending=null;clearLiveNotice();note("Cannot refresh this view live. Reload when ready.");return}
  // Count an authorized snapshot even when an affected draft or selection
  // delays applying it. The existing DOM/read state is left untouched.
  observeCardTitle(next);renderCardTitle();
  if(sameServerFragment(main(),next)){pending=null;clearLiveNotice();return}
  // The shared Options/Reply model is synchronized after applying the same
  // incoming server frame inspected by the affected-fragment planner.
  const local=localProtection(),impact=liveFragmentImpact(main(),next);
  if(protectedFragmentImpact(impact,local.nodes,local.selection)){offer(event);return}
  // A generic submit may be between request and response without a tracked
  // edit. Wait silently only if this fragment would detach its active form.
  if(protectedFragmentImpact(impact,[...liveSubmitting].filter(f=>f.isConnected),null)){pending=event;clearLiveNotice();schedulePending();return}
  if(replace(event.html,true)){pending=null;clearLiveNotice()}
 }
 async function responseError(r){const doc=new DOMParser().parseFromString(await r.text(),"text/html");return doc.querySelector("[data-wall-error]")?.textContent.trim()||"Request failed ("+r.status+")"}
 async function navigate(url,push=true,force=false,opened=true,forceFrames=[],tokenHint=undefined,preserveFrames=[],hydrateOrigin=false){
  if(versionReload.pending()){versionReload.tryReload();return}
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
  if(f.matches("form[data-reply]") && f.closest("#reply")?.dataset.footerMode==="options" && !dirtyForms.has(f) && !e.target.closest("[data-footer-reply-editor]"))return;
  dirty=true;dirtyForms.add(f);
  if(f.matches("form[data-reply]"))drafts.saveReply(f);
 }
 document.addEventListener("input",edited);
 document.addEventListener("change",edited);
 function contextSort(form){
  const field=form.elements.sort_field.value,select=form.querySelector("select[name=sort_direction]"),empty=form.querySelector("[data-navigation-direction-default]");
  const explicit=field!==""&&field!=="default";select.disabled=!explicit;empty.disabled=explicit;
 }
 document.addEventListener("change",e=>{if(e.target.matches('[data-navigation-context] select[name=sort_field]'))contextSort(e.target.form)});
 document.addEventListener("reset",e=>{if(e.target.matches("[data-navigation-context]"))queueMicrotask(()=>contextSort(e.target))});

 document.addEventListener("click",e=>{
  const button=e.target.closest("[data-discard-reply-draft]");
  if(!button)return;const f=button.closest("form[data-reply]");
  if(f&&confirm("Discard this card's saved unsent draft?")){drafts.clearReply(f,true);dirtyForms.delete(f);dirty=dirtyForms.size>0;syncFooter();f.elements.body.focus()}
 });

 document.addEventListener("click",e=>{
  const correction=e.target.closest("[data-comment-correction]");
  if(!correction)return;
  const f=correction.closest("form[data-comment-edit]"),target=main()?.querySelector("#reply textarea");
  if(!f||!target)return;
  if(target.value.trim()&&!confirm("Append this correction to your existing reply draft?"))return;
  const id=f.closest(".post")?.closest("[id^=post-]")?.id.replace("post-","");
  target.value+=(target.value?"\n\n":"")+"Correction to comment #"+id+":\n\n"+f.elements.body.value;
  target.dispatchEvent(new Event("input",{bubbles:true}));
  dirtyForms.delete(f);dirty=dirtyForms.size>0;
  closeCardMenu(f.closest("[data-comment-menu]"));
  const composer=target.closest("details#reply");if(composer)composer.open=true;target.focus();target.scrollIntoView({block:"nearest"});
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
  const commentMenu=reply.closest("[data-comment-menu]");if(commentMenu?.open){if([...dirtyForms].some(f=>commentMenu.contains(f))&&!confirm("Discard unfinished comment action?"))return;closeCardMenu(commentMenu)}
  const composer=target.closest("#reply");if(composer)setFooterMode(composer,"reply");target.focus();target.scrollIntoView({block:"nearest"});
 });
 document.addEventListener("click",e=>{
  const trigger=e.target.closest("a[data-fork-trigger]");
  if(trigger&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey&&!e.altKey&&e.button===0){
   const dialog=forkDialog();
   if(!dialog?.showModal)return; // Follow the normal link without dialog support.
   const menu=trigger.closest("[data-comment-menu]"),returnTrigger=commentAnchor(menu)||trigger;
   if(editor?.details===menu){if(editor.submitting)return;if([...dirtyForms].some(f=>editor.content.contains(f))&&!confirm("Discard the unfinished comment action?")){e.preventDefault();return}closeEditor()}
   e.preventDefault();
   if(menu?.open){if([...dirtyForms].some(f=>menu.contains(f))&&!confirm("Discard unfinished comment action?"))return;closeCardMenu(menu)}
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
 const footerStoreKey=()=>"wall.disposition:"+tab+":"+(main()?.dataset.draftScope||"");
 let footerScope="",footerState=createFooterChoiceModel(),footerStateKey="",footerAttempt=null,footerReady=false,footerCard="";
 const footerRoot=()=>main()?.querySelector("[data-disposition-controls]");
 const footerButton=(form,selector)=>form.closest("[data-wall-frame=card-footer]")?.querySelector(selector);
 function footerSaved(){
  try{const v=JSON.parse(sessionStorage.getItem(footerStoreKey())||"null");return v||{}}catch{return {}}
 }
 function footerPersist(){
  try{sessionStorage.setItem(footerStoreKey(),JSON.stringify({scope:footerScope,card:footerCard,state:footerState.snapshot(),attempt:footerAttempt}))}catch{}
 }
 function newOptionEvent(){return Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,"0")).join("")}
 function footerChoice(form){return {disposition:form.elements.reply_disposition.value,agent:form.elements.reply_disposition.value==="queue_agent"?form.elements.reply_agent.value:""}}
 function rememberedFooterChoice(form){const reply=form.closest("#reply")?.dataset.footerMode==="reply";const fallback={disposition:reply?form.dataset.footerReplyDefault||"unchanged":"unchanged",agent:reply?form.dataset.footerReplyAgent||"":""};return footerState.effective(fallback)}
 function footerName(form,choice){
  if(!choice)return "None";
  const base={unchanged:"None",complete:"Close",queue_agent:"Send",queue_owner:"Move to my queue",queue_none:"No pending action",schedule:"Snooze"}[choice.disposition]||"None";
  if(choice.disposition==="schedule"&&choice.route==="queue_agent")return "Snooze to "+(choice.agent==="first_available"?"first available":choice.agent);
  if(choice.disposition!=="queue_agent")return base;
  const agent=[...form.elements.reply_agent.options].find(o=>o.value===choice.agent);
  return choice.agent==="first_available"||!choice.agent?"Send to first available on this card":base+" to "+(agent&&!agent.disabled?agent.textContent.trim():"saved recipient");
 }
 function setFooterMode(root,mode){
  if(!root)return;
  const form=root.querySelector("form[data-reply]");
  if(!form)return;
  if(form.dataset.replySubmitting==="true"||form.dataset.optionSubmitting==="true"||form.dataset.replyPreviewing||form.dataset.uploading==="true"){root.querySelector("[data-with-reply]").checked=root.dataset.footerMode==="reply";return;}
  root.dataset.footerMode=mode;
  syncFooter();
 }
 function syncFooter(){
  const root=footerRoot(),f=root?.querySelector("form[data-reply]");if(!root||!f)return;
  const nav=main()?.querySelector(".footer-actions");if(nav){root.dataset.searchContext=nav.dataset.searchContext||"";root.dataset.hasNext=String(Boolean(nav.dataset.nextUrl));root.dataset.hasPrevious=String(Boolean(nav.dataset.previousUrl))}
  let context=root.dataset.searchContext||"";
  if(!footerReady&&history.state?.wallScope===main()?.dataset.draftScope&&history.state?.wallPath===location.pathname+location.search&&history.state?.wallOrigin){try{const raw=history.state.wallOrigin.replaceAll("-","+").replaceAll("_","/");const o=JSON.parse(new TextDecoder().decode(Uint8Array.from(atob(raw),c=>c.charCodeAt(0))));if(o.i===main()?.dataset.card)context=o.p+"?"+new URLSearchParams({q:o.q})}catch{}}
  let scope="card:"+main()?.dataset.card;if(context){const u=new URL(context,location.href);scope=JSON.stringify([u.pathname,u.searchParams.get("q")||""])}
  const key=footerStoreKey(),card=main()?.dataset.card||"";footerReady=true;
  if(key!==footerStateKey||scope!==footerScope){
   const saved=footerSaved();footerScope=scope;footerStateKey=key;
   footerState=createFooterChoiceModel(saved.scope===scope?saved.state:{});
   footerAttempt=saved.attempt||null;
   if(saved.card!==card)footerState.consume();
   footerCard=card;footerPersist();
  }else if(footerCard!==card){
   footerCard=card;footerState.consume();footerPersist();
  }
  if(!f.dataset.footerInitialized){
   f.dataset.footerInitialized="true";f.dataset.footerReplyDefault=f.elements.reply_disposition.value;
   f.dataset.footerReplyAgent=f.elements.reply_agent.value;
  }
  root.dataset.enhanced="true";root.querySelector("[data-with-reply-control]").hidden=false;
  const attempt=footerAttempt&&footerAttempt.card===main()?.dataset.card?footerAttempt:null;
  if(attempt&&attempt.source!=="header")root.dataset.footerMode="options";
  const mode=root.dataset.footerMode==="reply"?"reply":"options",reply=mode==="reply";
  const panel=root.querySelector("[data-footer-reply-panel]");
  panel.hidden=!reply;panel.open=reply;
  const toggle=root.querySelector("[data-with-reply]");toggle.checked=reply;toggle.disabled=Boolean(attempt)||f.dataset.replySubmitting==="true"||f.dataset.optionSubmitting==="true"||Boolean(f.dataset.replyPreviewing)||f.dataset.uploading==="true";
  const primary=footerButton(f,"[data-reply-submit]"),option=footerButton(f,"[data-options-submit]");
  primary.hidden=!reply;option.hidden=reply;
  const retry=Boolean(f.dataset.replyRestoredAttempt==="true"||f.dataset.replyAttempted==="true"||f.dataset.replySubmitting==="true"||root.dataset.replyRetry==="true");
  const state=footerState.snapshot(),disp=f.elements.reply_disposition;
  const reason=reply?root.dataset.replyCloseReason:root.dataset.optionCloseReason;
  const close=[...disp.options].find(o=>o.value==="complete");
  if(close&&!retry)close.disabled=Boolean(reason);
  const schedule=f.querySelector("[data-reply-schedule-option]");
  if(schedule&&!schedule.dataset.unavailable&&!retry)schedule.disabled=false;
  const fallback={disposition:reply?f.dataset.footerReplyDefault:"unchanged",agent:reply?f.dataset.footerReplyAgent:""};
  const desired=footerState.effective(fallback);
  let unavailable="";
  if(!retry&&!attempt){
   const selected=[...disp.options].find(o=>o.value===desired.disposition&&!o.disabled);
   const route=resolveFooterAgent(desired,[...f.elements.reply_agent.options].filter(o=>o.value&&!o.disabled).map(o=>o.value));
   if((desired.disposition==="queue_agent"||desired.route==="queue_agent")&&(!selected||route.error||[...disp.options].find(o=>o.value==="queue_agent")?.disabled)){
    unavailable=(route.error||"Sending is unavailable on this card.")+(desired.disposition==="schedule"?" Choose an eligible wake destination.":" Effective action: keep current queue; your saved recipient is unchanged.");
    disp.value=desired.disposition==="schedule"?"schedule":"unchanged";
    f.elements.reply_agent.value="";
   }else if(desired.disposition==="schedule"&&desired.route&&desired.route!=="unchanged"&&[...disp.options].find(o=>o.value===desired.route)?.disabled){
    unavailable="The selected wake queue is unavailable on this card. Choose a permitted destination." ;disp.value="schedule";
   }else if(!selected){
    unavailable=footerName(f,desired)+" unavailable; choose another action.";
    disp.value=[...disp.options].some(o=>o.value===desired.disposition)?desired.disposition:"unchanged";
   }else{
    if(disp.value!==desired.disposition&&f.elements.reply_schedule_token)f.elements.reply_schedule_token.value="";
    disp.value=desired.disposition;
    if(desired.disposition==="queue_agent"||desired.route==="queue_agent")f.elements.reply_agent.value=route.agent;
   }
   const nav=f.elements.reply_navigation,requested=state.navigation||(reply?"stay":root.dataset.searchContext?"next":"stay");
   if([...nav.options].some(o=>o.value===requested&&!o.disabled))nav.value=requested;
   else nav.value="stay";
  }
  if(!retry&&!attempt){
 const scheduleRoute=desired.disposition==="schedule"?desired.route||"":"";const key=scheduleRoute+"|"+(scheduleRoute==="queue_agent"?desired.agent:"");
 if(f.dataset.composeScheduleKey!==key&&f.elements.reply_schedule_token&&f.dataset.composeScheduleKey!==undefined)f.elements.reply_schedule_token.value="";
 f.dataset.composeScheduleKey=key;f.dataset.composeScheduleRoute=scheduleRoute;
 }
 const controls=f.querySelector("[data-lock-controls]");controls.hidden=false;
  const label=f.querySelector("[data-lock-label]"),l="Session default: "+(state.sticky?footerName(f,state.sticky):"automatic");
  if(label.textContent!==l)label.textContent=l;
  const onceToggle=f.querySelector("[data-action-once]");
  onceToggle.checked=Boolean(state.once&&(state.once.disposition!=="schedule"||state.once.routeOnce));
  onceToggle.disabled=retry||Boolean(attempt);
  const indicator=f.querySelector("[data-disposition-indicator]");
  if(indicator.textContent!==unavailable)indicator.textContent=unavailable;
  indicator.hidden=!unavailable;
  f.dataset.footerRequestedUnavailable=String(Boolean(unavailable&&desired.disposition==="queue_agent"));
 f.dataset.footerRecipientBlocked=String(Boolean(unavailable&&!(desired.disposition==="queue_agent"&&disp.value==="unchanged")));
  const picker=f.querySelector("[data-reply-agent-picker]");if(picker)picker.hidden=desired.disposition!=="queue_agent"&&desired.route!=="queue_agent";
  syncComposedActions(f,desired,Boolean(attempt)||retry);
  if(attempt){const alert=f.querySelector("[data-option-error]");if(attempt.error&&alert.textContent!==attempt.error)alert.textContent=attempt.error;if(attempt.error)alert.hidden=false;const p=attempt.params;option.textContent="Retry "+(p.option_shortcut?rapidOptionLabel(p.option_shortcut,p.reply_disposition,p.reply_navigation,root,p.option_notice_ids?.split(",").length):optionSubmitLabel(p.reply_disposition,p.reply_navigation,Boolean(p.reply_schedule_token),root.dataset.hasNext==="true",root.dataset.hasPrevious==="true"));primary.disabled=true;}
  else if(!f.dataset.replySubmitting&&!f.dataset.optionSubmitting&&!f.dataset.replyPreviewing&&f.dataset.uploading!=="true"){
   primary.disabled=f.dataset.footerRecipientBlocked==="true";
   option.disabled=retry||Boolean(f.dataset.optionNeedsRefresh)||f.dataset.footerRecipientBlocked==="true";
  }
  prepareReplySchedule(f);
  if(attempt){option.disabled=Boolean(f.dataset.optionSubmitting);if(reply)primary.disabled=true;}
  if(retry&&!reply){option.disabled=true;option.textContent="Resolve attempted reply first";}
  syncHeaderOptions(f,attempt,retry);
  syncRapidOptions(f,attempt,retry);
 }
 document.addEventListener("change",e=>{
  if(e.target.matches("[data-with-reply]")){setFooterMode(e.target.closest("#reply"),e.target.checked?"reply":"options");return;}
  const f=e.target.closest("form[data-reply]");if(!f||f.dataset.replyRestoredAttempt==="true"||f.dataset.replyAttempted==="true"||footerAttempt&&footerAttempt.card===main()?.dataset.card)return;
  if(e.target.matches("[data-action-once]")){
   footerState.composeOverride(e.target.checked,rememberedFooterChoice(f));
   footerPersist();syncFooter();return;
  }
  if(e.target.name==="option_post_id"){syncFooter();return}
  if(e.target.name==="compose_route"||e.target.matches("[data-compose-snooze],[data-compose-close]")){
   const current=rememberedFooterChoice(f);
   if(e.target.name==="compose_route"){const route=e.target.value;footerState.composeRoute({disposition:route,agent:route==="queue_agent"?(f.elements.reply_agent.value||"first_available"):""})}
   else if(e.target.matches("[data-compose-snooze]"))footerState.composeSnooze(e.target.checked,current);
   else if(e.target.checked)footerState.choose({disposition:"complete",agent:""});
   else footerState.choose({disposition:"unchanged",agent:""});
   if(f.elements.reply_schedule_token)f.elements.reply_schedule_token.value="";
   footerPersist();syncFooter();return;
  }
  if(!["reply_disposition","reply_agent","reply_navigation"].includes(e.target.name))return;
  // An unavailable destination cannot silently inherit a different agent.
  if(e.target.name==="reply_navigation")footerState.direction(e.target.value);
  else if(e.target.name==="reply_agent"&&e.target.value){footerState.composeRoute({disposition:"queue_agent",agent:e.target.value});if(f.elements.reply_schedule_token)f.elements.reply_schedule_token.value="";}
  else {if(e.target.name==="reply_disposition"&&f.elements.reply_disposition.value==="queue_agent"&&!f.elements.reply_agent.value){const valid=[...f.elements.reply_agent.options].filter(o=>o.value&&!o.disabled);if(valid.some(o=>o.value==="first_available"))f.elements.reply_agent.value="first_available";}footerState.choose(footerChoice(f))}
  footerPersist();syncFooter();
 });
 document.addEventListener("click",e=>{const a=e.target.closest("a[data-nav],a[data-wall-origin]");if(e.defaultPrevented||!a||a.matches("[data-supersede-load]")||(a.target&&a.target!=="_self")||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0)return;e.preventDefault();if(uploading()){note("Wait for the attachment upload to finish.");return}if(!canLeave())return;const menu=a.closest("details.account-menu");if(menu)menu.open=false;if(editor)closeEditor();navigate(a.href,true,true,true,[],a.dataset.wallOrigin)});
 document.addEventListener("keydown",e=>{const menu=e.target.closest("details.account-menu");if(!menu)return;const summary=menu.querySelector(":scope > summary");if(e.key==="Escape"&&menu.open){e.preventDefault();menu.open=false;summary.focus();return}if(e.target===summary&&["Enter"," "].includes(e.key)&&!e.repeat){e.preventDefault();menu.open=!menu.open;summary.focus()}});
 // Header Actions are explicit one-shot options. They borrow the same current
 // guarded card revision, receipt and iterator as the footer, never its body,
 // attachments or remembered choice. Only a deliberate header recipient is sent.
 function headerOptionChoice(panel,nav){
  const route=panel.querySelector("[data-header-disposition]"),agent=panel.querySelector("[data-header-agent]");
  const disposition=route.value,eligible=[...agent.options].filter(o=>o.value&&!o.disabled).map(o=>o.value);
  if(!disposition||route.selectedOptions[0]?.disabled)return null;
  if(disposition==="queue_agent"&&(!agent.value||!eligible.includes(agent.value)))return null;
  return {disposition,agent:disposition==="queue_agent"?agent.value:"",navigation:nav};
 }
 function syncComposedActions(f,desired,busy){
  const panel=f.querySelector("[data-composed-actions]");if(!panel)return;
  panel.hidden=false;f.querySelector("[data-legacy-next-action]").hidden=true;
  const disposition=f.elements.reply_disposition,root=f.closest("#reply");
  const chosen=desired.disposition==="schedule"?desired.route||"unchanged":desired.disposition==="complete"?"unchanged":desired.disposition;
  for(const input of panel.querySelectorAll("input[name=compose_route]")){
   input.checked=input.value===chosen;
   input.disabled=busy||Boolean([...disposition.options].find(o=>o.value===input.value)?.disabled);
  }
  const snooze=panel.querySelector("[data-compose-snooze]"),close=panel.querySelector("[data-compose-close]");
  snooze.checked=desired.disposition==="schedule";snooze.disabled=busy||desired.disposition==="complete"||Boolean(disposition.querySelector("option[value=schedule]")?.disabled)||!disposition.querySelector("option[value=schedule]");
  close.checked=desired.disposition==="complete";close.disabled=busy||snooze.checked||Boolean(disposition.querySelector("option[value=complete]")?.disabled);
  const reason=panel.querySelector("[data-composed-close-reason]"),why=root.dataset.footerMode==="options"?root.dataset.optionCloseReason:root.dataset.replyCloseReason;
  reason.hidden=!why;if(reason.textContent!==(why||""))reason.textContent=why||"";
  const review=panel.querySelector("[data-close-review-trigger]");if(review){review.hidden=!why||root.dataset.footerMode!=="options"||snooze.checked||!document.querySelector("[data-close-review-dialog]");review.setAttribute("aria-disabled",String(busy))}
  if(snooze.checked&&desired.route){
   const queue=f.elements.return_actor,route=desired.route;
   if(queue&&route!=="unchanged"){
    const actor={queue_agent:"assigned_agent",queue_owner:"owner",queue_none:"none"}[route];if(actor)queue.value=actor;
   }
  }
  const wakeQueue=f.querySelector("[data-schedule-return-queue]");if(wakeQueue)wakeQueue.hidden=Boolean(snooze.checked&&desired.route&&desired.route!=="unchanged");
 }
 function actualOptionDisposition(root,disposition,recipient,agentOptions){
  if(root?.dataset.currentClaim==="true")return disposition;
  if(root?.dataset.currentNextActor==="owner"&&disposition==="queue_owner")return "unchanged";
  if(root?.dataset.currentNextActor==="none"&&disposition==="queue_none")return "unchanged";
  if(root?.dataset.currentNextActor==="assigned_agent"&&disposition==="queue_agent"){
   const eligible=[...agentOptions].filter(o=>o.value&&o.value!=="first_available"&&!o.disabled);
   if(recipient===root.dataset.currentAgent||(recipient==="first_available"&&eligible.length===1&&eligible[0].value===root.dataset.currentAgent))return "unchanged";
  }
  return disposition;
 }
 function syncHeaderOptions(f,attempt,retry){
  const panel=main()?.querySelector("[data-header-options]"),root=f.closest("#reply");if(!panel||!root)return;
  const route=panel.querySelector("[data-header-disposition]"),agent=panel.querySelector("[data-header-agent]");
  if(panel.hidden){
   panel.hidden=false;
   const preferred=panel.dataset.currentNextActor==="owner"?"queue_agent":"queue_owner";
   if([...route.options].some(o=>o.value===preferred&&!o.disabled))route.value=preferred;
   const selected=f.elements.reply_agent.value;
   // Honor a saved recipient only when it still exists. Do not silently send
   // to first available when the footer explicitly reports a stale named choice.
   if([...agent.options].some(o=>o.value===selected&&!o.disabled))agent.value=selected;
   else if(f.dataset.footerRecipientBlocked==="true")agent.value="";
  }
  const busy=Boolean(f.dataset.optionSubmitting||f.dataset.replySubmitting||f.dataset.replyPreviewing||uploading()),blocked=busy||Boolean(attempt)||retry||Boolean(f.dataset.optionNeedsRefresh);
  const context=Boolean(root.dataset.searchContext),hasNext=root.dataset.hasNext==="true",hasPrevious=root.dataset.hasPrevious==="true";
  for(const button of panel.querySelectorAll("[data-header-navigation]")){
   const nav=button.dataset.headerNavigation;
   button.disabled=blocked||!context||(nav==="previous"&&!hasPrevious);
   const label=nav==="previous"?(hasPrevious?"Previous":"Previous (no previous match)"):nav==="next"?(hasNext?"Next":"Next (back to search)"):"";
   if(label&&button.textContent!==label)button.textContent=label;
  }
  route.disabled=blocked;agent.disabled=blocked;
  panel.querySelector("[data-header-agent-picker]").hidden=route.value!=="queue_agent";
  for(const button of panel.querySelectorAll("[data-header-apply]")){
   const nav=button.dataset.headerApply,choice=headerOptionChoice(panel,nav);
   button.disabled=blocked||!choice||(nav==="next"&&!context);
   // If the explicit route already holds, label it as a no-op rather than
   // promise another handoff. The guarded server still validates the choice.
   const label=choice?optionSubmitLabel(actualOptionDisposition(panel,choice.disposition,choice.agent,agent.options),nav,false,hasNext,hasPrevious):nav==="next"?"Apply & next":"Apply";
   if(button.textContent!==label)button.textContent=label;
  }
  const schedule=panel.querySelector("[data-header-schedule-next]");
  schedule.disabled=blocked||!context;
  const status=panel.querySelector("[data-header-option-status]");
  const message=attempt&&attempt.source!=="header"?"Retry the pending Options action in the footer.":retry?"Resolve the attempted reply in the footer first.":!context?"Open a card from a search to navigate its results.":"";
  if(status.textContent!==message)status.textContent=message;
  status.hidden=!message;
  const alert=panel.querySelector("[data-header-option-error]"),footerAlert=f.querySelector("[data-option-error]");
  const error=attempt?.source==="header"?(attempt.error||""):f.dataset.headerOptionsError==="true"?footerAlert.textContent:"";
  if(alert.textContent!==error)alert.textContent=error;
  alert.hidden=!error;
  const reset=panel.querySelector("[data-header-option-reset]");reset.hidden=!(f.dataset.optionNeedsRefresh&&f.dataset.headerOptionsError==="true");reset.disabled=busy;
  const retryButton=panel.querySelector("[data-header-option-retry]");
  retryButton.hidden=attempt?.source!=="header";retryButton.disabled=busy;
  if(attempt?.source==="header"){const p=attempt.params;retryButton.textContent="Retry "+optionSubmitLabel(p.reply_disposition,p.reply_navigation,Boolean(p.reply_schedule_token),hasNext,hasPrevious)}
 }
 document.addEventListener("change",e=>{if(e.target.matches("[data-header-disposition],[data-header-agent]"))syncFooter()});
 document.addEventListener("click",async e=>{
  const b=e.target.closest("[data-header-navigation],[data-header-apply],[data-header-option-retry]");
  if(!b||b.disabled)return;
  const f=replyForm();if(!f)return;e.preventDefault();
  if(b.hasAttribute("data-header-option-retry")){await submitOptions(f);return}
  const command=b.hasAttribute("data-header-navigation")?{disposition:"unchanged",agent:"",navigation:b.dataset.headerNavigation}:headerOptionChoice(b.closest("[data-header-options]"),b.dataset.headerApply);
  if(command)await submitOptions(f,command);
 });
 function rapidOptionLabel(shortcut,disposition,navigation,root,count=0){
  const hasNext=root.dataset.hasNext==="true",hasPrevious=root.dataset.hasPrevious==="true";
  const direction=optionSubmitLabel("unchanged",navigation,false,hasNext,hasPrevious).toLowerCase();
  if(shortcut.startsWith("nav:"))return optionSubmitLabel("unchanged",shortcut.slice(4),false,hasNext,hasPrevious);
  const suffix=navigation==="stay"||!navigation?"":" & "+direction;
  if(shortcut==="ack")return "Acknowledge "+count+" visible "+(count===1?"notice":"notices")+suffix;
  if(shortcut==="done-route")return "Mark selected action done, "+optionSubmitLabel(disposition,navigation,false,hasNext,hasPrevious).toLowerCase();
  return "Mark selected action done"+suffix;
 }
 function syncRapidOptions(f,attempt,retry){
  const panel=f.querySelector("[data-rapid-actions]"),root=f.closest("#reply");
  if(!panel||!root)return;
  panel.hidden=root.dataset.footerMode!=="options";
  const blocked=root.dataset.footerMode!=="options"||Boolean(attempt)||retry||Boolean(f.dataset.optionSubmitting||f.dataset.replySubmitting||f.dataset.replyPreviewing||f.dataset.optionNeedsRefresh||uploading());
  for(const b of panel.querySelectorAll("[data-rapid-nav]")){
   const direction=b.value.slice(4);
   b.disabled=blocked||!root.dataset.searchContext||(direction==="previous"&&root.dataset.hasPrevious!=="true");
   if(direction==="next"){const label=root.dataset.hasNext==="true"?"Next":"Next (back to search)";if(b.textContent!==label)b.textContent=label;}
  }
  const nav=f.elements.reply_navigation.value,notice=panel.querySelector("[data-rapid-notice]");
  if(notice){notice.disabled=blocked;const label=rapidOptionLabel("ack","unchanged",nav,root,Number(notice.dataset.count));if(notice.textContent!==label)notice.textContent=label;}
  const choice=f.elements.option_post_id,done=panel.querySelector("[data-rapid-done]"),route=panel.querySelector("[data-rapid-done-route]");
  if(done&&choice){choice.disabled=blocked;done.disabled=blocked||!choice.value;const label=rapidOptionLabel("done","unchanged",nav,root);if(done.textContent!==label)done.textContent=label;}
  if(route&&choice){
   const disposition=f.elements.reply_disposition.value,actual=actualOptionDisposition(root,disposition,f.elements.reply_agent.value,f.elements.reply_agent.options);
   const eligible=["queue_agent","queue_owner","queue_none"].includes(disposition)&&actual!=="unchanged"&&f.dataset.footerRecipientBlocked!=="true";
   route.hidden=!eligible;route.disabled=blocked||!choice.value||!eligible;
   const label=rapidOptionLabel("done-route",actual,nav,root);if(route.textContent!==label)route.textContent=label;
  }
 }
 function rapidCommand(f,shortcut){
  if(shortcut.startsWith("nav:"))return {source:"rapid",shortcut,disposition:"unchanged",agent:"",navigation:shortcut.slice(4)};
  const navigation=f.elements.reply_navigation.value;
  if(shortcut==="ack")return {source:"rapid",shortcut,disposition:"unchanged",agent:"",navigation,notices:f.elements.option_notice_ids?.value||""};
  return {source:"rapid",shortcut,disposition:shortcut==="done-route"?f.elements.reply_disposition.value:"unchanged",agent:shortcut==="done-route"?f.elements.reply_agent.value:"",navigation,post:f.elements.option_post_id?.value||""};
 }
 function prepareReplySchedule(f){
  if(f.dataset.uploading==="true"||f.dataset.replySubmitting==="true")return;
  const option=f.querySelector("[data-reply-schedule-option]");
  if(option&&!option.dataset.unavailable)option.disabled=false;
  const disposition=f.elements.reply_disposition.value;
  const picker=f.querySelector("[data-reply-agent-picker]");if(picker)picker.hidden=disposition!=="queue_agent"&&!(disposition==="schedule"&&f.dataset.composeScheduleRoute==="queue_agent")&&f.dataset.footerRequestedUnavailable!=="true";
  const panel=f.querySelector("[data-reply-schedule]");
  const active=disposition==="schedule";
  const root=f.closest("#reply"),options=root?.dataset.footerMode==="options";
  const button=footerButton(f,options?"[data-options-submit]":"[data-reply-submit]");
  if(options&&footerAttempt&&footerAttempt.card===main()?.dataset.card)return;
  // The destination is explicit/sticky, but the button describes its actual
  // effect on this card. A same-queue route is a no-op, not another handoff.
  const labelDisposition=actualOptionDisposition(root,disposition,f.elements.reply_agent.value,f.elements.reply_agent.options);
  const actionLabel=confirmed=>{
   const label=options?optionSubmitLabel(labelDisposition,f.elements.reply_navigation?.value,confirmed,root.dataset.hasNext==="true",root.dataset.hasPrevious==="true"):replySubmitLabel(labelDisposition,f.elements.reply_navigation?.value,confirmed);
   if(disposition!=="schedule"||!f.dataset.composeScheduleRoute||f.dataset.composeScheduleRoute==="unchanged")return label;
   const route=f.dataset.composeScheduleRoute,agent=f.elements.reply_agent;
   const destination=route==="queue_agent"?(agent.value==="first_available"?"first available agent":agent.selectedOptions[0]?.textContent.trim()||"saved agent"):route==="queue_owner"?"my queue":"no pending queue";
   return confirmed?label.replace(/snooze|schedule/i,match=>match+" → "+destination):"Preview snooze → "+destination+(options?"":" with reply");
  };
  if(!active){const label=actionLabel(false);if(button.textContent!==label)button.textContent=label}
  if(!panel)return;
  panel.hidden=!active;
  const confirmed=Boolean(f.elements.reply_schedule_token.value);
  panel.querySelector("[data-reply-schedule-choose]").hidden=confirmed;
  panel.querySelector("[data-reply-schedule-confirm]").hidden=!confirmed;
  if(active){const label=actionLabel(confirmed);if(button.textContent!==label)button.textContent=label;}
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
  f.dataset.replyPreviewing="true";if(f.closest("#reply")?.dataset.footerMode==="reply"){dirty=true;dirtyForms.add(f)}
  const options=f.closest("#reply")?.dataset.footerMode==="options";const button=footerButton(f,options?"[data-options-submit]":"[data-reply-submit]");button.disabled=true;
  try{
   const fields=new URLSearchParams({csrf:f.elements.csrf.value,expected_revision:options?f.elements.option_revision.value:f.elements.reply_revision.value});
   for(const k of ["preference_version","due_preset","due_local","return_status","return_actor"])fields.set(k,f.elements[k].value);
 if(f.dataset.composeScheduleRoute==="queue_agent")fields.set("return_agent",f.elements.reply_agent.value);
   const selection=fields.toString();
   const r=await fetch(f.action.replace(/\/posts$/,"/schedule/preview"),{method:"POST",body:fields,credentials:"same-origin",headers:{"X-Wall-Fragment":"1"}});
   if(!r.ok||r.redirected)throw Error(await responseError(r));
   const panel=new DOMParser().parseFromString(await r.text(),"text/html").querySelector("[data-schedule-confirm]");
   const token=panel?.querySelector("input[name=schedule_token]")?.value;
   if(!token)throw Error("No exact wake time returned. Your reply is retained.");
   if(f.elements.reply_disposition.value!=="schedule")return;
   for(const k of ["preference_version","due_preset","due_local","return_status","return_actor"])fields.set(k,f.elements[k].value);
   if(f.dataset.composeScheduleRoute==="queue_agent")fields.set("return_agent",f.elements.reply_agent.value);else fields.delete("return_agent");
   if(fields.toString()!==selection)throw Error("Wake choice changed. Preview the current choice again.");
   // Never render arbitrary server markup in the reply editor.
   f.querySelector("[data-reply-schedule-time]").textContent=[...panel.querySelectorAll(":scope > p:not([role=alert])")].map(p=>p.textContent.trim()).join(" ");
   f.elements.reply_schedule_token.value=token;
   f.querySelector("[data-reply-error]").hidden=true;
   prepareReplySchedule(f);
  }catch(err){if(options){const alert=f.querySelector("[data-option-error]");alert.textContent=err.message;alert.hidden=false}else replyError(f,err.message)}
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
  if(picker.matches?.("[data-supersede-picker]")&&picker.open&&picker.closest("[data-comment-menu][open]")&&!picker.dataset.loading&&!picker.querySelector("[data-replacement-content]"))picker.querySelector("a[data-supersede-load]")?.click();
 },true);
 document.addEventListener("click",async e=>{
  const link=e.target.closest("a[data-supersede-load]");
  const picker=link?.closest("[data-supersede-picker]");
  if(!picker||!picker.closest("[data-comment-menu][open]")||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey)return;
  e.preventDefault();
  if(picker.dataset.loading)return;
  const active=picker.closest("[data-comment-menu]"),output=picker.querySelector("[data-supersede-result]"),error=picker.querySelector("[data-supersede-error]");
  if(output.querySelector("form")&&dirtyForms.has(output.querySelector("form"))&&!confirm("Choose another page and discard this unsaved replacement selection?"))return;
  picker.dataset.loading="true";error.hidden=true;error.textContent="";
  try{
   const r=await fetch(link.href,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(!r.ok||r.redirected)throw Error(await responseError(r));
   const form=new DOMParser().parseFromString(await r.text(),"text/html").querySelector("[data-replacement-content]");
   if(!form)throw Error("No replacement choices returned.");
   if(active.isConnected&&active.open&&active.contains(picker)){const old=output.querySelector("form");if(old)dirtyForms.delete(old);const replacementForm=form.querySelector("[data-replacement-form]");replacementForm?.setAttribute("data-comment-action","");prepareReplacementPicker(replacementForm);form.querySelector("[data-replacement-back]")?.remove();output.replaceChildren(form);dirty=dirtyForms.size>0;picker.querySelector("p").hidden=true;output.querySelector("select, a")?.focus();}
  }catch(err){if(active.isConnected&&active.open){error.hidden=false;error.textContent=err.message}}
  finally{delete picker.dataset.loading}
 });
 function optionsError(f,message,refresh=false,header=false){
  const alert=f.querySelector("[data-option-error]");alert.textContent=message;alert.hidden=false;
  f.dataset.headerOptionsError=String(header);
  f.querySelector("[data-option-reset]").hidden=!refresh;
  if(refresh)f.dataset.optionNeedsRefresh="true";
  note(message);syncFooter();
 }
 async function submitOptions(f,command=null){
  if(f.dataset.optionSubmitting||f.dataset.replySubmitting||uploading()||f.dataset.replyRestoredAttempt==="true"||f.dataset.replyAttempted==="true")return;
  const root=f.closest("#reply"),card=main()?.dataset.card;
  const header=Boolean(command&&command.source!=="rapid")||footerAttempt?.source==="header";
  const rapid=command?.source==="rapid"||footerAttempt?.source==="rapid";
  const rapidDisposition=command?.disposition??footerAttempt?.params.reply_disposition;
  if(!card||f.dataset.optionNeedsRefresh||(!header&&!(rapid&&rapidDisposition==="unchanged")&&f.dataset.footerRecipientBlocked==="true"))return;
  if(footerAttempt&&footerAttempt.card!==card){optionsError(f,"Review the pending Options action on its original card before starting another.",false,header);return}
  const disposition=command?.disposition??f.elements.reply_disposition.value;
  if(!footerAttempt&&!header&&!rapid&&disposition==="schedule"&&!f.elements.reply_schedule_token.value){await previewReplySchedule(f);return}
  if(otherDirty(f)&&!confirm("Discard other unfinished edits and continue?"))return;
  if(!preserveReply()){optionsError(f,"Could not preserve the unsent reply. Nothing changed.",false,header);return}
  if(!footerAttempt&&dirtyReply()&&disposition!=="unchanged"&&!confirm("Apply the selected option without posting your unsent reply? The draft is kept."))return;
  if(!footerAttempt){
   const params={option_event:f.elements.option_event.value,option_revision:f.elements.option_revision.value,reply_disposition:disposition,reply_navigation:command?.navigation??f.elements.reply_navigation.value,origin:f.elements.origin?.value||"",reply_agent:disposition==="queue_agent"?(command?.agent??f.elements.reply_agent.value):"",reply_schedule_token:disposition==="schedule"?f.elements.reply_schedule_token.value:""};
   if(rapid){
    params.option_shortcut=command.shortcut;
    if(command.notices)params.option_notice_ids=command.notices;
    if(command.post)params.option_post_id=command.post;
    params.discussion_after=f.elements.discussion_after.value;
   }
   footerAttempt={card,params,source:header?"header":rapid?"rapid":"footer"};delete f.dataset.headerOptionsError;f.querySelector("[data-option-error]").hidden=true;footerPersist();
  }
  const attempt=footerAttempt;
  f.dataset.optionSubmitting="true";liveSubmitting.add(f);footerButton(f,"[data-options-submit]").disabled=true;syncFooter();
  try{
   const body=new URLSearchParams({...attempt.params,csrf:f.elements.csrf.value});
   const response=await fetch("/cards/"+card+"/options",{method:"POST",body,credentials:"same-origin",headers:{"X-Wall-Options":"1"}});
   if(!response.ok){
    const rejection=response.headers.get("X-Wall-Options-Rejected");
    if(rejection==="stale"||rejection==="invalid"){footerAttempt=null;footerPersist();f.elements.option_event.value=newOptionEvent()}
    optionsError(f,await responseError(response),rejection==="stale",header);return;
   }
   const locationHeader=response.headers.get("X-Wall-Options-Location");
   if(response.status!==204||response.headers.get("X-Wall-Options-Event")!==attempt.params.option_event||!locationHeader)throw Error("No exact action receipt received. Retry the very same Options action.");
   footerAttempt=null;if(!header&&(!rapid||attempt.params.option_shortcut==="done-route"))footerState.consume();footerPersist();f.elements.option_event.value=newOptionEvent();f.elements.option_revision.value=response.headers.get("X-Wall-Options-Revision")||f.elements.option_revision.value;
   const dest=new URL(locationHeader,location.href).href,same=new URL(dest).pathname===location.pathname;
   if(!header&&!rapid&&f.elements.reply_schedule_token)f.elements.reply_schedule_token.value="";
   await navigate(dest,splitCardOrigin(dest,location.href).url!==location.href,true,!same,[],attempt.params.origin,same&&dirtyReply()?["reply"]:[]);
   if(rapid&&replyForm()&&replyForm().dataset.replyRestoredAttempt!=="true")setFooterMode(replyForm().closest("#reply"),"options");
  }catch(err){if(footerAttempt===attempt){attempt.error=err.message;footerPersist()}optionsError(f,err.message,false,header)}
  finally{liveSubmitting.delete(f);delete f.dataset.optionSubmitting;syncFooter()}
 }
 document.addEventListener("click",async e=>{
  const b=e.target.closest("[data-option-reset],[data-header-option-reset]"),f=b?.hasAttribute("data-header-option-reset")?replyForm():b?.closest("form[data-reply]");if(!f||!f.dataset.optionNeedsRefresh)return;
  if(!preserveReply())return;
  try{
   const r=await fetch(location.href,{headers:fragmentHeaders(main()?.dataset.origin||""),credentials:"same-origin"});
   if(!r.ok||r.redirected)throw Error("Could not review latest card.");
   const html=await r.text(),fresh=new DOMParser().parseFromString(html,"text/html").querySelector("form[data-reply]");
   if(!fresh||!fresh.elements.option_revision)throw Error("No current card revision.");
   f.elements.option_revision.value=fresh.elements.option_revision.value;f.elements.option_event.value=newOptionEvent();
   delete f.dataset.optionNeedsRefresh;delete f.dataset.headerOptionsError;f.querySelector("[data-option-error]").hidden=true;f.querySelector("[data-option-reset]").hidden=true;b.hidden=true;
   // Retain the unsent reply's original guard; Options are now explicitly re-prepared.
   if(!replace(html,true,[],["reply"]))throw Error("Could not apply current metadata.");
   syncFooter();
  }catch(err){optionsError(f,err.message,true,b.hasAttribute("data-header-option-reset"))}
 });
 document.addEventListener("submit",async e=>{
  const f=e.target;
  if(f.matches('form[action="/logout"]')){try{sessionStorage.removeItem(queueReturnKey())}catch{};drafts.clearAll();dirtyForms.clear();dirty=false;return}
  if(globalCapture?.form===f&&(!preserveReply()||(otherDirty(f)&&!confirm("Discard other unsaved edits and open the new card?")))){e.preventDefault();return}
  if(f.matches("form[data-reply]")&&e.submitter?.name==="option_shortcut"){e.preventDefault();await submitOptions(f,rapidCommand(f,e.submitter.value));return}
  if(f.matches("form[data-reply]")&&(f.closest("#reply")?.dataset.footerMode==="options"||e.submitter?.hasAttribute("data-options-submit"))){e.preventDefault();await submitOptions(f);return}
  if(f.matches("form[data-reply]")&&f.dataset.footerRecipientBlocked==="true"){e.preventDefault();note("Choose an available action or eligible recipient.");return}
  if(f.matches("form[data-reply]")&&footerAttempt&&footerAttempt.card===main()?.dataset.card){e.preventDefault();note("Retry the pending Options action before posting.");return}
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
   const labelEditor=Boolean(menu?.hasAttribute("data-comment-label-editor")),actionMenu=Boolean(menu?.hasAttribute("data-comment-menu")),bottomMenu=actionMenu&&commentAnchor(menu)?.matches("[data-comment-menu-bottom]"),resolutionMenu=actionMenu&&commentAnchor(menu)?.matches("[data-comment-resolution-open]");
   const index=menu&&post?Array.from(post.querySelectorAll("[data-comment-menu]")).indexOf(menu):0;
   const active=editor?.details===menu?editor:null;
   let alert=f.querySelector("[data-comment-error]")||local?.querySelector("[data-comment-error]")||active?.dialog.querySelector("[data-comment-error]");
   if(active&&!alert){alert=document.createElement("p");alert.dataset.commentError="";alert.setAttribute("role","alert");active.dialog.prepend(alert)}
   if(alert){alert.hidden=true;alert.textContent=""}
   const buttons=[...f.querySelectorAll("button")];const body=new FormData(f,e.submitter);
   f.dataset.commentSubmitting="true";dirty=true;dirtyForms.add(f);
   if(active)active.submitting=true;buttons.forEach(b=>b.disabled=true);
   try{
    const r=await fetch(f.action,{method:"POST",body,credentials:"same-origin"});
    if(new URL(r.url,location.href).pathname==="/login")throw Error("Session expired. Sign in separately before retrying.");
    if(!r.ok){if(r.status===409&&f.matches("[data-comment-edit]"))f.querySelector("[data-comment-correction]").hidden=false;throw Error(await responseError(r));}
    if(!r.redirected||new URL(r.url).pathname!==location.pathname)throw Error("No comment action redirect received. Check the card before retrying.");
    if(active){active.submitting=false;closeEditor(false)}
    if(local)local.open=false;
    if(preserveReply){for(const other of dirtyForms)if(!other.matches("form[data-reply]"))dirtyForms.delete(other);dirty=dirtyForms.size>0}else{dirty=false;dirtyForms.clear()}
    const dest=new URL(r.url);if(postID)dest.hash=postID;
    await navigate(dest.href,dest.href!==location.href,true,false,postID?[postID]:[],f.elements.origin?.value,preserveReply?["reply"]:[]);
    const fresh=postID&&document.getElementById(postID);
    if(fresh){
     const target=fresh.matches("details:not([open])")?fresh.querySelector(":scope > summary"):labelEditor?fresh.querySelector("[data-comment-label-editor] > summary"):actionMenu?fresh.querySelector(resolutionMenu?"[data-comment-resolution-open]":bottomMenu?"[data-comment-menu-bottom]:not([hidden])":"[data-comment-menu] > summary")||fresh.querySelector("[data-comment-menu] > summary"):local?fresh.querySelector("[data-comment-role-editor] > summary"):fresh.querySelectorAll("[data-comment-menu] > summary")[Math.max(0,index)];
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
  if(f.matches("form[data-navigation-context]")){
   e.preventDefault();if(f.dataset.contextSubmitting||uploading()||replyForm()?.dataset.replySubmitting==="true"||footerAttempt&&footerAttempt.card===main()?.dataset.card){note("Finish the current action before changing search.");return;}
   if(otherDirty(f)&&!confirm("Discard other unfinished edits and apply search context?"))return;
   if(!preserveReply()){note("Your reply draft could not be saved. Finish it before changing the context.");return}
   const formData=new FormData(f,e.submitter),from=route(),oldOrigin=main()?.dataset.origin||"",error=f.querySelector("[data-navigation-context-error]");
   if(!formData.get("mode"))formData.set("mode","apply");
   // Only one enabled direction field is sent, with an explicit empty value
   // when the existing query controls ordering.
   if(!formData.has("sort_direction"))formData.set("sort_direction","");
   f.dataset.contextSubmitting="true";error.hidden=true;error.textContent="";
   const fields=[...f.querySelectorAll("input,textarea,select,button")].filter(el=>!el.disabled);
   fields.forEach(el=>el.disabled=true);
   cancelSearch();const n=++generation;pending=null;
   try{
    const r=await fetch(f.action,{method:"POST",body:formData,credentials:"same-origin"});
    if(!r.ok||r.redirected)throw Error(await responseError(r));
    const receipt=await r.json(),dest=splitCardOrigin(location.href,location.href,receipt.origin);
    if(!dest.card||!dest.origin||dest.origin!==receipt.origin||route()!==from||n!==generation||main()?.dataset.origin!==oldOrigin)throw Error("Navigation context was not confirmed. The previous search is unchanged.");
    const fragment=await fetch(dest.url,{headers:fragmentHeaders(dest.origin),credentials:"same-origin"});
    if(!fragment.ok||fragment.redirected)throw Error("Cannot refresh the card context. The previous search is unchanged.");
    const html=await fragment.text(),fresh=new DOMParser().parseFromString(html,"text/html").querySelector("main[data-wall]");
    if(n!==generation||route()!==from||main()?.dataset.origin!==oldOrigin||!fresh||fresh.dataset.card!==main()?.dataset.card||fresh.dataset.origin!==receipt.origin)throw Error("Navigation context changed while loading; apply again.");
    const keepReply=Boolean(dirtyReply())&&Boolean(main()?.querySelector("#reply"))&&Boolean(fresh.querySelector("#reply"));
    dirtyForms.delete(f);dirty=dirtyForms.size>0;
    if(!replace(html,true,["origin-navigation","breadcrumb"],keepReply?["reply"]:[],true))throw Error("Could not update this card without losing your draft. Previous search retained.");
    // A preserved reply belongs to the same card but must use the newly
    // chosen search when an explicit after-reply action is later submitted.
    if(keepReply&&replyForm()?.elements.origin){replyForm().elements.origin.value=receipt.origin;drafts.saveReply(replyForm())}
    syncOrigin();subscription();main()?.querySelector("[data-navigation-context-menu] > summary")?.focus({preventScroll:true});
    note(receipt.position==="start"?"Search applied. Next starts from the first eligible match.":"Search context applied.");
   }catch(err){if(f.isConnected){error.textContent=err.message;error.hidden=false;dirtyForms.add(f);dirty=true}subscription();note(err.message)}
   finally{delete f.dataset.contextSubmitting;fields.forEach(el=>el.disabled=false)}
   return;
  }
  if(f.matches("form[data-async]")&&editor?.details.hasAttribute("data-queue-row-menu")&&editor.content.contains(f)){
   e.preventDefault();await submitQueueRowAction(f,e.submitter);return;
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
  e.preventDefault();if(f.dataset.replySubmitting==="true"||f.dataset.statusSubmitting==="true"||f.dataset.captureSubmitting==="true")return;if(uploading()){note("Wait for the attachment upload to finish.");return}if(f.matches('form[action$="/read"]'))await readOpening;const statusForm=f.matches("[data-status-form]"),keepReply=Boolean((statusForm||f.matches("[data-routing-preference]")||f.closest("[data-route-schedule]"))&&[...dirtyForms].some(other=>other.matches("form[data-reply]")));const footerNav=null;if((f.closest(".card-header,.card-actions-menu,.queue-label-editor,[data-sharing-editor],form[data-close-next]")&&(!preserveReply()||otherDirty(f)))&&!confirm("Discard other unsaved edits and continue?"))return;if(footerNav)footerNav.dataset.submitting="true";if(statusForm){clearStatusError(f);f.dataset.statusSubmitting="true";dirtyForms.add(f)}dirty=true;liveSubmitting.add(f);
  const scheduleSave=Boolean(f.elements.schedule_token&&f.closest("[data-schedule-confirm]"));if(scheduleSave){f.dataset.statusSubmitting="true";dirtyForms.add(f)}
  const cardEdit=(editor?.details.hasAttribute("data-card-edit")||editor?.details.hasAttribute("data-sharing-editor"))&&editor.content.contains(f);
  let cardEditError=null;
  if(cardEdit){cardEditError=f.querySelector("[data-card-edit-error]");if(!cardEditError){cardEditError=document.createElement("p");cardEditError.setAttribute("role","alert");cardEditError.setAttribute("data-card-edit-error","");f.append(cardEditError)}cardEditError.hidden=true;cardEditError.textContent="";}
  const isCapture=f.matches('form[action="/cards"]'),captureSubmit=isCapture?f.querySelector(".capture-actions button:not([data-capture-cancel])"):null;
  let captureSaved=false;
  try{const reply=f.matches("[data-reply]");if(reply){f.dataset.replySubmitting="true";f.dataset.replyAttempted="true";dirtyForms.add(f);drafts.saveReply(f,true)}
    const body=new FormData(f,e.submitter);
    if(isCapture){f.dataset.captureSubmitting="true";dirtyForms.add(f);f.querySelector("[data-capture-inline-error]")?.setAttribute("hidden","");globalCapture?.dialog.querySelector("[data-capture-error]")?.setAttribute("hidden","");if(captureSubmit)captureSubmit.disabled=true}
    const r=await fetch(f.getAttribute("action"),{method:"POST",body,credentials:"same-origin",headers:reply?{"X-Wall-Reply":"1"}:scheduleSave?{"X-Wall-Schedule":"1"}:{}});
    if(!r.ok)throw Error(await responseError(r));
    if(cardEdit&&(!r.redirected||new URL(r.url).pathname==="/login"))throw Error("Save not confirmed. Sign in or refresh before retrying.");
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
      dest=new URL(r.headers.get("X-Wall-Reply-Location"),location.href).href;const once=footerState.snapshot().once,used=footerChoice(f);if(once&&once.disposition===used.disposition&&once.agent===used.agent){footerState.consume();footerPersist();}drafts.clearReply(f);delete f.dataset.replyAttempted;dirtyForms.delete(f);
    }
    if(scheduleSave){if(r.status!==204||!r.headers.get("X-Wall-Schedule-Location")||!r.headers.get("X-Wall-Schedule-Timer"))throw Error("No timer save receipt received. Stay here and retry the same confirmed preview.");dest=new URL(r.headers.get("X-Wall-Schedule-Location"),location.href).href;}
    const sameCard=new URL(dest,location.href).pathname===location.pathname;
    const frame=f.closest("[id^=post-]")||f.closest("[data-wall-frame],#reply");if(editor&&editor.content.contains(f))closeEditor(false);if(globalCapture?.form===f)closeCapture(false);if(statusForm)f.closest("[data-status-editor]").open=false;dirtyForms.delete(f);dirty=dirtyForms.size>0;await navigate(dest,splitCardOrigin(dest,location.href).url!==location.href,true,!sameCard&&(reply||scheduleSave),sameCard&&frame?[frame.dataset.wallFrame||frame.id]:[],f.elements.origin?.value||f.elements.compose_context?.value,sameCard&&keepReply?["reply"]:[]);if(statusForm)main()?.querySelector("[data-status-editor] > summary")?.focus({preventScroll:true})}catch(e){if(isCapture)captureFormError(f,e.message);else if(f.matches("[data-reply]")){replyError(f,e.message)}else if(statusForm)statusError(f,e.message,f.elements.status.value==="route_agent"?f.elements.send_agent:f.elements.status.value==="blocked"&&f.elements.blocker_source?.value?f.elements.blocker_source:f.elements.status);else if(cardEditError){cardEditError.textContent=e.message;cardEditError.hidden=false;note(e.message)}else if(f.closest("[data-schedule-confirm]")){f.closest("[data-schedule-confirm]").querySelector("[data-schedule-confirm-error]").textContent=e.message}else note(e.message)}finally{liveSubmitting.delete(f);delete f.dataset.replySubmitting;delete f.dataset.statusSubmitting;if(!captureSaved){delete f.dataset.captureSubmitting;if(captureSubmit)captureSubmit.disabled=false};if(footerNav)delete footerNav.dataset.submitting}
 });
 // An explicitly dismissed stale row editor may need a fresh fragment if
 // its conflict occurred while WSS was disconnected. Never discard another
 // unsaved edit or replace the current route.
 async function refreshRejectedQueue(id){
  const here=route(),g=generation,frame='row-'+id;
  try{
   const r=await fetch(here,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
   if(!r.ok||r.redirected)throw Error("Record changed. Reload the queue to review the latest state.");
   const html=await r.text();
   if(g!==generation||here!==route()||editor||dirty)return;
   const fresh=new DOMParser().parseFromString(html,"text/html").querySelector("main[data-wall]");
   const current=main()?.querySelector('tr[data-wall-frame="'+frame+'"]');
   const incoming=fresh?.querySelector('tr[data-wall-frame="'+frame+'"]');
   // A WSS update may have already installed a newer revision while the
   // fallback GET was in flight. Do not overwrite it.
   if(incoming&&(!current||Number(current.dataset.queueRevision)>Number(incoming.dataset.queueRevision)))return;
   if(!replace(html,true))throw Error("Record changed. Reload the queue to review the latest state.");
   if(document.activeElement===document.body)(main()?.querySelector('tr[data-wall-frame="'+frame+'"] [data-queue-row-menu]>summary')||searchForm()?.querySelector("input"))?.focus({preventScroll:true});
  }catch(error){if(g===generation&&here===route())note(error.message)}
 }
 // A row action is an explicit, revision-guarded mutation. Keep the open
 // editor (including the reviewed absolute wake time) until its receipt.
 // Use the current subscription, never navigate to a card or re-run all
 // queue controls. If WSS is offline/delayed, fetch the same queue fragment.
 async function submitQueueRowAction(f,submitter){
  const active=editor;if(!active||active.submitting)return;
  const row=active.details.closest("tr[data-queue-revision]"),id=active.details.dataset.queueRowMenu;
  const revision=Number(row?.dataset.queueRevision),here=route(),g=generation;
  const alert=active.content.querySelector("[data-queue-action-error]");
  if(!row||!Number.isSafeInteger(revision)||revision<1)return;
  alert.hidden=true;alert.textContent="";
  if([...dirtyForms].some(other=>other.isConnected&&!active.content.contains(other))){
   alert.textContent="Finish the other edit first; this action has not been submitted.";alert.hidden=false;return;
  }
  const buttons=[...active.content.querySelectorAll("button")].map(b=>[b,b.disabled]);
  const body=new FormData(f,submitter);
  active.submitting=true;dirty=true;dirtyForms.add(f);buttons.forEach(([b])=>b.disabled=true);
  let committed=false;
  function observed(root,rev){
   const queue=root?.querySelector("section[data-wall-frame=queue]");
   if(!queue)return false;
   const current=queue.querySelector('tr[data-wall-frame="row-'+id+'"]');
   return !current||Number(current.dataset.queueRevision)>=rev;
  }
  try{
   const r=await fetch(f.action,{method:"POST",body,credentials:"same-origin",headers:{"X-Wall-Queue-Action":"1"}});
   if(new URL(r.url,location.href).pathname==="/login")throw Error("Session expired. Sign in separately before retrying.");
   if(!r.ok){if(r.status===409)active.queueConflict=true;throw Error(await responseError(r))}
   const nextRevision=Number(r.headers.get("X-Wall-Queue-Revision"));
   if(r.status!==204||r.headers.get("X-Wall-Queue-Card")!==id||!Number.isSafeInteger(nextRevision)||(f.hasAttribute("data-queue-description")?nextRevision<revision:nextRevision<=revision))throw Error("No action receipt received. Check the queue before retrying.");
   committed=true;
   const nextRow=row.nextElementSibling,prevRow=row.previousElementSibling;
   const fallback=nextRow?.dataset.wallFrame||prevRow?.dataset.wallFrame;
   for(const saved of [...dirtyForms])if(active.content.contains(saved))dirtyForms.delete(saved);
   buttons.forEach(([b,disabled])=>b.disabled=disabled);
   active.submitting=false;closeEditor(false);
   // WSS events received during the dialog are held as pending. Only
   // apply a snapshot which reflects the committed revision/filter change.
   const incoming=pending?.generation===g&&pending.path===here?new DOMParser().parseFromString(pending.html,"text/html").querySelector("main[data-wall]"):null;
   if(observed(incoming,nextRevision))replace(pending.html,true);
   if(!observed(main(),nextRevision))await new Promise(resolve=>setTimeout(resolve,600));
   if(generation!==g||route()!==here)return;
   if(!observed(main(),nextRevision)){
    const fragment=await fetch(here,{headers:{"X-Wall-Fragment":"1"},credentials:"same-origin"});
    if(!fragment.ok||fragment.redirected)throw Error("Action saved. Reload the queue to see the result.");
    const html=await fragment.text();
    if(generation!==g||route()!==here)return;
    if(!observed(main(),nextRevision)){
     if(dirty||editor){note("Action saved. Finish the current edit before refreshing the queue.");return}
     if(!observed(new DOMParser().parseFromString(html,"text/html").querySelector("main[data-wall]"),nextRevision)||!replace(html,true))throw Error("Action saved. Reload the queue to see the result.");
    }
   }
   if(!row.isConnected&&generation===g&&route()===here&&!editor&&!dirty){
    const focused=document.activeElement;
    if(!focused||focused===document.body){
     const target=fallback&&main()?.querySelector('tr[data-wall-frame="'+fallback+'"] [data-queue-row-menu] > summary');
     (main()?.querySelector('tr[data-wall-frame="row-'+id+'"] [data-queue-row-menu]>summary')||target||main()?.querySelector("[data-queue-row-menu]>summary")||searchForm()?.querySelector("input"))?.focus({preventScroll:true});
    }
   }
  }catch(error){
   if(committed){note(error.message);return}
   alert.textContent=error.message;alert.hidden=false;
   const confirmAlert=f.closest("[data-schedule-confirm]")?.querySelector("[data-schedule-confirm-error]");
   if(confirmAlert)confirmAlert.textContent=error.message;
   if(pending?.generation===generation&&pending.path===route())offer(pending);else note(error.message);
  }finally{active.submitting=false;buttons.forEach(([b,disabled])=>b.disabled=disabled)}
 }

 // Both controls open the same native disclosure and its original form nodes.
 const commentAnchors=new WeakMap(),observedComments=new Set();
 function commentAnchor(menu){return commentAnchors.get(menu)||menu?.querySelector(":scope > summary")}
 function placeCommentMenu(menu){
  if(!menu?.open)return;
  const anchor=commentAnchor(menu),panel=menu.querySelector(".comment-action-options");
  if(!anchor?.isConnected||!panel)return;
  const rect=anchor.getBoundingClientRect(),margin=8,viewportWidth=document.documentElement.clientWidth||innerWidth,viewportHeight=document.documentElement.clientHeight||innerHeight;
  const width=Math.min(352,viewportWidth-2*margin),height=Math.max(80,Math.min(viewportHeight-2*margin,Math.floor(viewportHeight*.75)));
  menu.dataset.positioned="";
  const x=Math.max(margin,Math.min(rect.left,viewportWidth-width-margin));
  const below=viewportHeight-rect.bottom-margin,above=rect.top-margin;
  const y=below>=Math.min(panel.scrollHeight,height)||below>=above?Math.max(margin,Math.min(rect.bottom,viewportHeight-height-margin)):Math.max(margin,rect.top-Math.min(panel.scrollHeight,height));
  menu.style.setProperty("--comment-menu-width",width+"px");
  menu.style.setProperty("--comment-menu-x",x+"px");menu.style.setProperty("--comment-menu-y",y+"px");
  menu.style.setProperty("--comment-menu-height",Math.min(height,viewportHeight-y-margin)+"px");
 }
 function commentMenuUpdate(){for(const menu of main()?.querySelectorAll("[data-comment-menu][open]")||[])placeCommentMenu(menu)}
 function commentMenuReady(){
  for(const choice of main()?.querySelectorAll("[data-supersede-reply-add]")||[]){
   choice.hidden=false;
   const ids=choice.closest("form")?.elements.supersedes_post_ids.value.split(/[,\s]+/).filter(Boolean)||[];
   choice.setAttribute("aria-pressed",String(ids.includes(choice.dataset.supersedeReplyAdd)));
  }
  for(const body of observedComments)if(!body.isConnected){commentBodySizes?.unobserve(body);observedComments.delete(body)}
  for(const post of main()?.querySelectorAll(".post")||[]){
   const b=post.querySelector("[data-comment-menu-bottom]"),body=post.querySelector(":scope > div");
   if(!b||!body)continue;
   for(const delegate of post.querySelectorAll("[data-comment-menu-editor]"))delegate.hidden=false;
   if(!observedComments.has(body)){observedComments.add(body);commentBodySizes?.observe(body)}
   const long=body.getBoundingClientRect().height>=360;
   post.toggleAttribute("data-long-comment",long);b.hidden=!long;
  }
 }
 const commentBodySizes=typeof ResizeObserver==="undefined"?null:new ResizeObserver(commentMenuReady);
 new MutationObserver(commentMenuReady).observe(document.body,{childList:true,subtree:true});
 commentMenuReady();
 window.addEventListener("resize",()=>{commentMenuReady();commentMenuUpdate()});
 window.addEventListener("scroll",commentMenuUpdate,true);
 document.addEventListener("input",e=>{
  const input=e.target.closest("input[name=supersedes_post_ids]");
  if(!input)return;
  const f=input.form;
  if(input.value.trim()&&f.elements.post_kind.value!=="action"){f.elements.post_kind.value="action";f.elements.post_kind.dispatchEvent(new Event("change",{bubbles:true}))}
  const ids=input.value.split(/[,\s]+/).filter(Boolean);
  for(const c of f.querySelectorAll("[data-supersede-reply-add]"))c.setAttribute("aria-pressed",String(ids.includes(c.dataset.supersedeReplyAdd)));
 });
 document.addEventListener("click",e=>{
  const bottom=e.target.closest("[data-comment-menu-bottom]"),top=e.target.closest("[data-comment-menu] > summary"),resolution=e.target.closest("[data-comment-resolution-open]");
  if(bottom||top||resolution){
   const trigger=bottom||top||resolution,menu=trigger.closest(".post")?.querySelector("[data-comment-menu]");
   if(!menu||editor||forkOpen())return;
   if(menu.open&&commentAnchor(menu)!==trigger){
    e.preventDefault();commentAnchors.set(menu,trigger);placeCommentMenu(menu);menu.querySelector(resolution?"[data-comment-resolution-first]":".comment-action-options a")?.focus({preventScroll:true});return;
   }
   commentAnchors.set(menu,trigger);
   e.preventDefault();menu.open=!menu.open;if(menu.open){placeCommentMenu(menu);menu.querySelector(resolution?"[data-comment-resolution-first]":".comment-action-options a")?.focus({preventScroll:true})}else trigger.focus({preventScroll:true});
   return;
  }
  const choice=e.target.closest("[data-supersede-reply-add]");
  if(choice){
   const f=choice.closest("form[data-reply]"),input=f?.elements.supersedes_post_ids;
   if(input&&!input.disabled){
    const values=input.value.split(/[,\s]+/).filter(Boolean),id=choice.dataset.supersedeReplyAdd;
    const i=values.indexOf(id);if(i>=0)values.splice(i,1);else values.push(id);
    input.value=values.join(", ");input.dispatchEvent(new Event("input",{bubbles:true}));input.focus();
   }
   return;
  }
  const delegate=e.target.closest("[data-comment-menu-editor]");
  if(delegate){
   const menu=delegate.closest("[data-comment-menu]"),target=menu?.closest(".post")?.querySelector("[data-comment-"+delegate.dataset.commentMenuEditor+"-editor] > summary");
   if(target){e.preventDefault();if([...dirtyForms].some(f=>menu.contains(f))&&!confirm("Discard unfinished comment action?"))return;closeCardMenu(menu);target.click();target.focus({preventScroll:true})}
  }
  const copy=e.target.closest("[data-comment-copy]");
  if(copy&&e.button===0&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey&&!e.altKey&&navigator.clipboard?.writeText){
   e.preventDefault();navigator.clipboard.writeText(copy.href).then(()=>note("Comment link copied.")).catch(()=>note("Copy unavailable. Use Copy Link Address from the link’s context menu."));
  }
 });
 function closeCardMenu(menu){
  if(!menu||menu.querySelector("[data-comment-submitting=true],[data-status-submitting=true],[data-context-submitting=true]"))return;
  if(editor?.details===menu){closeEditor();return}
  const localSchedule=menu.querySelector("[data-route-schedule]");if(localSchedule){localSchedule.querySelector("[data-schedule-confirm]")?.remove();const preview=localSchedule.querySelector("[data-schedule-preview]");if(preview)preview.hidden=false;setScheduleNavigation(menu,"stay");}
  for(const f of menu.querySelectorAll("form")){f.reset();dirtyForms.delete(f);if(f.matches("[data-status-form]")){clearStatusError(f);statusReason(f)}}
  for(const alert of menu.querySelectorAll("[data-comment-error],[data-navigation-context-error]")){alert.hidden=true;alert.textContent=""}
  for(const button of menu.querySelectorAll("[data-comment-correction]"))button.hidden=true;
  if(menu.hasAttribute("data-comment-menu")){
   for(const section of menu.querySelectorAll(".comment-action-options details"))section.open=false;
   for(const picker of menu.querySelectorAll("[data-supersede-picker]")){picker.querySelector("[data-supersede-result]").replaceChildren();picker.querySelector("p").hidden=false;picker.querySelector("[data-supersede-error]").hidden=true;}
  }
  dirty=dirtyForms.size>0;menu.open=false;(menu.hasAttribute("data-comment-menu")?commentAnchor(menu):menu.querySelector("summary"))?.focus({preventScroll:true});
 }
 document.addEventListener("click",e=>{const edit=e.target.closest("[data-schedule-edit]"),local=edit?.closest("[data-route-schedule]");if(edit&&(editor?.content.contains(edit)||local)){e.preventDefault();edit.closest("[data-schedule-confirm]").remove();const form=(local||editor.content).querySelector("[data-schedule-preview]");form.hidden=false;form.querySelector("select").focus()}});
 document.addEventListener("click",e=>{const button=e.target.closest("[data-close-card-menu]");if(button){e.preventDefault();closeCardMenu(button.closest("details.card-menu"))}});
 function openCardSchedule(mode,returnFocus){
  const details=main()?.querySelector("[data-card-schedule-editor]"),summary=details?.querySelector(":scope > summary");
  if(!summary||editor||forkOpen())return;
  const statusMenu=main()?.querySelector(".card-header [data-status-editor]");if(statusMenu?.open)closeCardMenu(statusMenu);
  summary.click();if(editor?.details===details){editor.returnFocus=returnFocus||statusMenu?.querySelector(":scope > summary");setScheduleNavigation(details,mode);}
 }
 document.addEventListener("click",e=>{const trigger=e.target.closest("[data-open-card-schedule]");if(!trigger)return;e.preventDefault();openCardSchedule("stay",trigger.closest("[data-status-editor]")?.querySelector(":scope > summary"))});
 document.addEventListener("click",e=>{
  const trigger=e.target.closest("[data-open-routing]");if(!trigger)return;
  e.preventDefault();const launcher=trigger.closest(".card-actions-menu,.footer-menu");launcher?.removeAttribute("open");
  if(trigger.dataset.openRouting==="route_schedule"&&main()?.querySelector("[data-card-schedule-editor]")){openCardSchedule(trigger.hasAttribute("data-snooze-next")?"next":"stay",launcher?.querySelector(":scope > summary"));return;}
  queueMicrotask(()=>{
   const menu=main()?.querySelector(".card-header [data-status-editor]"),form=menu?.querySelector("[data-status-form]");
   if(!menu||!form)return;menu.open=true;
   // Keep a single contextual routing editor and make it visible even from footer commands.
   if(trigger.dataset.openRouting!=="preference"){const pref=menu.querySelector(".routing-preference");if(pref)pref.open=false;}
   menu.querySelector(":scope > summary")?.scrollIntoView({block:"nearest",inline:"nearest"});
   if(trigger.dataset.openRouting==="preference"){const pref=menu.querySelector(".routing-preference");if(pref){pref.open=true;pref.querySelector("select")?.focus({preventScroll:true})}}
   else {form.elements.status.value=trigger.dataset.openRouting;statusReason(form);if(trigger.dataset.openRouting==="route_schedule"){const local=menu.querySelector("[data-route-schedule]");local?.querySelector("[data-schedule-confirm]")?.remove();const preview=local?.querySelector("[data-schedule-preview]");if(preview)preview.hidden=false;setScheduleNavigation(menu,trigger.hasAttribute("data-snooze-next")?"next":"stay")}form.elements.status.focus({preventScroll:true})}
  });
 });
 document.addEventListener("keydown",e=>{
  const summary=e.target.closest("[data-local-menu] > summary,[data-comment-menu-bottom],[data-comment-resolution-open]");
  if(!summary||!["Enter"," "].includes(e.key)||e.repeat)return;
  e.preventDefault();summary.click();
 });
 document.addEventListener("toggle",e=>{
  const menu=e.target;
  if(menu.matches?.("[data-comment-menu]")){
   menu.closest(".post")?.querySelector("[data-comment-menu-bottom]")?.setAttribute("aria-expanded",String(menu.open));
   menu.closest(".post")?.querySelector("[data-comment-resolution-open]")?.setAttribute("aria-expanded",String(menu.open));
   if(menu.open){placeCommentMenu(menu);if(!menu.contains(document.activeElement))menu.querySelector(".comment-action-options a")?.focus({preventScroll:true})}
   else delete menu.dataset.positioned;
  }else if(menu.matches?.("[data-local-menu]")&&menu.open&&!menu.contains(document.activeElement))menu.querySelector(":scope > summary")?.focus();
 },true);
 document.addEventListener("click",e=>{
  for(const menu of main()?.querySelectorAll("[data-local-menu][open]")||[]){
   // A trusted routing click can run its queued microtask before this document listener.
   // Do not treat the very click that opens the status editor as an outside dismissal.
   if(menu.matches("[data-status-editor]")&&e.target.closest("[data-open-routing]"))continue;
   if(menu.contains(e.target)||menu.querySelector("[data-comment-submitting=true],[data-status-submitting=true],[data-context-submitting=true]")||(menu.hasAttribute("data-comment-menu")&&((e.target.closest("[data-comment-menu-bottom],[data-comment-resolution-open]")&&menu.closest(".post")===e.target.closest(".post"))||[...dirtyForms].some(f=>menu.contains(f)))))continue;
   menu.open=false;
  }
 });
 document.addEventListener("keydown",e=>{if(e.key!=="Escape")return;const menu=e.target.closest("details.card-menu[open],details.card-actions-menu[open]");if(menu&&(!menu.matches(".card-actions-menu")||!editor)){e.preventDefault();closeCardMenu(menu)}});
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

 const connectionStatus=document.getElementById("live-connection"),connectionText=connectionStatus?.querySelector("[data-connection-message]"),connectionRetry=connectionStatus?.querySelector("[data-connection-retry]");
 function connectionState({phase,attempt,max,delay}){
  if(!connectionStatus)return;
  connectionStatus.dataset.connectionState=phase;
  connectionStatus.hidden=phase==="idle"||phase==="live"||phase==="connecting";
  if(connectionRetry)connectionRetry.hidden=phase!=="disconnected";
  if(!connectionText)return;
  const message=phase==="disconnected"?"Live updates disconnected. You can still read and edit this page; retry to resume live updates.":phase==="retrying"?"Live updates disconnected. "+(delay?"Retrying in "+Math.ceil(delay/1000)+"s":"Reconnecting")+(attempt?" ("+attempt+"/"+max+")":"")+".":phase==="connecting"?"Connecting live updates…":"";
  if(connectionText.textContent!==message)connectionText.textContent=message;
 }
 const versionChangePending=()=>versionReload.pending()||Boolean(document.getElementById("wall-version-notice"));
 const connection=createLiveConnection({
  canConnect:()=>!versionChangePending(),
  openSocket:()=>{const u=new URL("/ws",location.href);u.protocol=location.protocol==="https:"?"wss:":"ws:";return new WebSocket(u)},
  onSocket:ws=>{socket=ws},
  onOpen:()=>{versionReload.check();if(!versionChangePending())subscription()},
  onDisconnect:()=>{
   versionReload.check();
   // The next subscription is a full fresh snapshot; never offer an old
   // socket's queued fragment during the gap. Existing search HTTP fallback
   // remains usable and no local draft or selection is touched.
   pending=null;clearTimeout(pendingTimer);pendingTimer=null;clearLiveNotice();
  },
  onState:connectionState,
  onMessage:(ws,event)=>{
   if(socket!==ws||versionChangePending())return;
   if(isSearchFragment(liveSearch,event)){
    const request=liveSearch;
    if(event.type==="fragment_error"){failSearch(request,"Search expression is invalid or unavailable. Previous results retained.");return}
    if(event.type==="fragment"&&typeof event.html==="string"){applySearch(request,event.html);return}
   }
   if(event.type==="heartbeat"||!subscribed||event.generation!==generation||event.path!==route()||event.path!==subscribed.path)return;
   if(event.type==="fragment_error"){note("Cannot refresh this view live. Reload when ready.");return}
   if(event.type!=="fragment"||typeof event.html!=="string")return;
   applyLive(event);
  }
 });
 connectionRetry?.addEventListener("click",()=>connection.retry());
 // A cached history document must not keep a second active socket while
 // another page is visible; restore its current subscription on pageshow.
 window.addEventListener("pagehide",e=>{if(e.persisted)connection.stop()});
 window.addEventListener("pageshow",e=>{if(e.persisted)connection.start()});

 restoreDrafts();
 const earlySearch=restoreStartupSearch(searchForm(),route(),drafts);
 const startConnection=()=>{
  connection.start();
  if(earlySearch&&liveQueueForm(searchForm()))queueSearch(searchForm());
 };
 if(initialHistoryOrigin&&initialHistoryOrigin!==main()?.dataset.origin){
  // Restore cached origin on the same DOM as the initial server view. Do
  // not subscribe before restoring: an old-origin fragment can otherwise
  // race the hydration request and a full replacement discards early clicks.
  navigate(location.href,false,true,true,[],initialHistoryOrigin,[],true).finally(startConnection);
 }else{startConnection();syncOrigin();openPostAnchor();openedCard()}

})();

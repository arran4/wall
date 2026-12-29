// Install post controls before SPA navigation or live discussion fragments.
import "./post-blocks.mjs";
import {createSessionDrafts} from "./session-drafts.mjs";
import {splitCardOrigin,originHistory,historyOrigin,fragmentHeaders} from "./queue-origin.mjs";
import {installCardCopy} from "./card-copy.mjs";
import { installImageViewer } from "./image-viewer.mjs";
import { installChipEditor } from "./chip-editor.mjs";
import { patchDiscussion, patchQueue, sameServerFragment, rememberDiscussion } from "./discussion-fragments.mjs";
import { installAttachmentEditor, submitAttachmentEditor } from "./attachment-editor.mjs";
(() => {
 const main=()=>document.querySelector("main[data-wall]"), status=()=>document.getElementById("updates");
 if(!status()||location.pathname==="/oauth/consent")return;
 const tab=typeof history.state?.wallTab==="string"&&/^[a-f0-9]{32}$/.test(history.state.wallTab)?history.state.wallTab:Array.from(crypto.getRandomValues(new Uint8Array(16)),b=>b.toString(16).padStart(2,"0")).join("");
 history.replaceState({...history.state,wallTab:tab},"");
 const drafts=createSessionDrafts(main,tab,t=>status().textContent=t);
 rememberDiscussion(main());
 let explicitPostAnchor="";
 function openPostAnchor(){
  const hash=location.hash;explicitPostAnchor=hash;if(!/^#post-[0-9]+$/.test(hash))return;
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
 const dirtyForms=new Set();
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
 function openedCard(){opening=Boolean(main()?.dataset.card);maybeReadOpenedCard()}
 document.addEventListener("visibilitychange",maybeReadOpenedCard);
 const forkDialog=()=>main()?.querySelector("#fork-dialog");
 const forkOpen=()=>Boolean(forkDialog()?.open);
 let forkTrigger=null,forkSubmitting=false,editor=null,globalCapture=null,captureLoading=false,parentPreview=null,parentLoading=false;
 function closeEditor(reset=true){
  if(!editor)return;
  const {details,summary,dialog,content}=editor;editor=null;
  if(reset)for(const f of content.querySelectorAll("form")){f.reset();dirtyForms.delete(f)}
  dialog.close();for(const node of [...content.childNodes])details.insertBefore(node,dialog);
  dialog.remove();details.open=false;dirty=dirtyForms.size>0;summary.focus();
 }
 document.addEventListener("click",e=>{
  const summary=e.target.closest("details[data-dialog-editor]>summary");
  if(!summary||editor||forkOpen()||typeof HTMLDialogElement==="undefined"||!HTMLDialogElement.prototype.showModal)return;
  e.preventDefault();
  const details=summary.parentElement,dialog=document.createElement("dialog"),heading=document.createElement("h2"),content=document.createElement("div"),cancel=document.createElement("button");
  dialog.className="wall-editor-dialog";dialog.setAttribute("aria-labelledby","wall-editor-title");heading.id="wall-editor-title";heading.textContent=summary.textContent.trim();
  cancel.type="button";cancel.className="dialog-close";cancel.textContent="Close";
  details.open=true;for(const node of [...details.childNodes])if(node!==summary)content.append(node);
  if(!content.querySelector("[data-close-card-menu]"))dialog.append(heading,content,cancel);else dialog.append(heading,content);
  details.append(dialog);editor={details,summary,dialog,content};dialog.showModal();
  cancel.addEventListener("click",()=>closeEditor());
  dialog.addEventListener("cancel",event=>{event.preventDefault();closeEditor()});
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

 function refreshQueueReturn(){
  if(!main()?.dataset.composeUrl)return;
  const valid=value=>{try{const u=new URL(value,location.origin);return u.origin===location.origin&&!u.hash&&!u.username&&!u.password&&(u.pathname==="/"||/^\/collections\/[^/]+$/.test(u.pathname))&&u.searchParams.has("q")&&[...u.searchParams.keys()].every(k=>k==="q")?u.pathname+u.search:""}catch{return ""}};
  let url=valid(main()?.dataset.queueReturn);
  const key="wall.queueReturn:"+main().dataset.queueScope;
  try{if(url)sessionStorage.setItem(key,url);else url=valid(sessionStorage.getItem(key))}catch{}
  if(url)for(const link of document.querySelectorAll("[data-queue-return-link]")){if(link.getAttribute("href")!==url)link.setAttribute("href",url)}
 }
 function refreshComposeLink(){
  const link=document.querySelector("a[data-new-discussion]"),url=main()?.dataset.composeUrl;
  if(link&&url&&link.getAttribute("href")!==url)link.setAttribute("href",url);
 }
 refreshComposeLink();refreshQueueReturn();
 function replyError(f,message){
  const alert=f.querySelector("[data-reply-error]");alert.textContent=message;alert.hidden=false;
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
   const form=content.querySelector("form");dialog.append(heading,alert,content,cancel);document.body.append(dialog);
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
 function subscription(){
  const path=location.pathname==="/"||location.pathname==="/guidance"||location.pathname==="/projects"||location.pathname.startsWith("/collections/")||/^\/cards\/[a-f0-9]{32}$/.test(location.pathname)?route():"";
  subscribed={path,generation,origin:main()?.dataset.card?main().dataset.origin||"":""};
  if(socket?.readyState===WebSocket.OPEN)socket.send(JSON.stringify({type:"subscribe",...subscribed}));
 }
 function replace(html,live=false,forceFrames=[]){
  const doc=new DOMParser().parseFromString(html,"text/html"),next=doc.querySelector("main[data-wall]");
  if(!next)return false;
  if(live&&!forceFrames.length&&sameServerFragment(main(),next))return true;
  const oldReply=replyForm(),oldSearch=searchForm(),wasDirty=dirtyForms.has(oldReply);
  if(!live||(!patchDiscussion(main(),next,forceFrames,explicitPostAnchor)&&!patchQueue(main(),next,forceFrames))){main().replaceWith(next);rememberDiscussion(next)}
  document.title=next.dataset.title+" · Wall";refreshComposeLink();refreshQueueReturn();dirtyForms.clear();restoreDrafts(oldReply,wasDirty);
  if(live&&searchForm()&&searchForm()!==oldSearch)drafts.restoreSearch(searchForm(),route());
  pending=null;note("");return true;
 }
 function offer(event){
  pending=event;note("New activity. ");
  const button=document.createElement("button");button.type="button";button.textContent="Apply update";
  button.addEventListener("click",()=>{if(uploading()){note("Wait for the attachment upload to finish.");return}if(editor||globalCapture||parentPreview){note("Close the dialog before applying updates.");return}const discardOther=otherDirty();if(!canLeave())return;if(pending&&pending.generation===generation&&pending.path===route())replace(pending.html,!discardOther)});
  status().append(button);
 }
 async function responseError(r){const doc=new DOMParser().parseFromString(await r.text(),"text/html");return doc.querySelector("[data-wall-error]")?.textContent.trim()||"Request failed ("+r.status+")"}
 async function navigate(url,push=true,force=false,opened=true,forceFrames=[],tokenHint=undefined){
  if(uploading()){note("Wait for the attachment upload to finish.");return}
  if(!force&&dirty){note("Finish your edit before navigating.");return}
  let dest=splitCardOrigin(url,location.href,tokenHint||"");
  if(dest.card&&!dest.origin&&tokenHint===undefined)dest=splitCardOrigin(dest.url,location.href,main()?.dataset.origin||"");
  if(parentPreview)closeParentPreview();const n=++generation;pending=null;
  try{
   const r=await fetch(dest.url,{headers:fragmentHeaders(dest.origin),credentials:"same-origin"});
   if(new URL(r.url).pathname==="/login"){location.assign(new URL(r.url).pathname+new URL(r.url).search);return}
   if(!r.ok){if(force){location.assign(dest.url);return}throw Error(await responseError(r))}
   const html=await r.text();if(n!==generation||(!force&&dirty))return;
   if(!replace(html,forceFrames.length>0,forceFrames))return;
   if(push)history.pushState({wallTab:tab},"",splitCardOrigin(r.redirected?r.url:dest.url,location.href).url);
   syncOrigin();if(searchForm())drafts.restoreSearch(searchForm(),route());if(opened)openPostAnchor();else explicitPostAnchor="";subscription();if(opened)openedCard();
  }catch(e){note(e.message);subscription()}
 }

 function edited(e){
  const f=e.target.closest("main form,#global-capture-dialog form");
  if(!f||e.target.closest("#fork-dialog"))return;
  if(f.matches("form[data-search]")){drafts.saveSearch(f,route());return}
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
  const trigger=e.target.closest("a[data-fork-trigger]");
  if(trigger&&!e.ctrlKey&&!e.metaKey&&!e.shiftKey&&!e.altKey&&e.button===0){
   const dialog=forkDialog();
   if(!dialog?.showModal)return; // Follow the normal link without dialog support.
   e.preventDefault();
   if(uploading()){note("Wait for the attachment upload to finish.");return;}
   const form=dialog.querySelector("form");
   form.reset();form.elements.post_id.value=trigger.dataset.postId||"0";
   dialog.querySelector("#fork-heading").textContent=trigger.dataset.postId?"Fork comment #"+trigger.dataset.postId:"Fork card";
   dialog.querySelector("[data-fork-private]").hidden=!trigger.hasAttribute("data-private");
   const error=dialog.querySelector("[data-fork-error]");error.hidden=true;error.textContent="";
   forkTrigger=trigger;dialog.showModal();form.elements.title.focus();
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
 document.addEventListener("click",e=>{const a=e.target.closest("a[data-nav],a[data-wall-origin]");if(e.defaultPrevented||!a||(a.target&&a.target!=="_self")||e.ctrlKey||e.metaKey||e.shiftKey||e.altKey||e.button!==0)return;e.preventDefault();if(uploading()){note("Wait for the attachment upload to finish.");return}if(!canLeave())return;const menu=a.closest("details.account-menu");if(menu)menu.open=false;if(editor)closeEditor();navigate(a.href,true,true,true,[],a.dataset.wallOrigin)});
 document.addEventListener("submit",async e=>{
  const f=e.target;
  if(f.matches('form[action="/logout"]')){drafts.clearAll();dirtyForms.clear();dirty=false;return}
  if(globalCapture?.form===f&&(!preserveReply()||(otherDirty(f)&&!confirm("Discard other unsaved edits and open the new card?")))){e.preventDefault();return}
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
  if(f.matches("form[data-search]")){e.preventDefault();drafts.clearSearch(route());const u=new URL(f.action);u.search=new URLSearchParams(new FormData(f,e.submitter));navigate(u.href,true,true);return}
  const actionURL=new URL(f.action,location.href);
  const contextual=f.method.toLowerCase()==="post"&&actionURL.origin===location.origin&&/^\/cards\/[a-f0-9]{32}(?:\/.*)?$/.test(actionURL.pathname)&&Boolean(f.elements.origin?.value);
  if(!f.matches("form[data-async]")&&!contextual){dirtyForms.delete(f);dirty=dirtyForms.size>0;return;}
  if(f.matches("form[data-reply]")&&!drafts.readyReply(f)){e.preventDefault();return}
  if(f.matches("form[data-attachment-editor]")&&f.elements.attachment.files.length){
   e.preventDefault();dirty=true;dirtyForms.add(f);
   if(f.dataset.uploading==="true")return;
   try{
    if(f.matches("form[data-reply]"))drafts.saveReply(f,true);
    const url=await submitAttachmentEditor(f);
    if(f.matches("form[data-reply]")){drafts.clearReply(f);dirtyForms.delete(f)}
    if(editor&&editor.content.contains(f))closeEditor(false);
    if(globalCapture?.form===f)closeCapture(false);
    dirtyForms.delete(f);dirty=dirtyForms.size>0;navigate(url,splitCardOrigin(url,location.href).url!==location.href,true,false,f.closest("#reply")?["reply"]:[],f.elements.origin?.value||f.elements.compose_context?.value);
   }catch(e){if(globalCapture?.form===f)captureError(e.message);else if(f.matches("[data-reply]")){replyError(f,e.message)}else note(e.message)}
   return;
  }
  e.preventDefault();if(f.dataset.replySubmitting==="true")return;if(uploading()){note("Wait for the attachment upload to finish.");return}if(f.matches('form[action$="/read"]'))await readOpening;if(f.closest(".card-header,.queue-label-editor")&&(!preserveReply()||(otherDirty(f)&&!confirm("Discard other unsaved edits?"))))return;dirty=true;
  try{const reply=f.matches("[data-reply]");if(reply){f.dataset.replySubmitting="true";dirtyForms.add(f);drafts.saveReply(f,true)}
    const r=await fetch(f.getAttribute("action"),{method:"POST",body:new FormData(f,e.submitter),credentials:"same-origin",headers:reply?{"X-Wall-Reply":"1"}:{}});
    if(!r.ok)throw Error(await responseError(r));
    let dest=r.url;
    const post=actionURL.pathname.match(/\/posts\/(\d+)\/(done|kind|labels)$/);
    if(post){const u=new URL(dest,location.href);if(!u.hash)u.hash="post-"+post[1];dest=u.href}
    if(reply){
      if(r.url&&new URL(r.url).pathname==="/login")throw Error("Session expired. Your draft is retained; sign in separately before retrying.");
      if(r.status!==204||!r.headers.get("X-Wall-Reply-Location")||!r.headers.get("X-Wall-Reply-Post"))throw Error("No save receipt received. Draft retained. Check the card or retry the same submission.");
      dest=new URL(r.headers.get("X-Wall-Reply-Location"),location.href).href;drafts.clearReply(f);dirtyForms.delete(f);
    }
    const frame=f.closest("[id^=post-]")||f.closest("[data-wall-frame],#reply");if(editor&&editor.content.contains(f))closeEditor(false);if(globalCapture?.form===f)closeCapture(false);dirtyForms.delete(f);dirty=dirtyForms.size>0;navigate(dest,splitCardOrigin(dest,location.href).url!==location.href,true,false,frame?[frame.dataset.wallFrame||frame.id]:[],f.elements.origin?.value||f.elements.compose_context?.value)}catch(e){if(globalCapture?.form===f)captureError(e.message);else if(f.matches("[data-reply]")){replyError(f,e.message)}else note(e.message)}finally{delete f.dataset.replySubmitting}
 });
 function closeCardMenu(menu){
  if(editor?.details===menu){closeEditor();return}
  for(const f of menu.querySelectorAll("form")){f.reset();dirtyForms.delete(f)}
  dirty=dirtyForms.size>0;menu.open=false;menu.querySelector("summary").focus();
 }
 document.addEventListener("click",e=>{const button=e.target.closest("[data-close-card-menu]");if(button){e.preventDefault();closeCardMenu(button.closest("details.card-menu"))}});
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
   if(event.type==="heartbeat"||!subscribed||event.generation!==generation||event.path!==route()||event.path!==subscribed.path)return;
   if(event.type==="fragment_error"){note("Cannot refresh this view live. Reload when ready.");return}
   if(event.type!=="fragment"||typeof event.html!=="string")return;
   const next=new DOMParser().parseFromString(event.html,"text/html").querySelector("main[data-wall]");
   if(sameServerFragment(main(),next)){if(pending){pending=null;note("")}return;}
   if(dirty||forkOpen()||editor||globalCapture||parentPreview)offer(event);else replace(event.html,true);
  };
  ws.onclose=()=>{clearInterval(beat);clearTimeout(reconnect);reconnect=setTimeout(connect,5000)};
 }
 restoreDrafts();if(searchForm())drafts.restoreSearch(searchForm(),route());
 connect();
 if(initialHistoryOrigin&&initialHistoryOrigin!==main()?.dataset.origin){
  navigate(location.href,false,true,true,[],initialHistoryOrigin);
 }else{syncOrigin();openPostAnchor();openedCard()}

})();

import {searchFields} from "./live-search.mjs";
import {stagedReplyFiles,restoreReplyFiles} from "./attachment-editor.mjs";

// Only editable reply values. Never persist auth/CSRF, a form action, or a
// revision/event for a draft that has not actually been submitted.
const fields=["body","post_labels","post_kind","supersedes_post_ids","supersede_reason","reply_disposition","reply_navigation","reply_agent","reply_schedule_token","preference_version","due_preset","due_local","return_status","return_actor"];
const limit=524288;
function takeFields(form){
 const out={};
 for(const name of fields){const control=form.elements.namedItem(name);if(control&&typeof control.value==="string")out[name]=control.value}
 return out;
}
export function validDraft(v){
 if(!v||typeof v!=="object"||!v.fields||typeof v.fields!=="object"||Array.isArray(v.fields))return false;
 if(Object.keys(v.fields).some(k=>!fields.includes(k)||typeof v.fields[k]!=="string"||v.fields[k].length>limit))return false;
 if(v.attempt&&(!/^[a-f0-9]{32}$/.test(v.attempt.event||"")||!/^[1-9][0-9]{0,18}$/.test(v.attempt.revision||"")))return false;
 return Array.isArray(v.files)&&v.files.every(f=>typeof f.name==="string"&&f.name.length<=255&&Number.isSafeInteger(f.size)&&f.size>0);
}
export function createSessionDrafts(getMain,tab,notify){
 const memory=new Map(),persisted=new Set();
 let scope="";
 const scopeKey=()=>"wall.draftScope:"+tab;
 function storage(){try{return sessionStorage}catch{return null}}
 function clearScope(old){const s=storage();if(!old||!s)return;try{for(let i=s.length-1;i>=0;i--){const k=s.key(i);if(k?.startsWith("wall.draft:"+tab+":"+old+":"))s.removeItem(k)}}catch{}}
 function updateScope(){
  const next=getMain()?.dataset.draftScope||"";
  if(next===scope)return;
  const s=storage();try{const old=s?.getItem(scopeKey());if(old&&old!==next)clearScope(old);if(next)s?.setItem(scopeKey(),next)}catch{}
  if(scope&&scope!==next){clearScope(scope);memory.clear();persisted.clear()}
  scope=next;
 }
 const key=(kind,id)=>scope&&"wall.draft:"+tab+":"+scope+":"+kind+":"+id;
 function replyKey(form){
  updateScope();const id=getMain()?.dataset.card;
  return form?.matches("form[data-reply]")&&/^[a-f0-9]{32}$/.test(id||"")?key("reply",id):"";
 }
 function read(k){if(!k)return null;if(memory.has(k))return memory.get(k);try{const raw=storage()?.getItem(k);if(!raw)return null;const value=JSON.parse(raw);memory.set(k,value);persisted.add(k);return value}catch{return null}}
 function write(k,value){
  if(!k)return false;
  memory.set(k,value);
  try{const {staged,...serial}=value; const s=storage();if(!s)throw Error("session storage unavailable");s.setItem(k,JSON.stringify(serial));persisted.add(k)}
  catch{persisted.delete(k)}
  return true; // memory is still sufficient for SPA navigation
 }
 function remove(k){if(!k)return;memory.delete(k);persisted.delete(k);try{storage()?.removeItem(k)}catch{}}
 function display(form,message){
  const alert=form.querySelector("[data-reply-draft-status]");if(alert){alert.hidden=!message;alert.textContent=message}
  const button=form.querySelector("[data-discard-reply-draft]");if(button)button.hidden=false;
 }
 function saveReply(form,attempted=false){
  const k=replyKey(form);if(!k)return false;
  const prior=read(k),staged=stagedReplyFiles(form);
  const attempt=attempted?{event:form.elements.reply_event.value,revision:form.elements.reply_revision.value}:prior?.attempt;
  const files=staged.map(x=>({name:x.file.name,size:x.file.size}));
  // If restoring after a reload, do not silently forget the absent files.
  const missing=prior?.files?.filter(x=>!files.some(f=>f.name===x.name&&f.size===x.size))||[];
  const retained=form.dataset.replyDraftMissing==="true"?[...files,...missing]:files;
  if(form.dataset.replyDraftMissing==="true"&&!missing.length)delete form.dataset.replyDraftMissing;
  const v={fields:takeFields(form),files:retained,staged,...(attempt?{attempt}:{})};
  if(!validDraft(v))return false;
  write(k,v);return true;
 }
 function restoreReply(form){
  const k=replyKey(form),v=read(k);if(!validDraft(v))return false;
  const warnings=[];
  // An attempted reply from a previous runtime omitted this new field.
  // Preserve the original legacy route intent and mutation digest on retry.
  if(v.attempt&&v.fields.reply_disposition==="queue_agent"&&!("reply_agent" in v.fields))v.fields.reply_agent="";
  for(const [name,value] of Object.entries(v.fields)){
   const control=form.elements.namedItem(name);if(!control){if(v.attempt&&value){form.dataset.replyDraftInvalid="true";warnings.push("An original submission field is no longer available; discard this attempt only after reviewing the card.")}continue;}
   if(control.tagName==="SELECT"){
    const option=Array.from(control.options).find(o=>o.value===value);
    if(!option||(!v.attempt&&option.disabled)){if(v.attempt)form.dataset.replyDraftInvalid="true";warnings.push("Review the previous "+name.replaceAll("_"," ")+" choice; it is no longer available.");continue}
    // An attempted receipt can be retried exactly even if the current card
    // now disables its original choice. The server's receipt/CAS still decide.
    if(v.attempt&&option.disabled)option.disabled=false;
   }
   control.value=value;if(control.dataset.chipEditor)control.dispatchEvent(new Event("wall:restore-chip"));
  }
  if(v.fields.supersedes_post_ids)form.querySelector("[data-supersede-reply]")?.setAttribute("open","");
  if(v.attempt){
   form.elements.reply_event.value=v.attempt.event;
   form.elements.reply_revision.value=v.attempt.revision;
   warnings.push("Previous submission was not confirmed. Review the card; retry uses the original event and revision.");
   form.dataset.replyRestoredAttempt="true";
   const recovery=form.querySelector("[data-reply-recovery]");if(recovery)recovery.hidden=false;
  }
  const available=v.staged||[];
  if(available.length&&!restoreReplyFiles(form,available))warnings.push("The staged files could not be restored. Select them again.");
  const restored=stagedReplyFiles(form);
  const missing=v.files.filter(x=>!restored.some(f=>f.file.name===x.name&&f.file.size===x.size));
  if(missing.length){form.dataset.replyDraftMissing="true";warnings.push("Files do not survive a full reload. Select again: "+missing.map(x=>x.name).join(", ")+".")}
  if(!persisted.has(k))warnings.push("Draft is held in this tab's memory only; reloading will lose it.");
  display(form,["Unsent draft restored.",...warnings].join(" "));
  return true;
 }
 function readyReply(form){
  if(form.dataset.replyDraftInvalid==="true"){display(form,"An original submission field is unavailable. Review the card, then explicitly discard the old attempt before making a new reply.");return false}
  const v=read(replyKey(form));
  if(!v?.files?.length)return true;
  const available=stagedReplyFiles(form);
  const missing=v.files.filter(x=>!available.some(f=>f.file.name===x.name&&f.file.size===x.size));
  if(missing.length&&form.dataset.replyDraftMissing==="true"){display(form,"Select the same saved files before submitting, or discard the draft explicitly: "+missing.map(f=>f.name).join(", "));return false}
  return true;
 }
 // Only call after the server confirmed the original event has no receipt
 // and cannot commit at its old revision. Keep editable text/labels/role and
 // file identities; deliberately reset routing and post-commit navigation.
 function prepareReplyAgain(form){
  if(!saveReply(form))return false;
  const k=replyKey(form),v=read(k);if(!validDraft(v)||!v.attempt)return false;
  const values={body:v.fields.body||"",post_labels:v.fields.post_labels||"",post_kind:v.fields.post_kind||"information",supersedes_post_ids:v.fields.supersedes_post_ids||"",supersede_reason:v.fields.supersede_reason||"",reply_disposition:"unchanged",reply_navigation:"stay"};
  return write(k,{fields:values,files:v.files,staged:v.staged});
 }
 function clearReply(form,discard=false){
  remove(replyKey(form));delete form.dataset.replyDraftMissing;delete form.dataset.replyRestoredAttempt;delete form.dataset.replyAttempted;delete form.dataset.replyDraftInvalid;
  if(discard){form.reset();restoreReplyFiles(form,[]);const alert=form.querySelector("[data-reply-draft-status]");if(alert){alert.textContent="";alert.hidden=true}const button=form.querySelector("[data-discard-reply-draft]");if(button)button.hidden=true;}
 }
 // Authentication-version changes can invalidate the draft scope. Even
 // a draft saved on another card in this tab is not safe to reload blindly.
 function hasReplyDrafts(){
  updateScope();
  const prefix=scope&&"wall.draft:"+tab+":"+scope+":reply:";
  if(!prefix)return false;
  if([...memory].some(([k,v])=>k.startsWith(prefix)&&validDraft(v)))return true;
  try{const s=storage();for(let i=0;s&&i<s.length;i++){const k=s.key(i);if(k?.startsWith(prefix)&&validDraft(read(k)))return true}}catch{}
  return false;
 }
 function reloadSafe(form){const k=replyKey(form),v=read(k);return Boolean(k&&persisted.has(k)&&!v?.files?.length)}
 function searchKey(route){updateScope();return key("search",route)}
 function saveSearch(form,route){const values={};for(const name of searchFields(form)){const field=form.elements[name];if(field&&field.type!=="hidden")values[name]=field.value;}if(Object.keys(values).length)write(searchKey(route),{values});}
 function restoreSearch(form,route){const v=read(searchKey(route));if(!v)return;const values=v.values||{q:v.value};for(const name of searchFields(form)){const field=form.elements[name],value=values[name];if(field&&field.type!=="hidden"&&typeof value==="string")field.value=value;}}
 function clearSearch(route){remove(searchKey(route))}
 function clearAll(){clearScope(scope);memory.clear();persisted.clear();try{storage()?.removeItem(scopeKey())}catch{};scope=""}
 updateScope();
 return {saveReply,restoreReply,readyReply,prepareReplyAgain,clearReply,hasReplyDrafts,reloadSafe,saveSearch,restoreSearch,clearSearch,clearAll};
}

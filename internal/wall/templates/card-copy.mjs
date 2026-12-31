import {copyPostText} from "./post-blocks.mjs";

export function canonicalCardURL(path,origin){
 if(!/^\/cards\/[a-f0-9]{32}$/.test(path))return "";
 try{const u=new URL(path,origin);return ["http:","https:"].includes(u.protocol)&&u.origin===origin?u.href:""}catch{return ""}
}
function selectCardLink(doc,text,trigger){
 const dialog=doc.createElement("dialog");if(typeof dialog.showModal!=="function")return false;
 const label=doc.createElement("label"),input=doc.createElement("input"),close=doc.createElement("button");
 label.textContent="Canonical card URL (Ctrl+C or Cmd+C)";input.type="text";input.inputMode="url";input.spellcheck=false;input.readOnly=true;input.value=text;input.setAttribute("data-card-copy-fallback","");label.append(input);
 close.type="button";close.textContent="Close";dialog.setAttribute("aria-label","Copy card link");dialog.append(label,close);doc.body.append(dialog);
 close.addEventListener("click",()=>dialog.close());dialog.addEventListener("close",()=>{dialog.remove();if(trigger.isConnected)trigger.focus()},{once:true});
 dialog.showModal();input.focus();input.select();return true;
}
export function installCardCopy(doc){
 doc.documentElement.classList.add("has-card-copy");
 const attempts=new WeakMap();
 doc.addEventListener("click",async e=>{
  const button=e.target.closest?.("button[data-copy-card-link]");if(!button)return;
  const url=canonicalCardURL(button.dataset.copyCardLink,location.origin);if(!url)return;
  const status=button.parentElement.querySelector("[data-card-copy-status]"), label=button.querySelector("[data-card-copy-label]");
  const defaultLabel=button.dataset.copyDefaultLabel||"Copy link", defaultName=button.dataset.copyDefaultLabel||"Copy canonical card URL";
  const old=attempts.get(button);if(old?.timer)clearTimeout(old.timer);
  const attempt={};attempts.set(button,attempt);
  const result=await copyPostText({textContent:url},navigator.clipboard,source=>selectCardLink(doc,source.textContent,button));
  if(attempts.get(button)!==attempt)return;
  const copied=result==="Copied.",selected=result.includes("Text selected");label.textContent=copied?"Copied":selected?"Selected":defaultLabel;
  button.dataset.copyState=copied?"copied":selected?"selected":"error";
  button.setAttribute("aria-label",copied?"Copied card URL":selected?"Card URL selected":result);button.title=result;status.textContent=result;
  attempt.timer=setTimeout(()=>{if(attempts.get(button)!==attempt)return;label.textContent=defaultLabel;delete button.dataset.copyState;button.setAttribute("aria-label",defaultName);button.title="Copy canonical card URL";status.textContent="";attempts.delete(button)},60_000);
 });
}

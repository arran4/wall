// Files remain in the browser until the reply form is submitted. The same
// multipart request saves the comment and attachments atomically.
const encoder = new TextEncoder();
const state = new WeakMap();
const imageTypes = new Set(["image/png","image/jpeg","image/gif"]);
function fitName(name,max=255){
 while(encoder.encode(name).length>max)name=Array.from(name).slice(0,-1).join("");
 return name;
}
export function uniqueFileName(raw,used){
 const base=fitName(raw.replace(/[\\/\x00-\x1f\x7f-\x9f]/g,"_"))||"attachment";
 const clean=base==="."||base===".."?"attachment":base;
 const dot=clean.lastIndexOf("."),extension=dot>0?clean.slice(dot):"",stem=dot>0?clean.slice(0,dot):clean;
 let name=clean;
 for(let i=2;used.has(name);i++){
  const suffix=" ("+i+")"+fitName(extension,120);
  name=fitName(stem,255-encoder.encode(suffix).length)+suffix;
 }
 return name;
}
export function attachmentMarkdown(name,type){
 const alt=name.replace(/[\\\[\]]/g,"\\$&");
 const path=encodeURIComponent(name).replace(/[!'()*]/g,c=>"%"+c.charCodeAt(0).toString(16).toUpperCase());
 return (imageTypes.has(type)?"!":"")+"["+alt+"](attachment:"+path+")";
}
function statusOf(form){return form.querySelector("[data-attachment-status]")}
function filesOf(form){return form.elements.attachment}
function show(form){
 const list=form.querySelector("[data-staged-files]");
 list.replaceChildren();
 const staged=state.get(form)||[];
 list.hidden=staged.length===0;
 for(const item of staged){
  const li=document.createElement("li"),button=document.createElement("button");
  li.textContent=item.file.name+" · "+item.file.size.toLocaleString()+" bytes ";
  button.type="button";button.textContent="Remove";button.dataset.removeStaged=item.file.name;
  button.setAttribute("aria-label","Remove "+item.file.name);
  li.append(button);list.append(li);
 }
}
function assignFiles(form,staged){
 const transfer=new DataTransfer();
 for(const item of staged)transfer.items.add(item.file);
 filesOf(form).files=transfer.files;
 state.set(form,staged);show(form);
}
export function stagedReplyFiles(form){
 return state.get(form)||Array.from(filesOf(form)?.files||[],file=>({file,reference:attachmentMarkdown(file.name,file.type)}));
}
export function restoreReplyFiles(form,staged){
 try{assignFiles(form,staged);return true}catch{return false}
}
function tell(form,message){statusOf(form).textContent=message}
function addFiles(form,files){
 if(form.dataset.uploading==="true")return;
 const staged=state.get(form)||[],textarea=form.elements.body;
 const used=new Set(staged.map(item=>item.file.name));
 let total=staged.reduce((sum,item)=>sum+item.file.size,0);
 const next=[...staged],references=[],failures=[];
 for(const incoming of files){
  if((Number(form.dataset.maxFiles)>0&&next.length>=Number(form.dataset.maxFiles))||incoming.size<=0||incoming.size>Number(form.dataset.maxFileBytes)||(Number(form.dataset.maxTotalBytes)>0&&total+incoming.size>Number(form.dataset.maxTotalBytes))){
   failures.push(incoming.name||"Unnamed file");continue;
  }
  const name=uniqueFileName(incoming.name,used);
  const file=name===incoming.name?incoming:new File([incoming],name,{type:incoming.type,lastModified:incoming.lastModified});
  const reference=textarea?(form.hasAttribute("data-note-attachments")?attachmentMarkdown(name,file.type).replace("(attachment:","(new-attachment:"):attachmentMarkdown(name,file.type)):"",at=textarea?(textarea.selectionEnd??textarea.value.length):0;
  const inserted=[...references,reference].join("\n"),separator=textarea&&at>0&&textarea.value[at-1]!=="\n"?1:0;
  if(textarea&&textarea.value.length+inserted.length+separator+1>textarea.maxLength){failures.push(name);continue}
  used.add(name);next.push({file,reference});if(!(form.dataset.replyDraftMissing==="true"&&textarea?.value.includes(reference)))references.push(reference);total+=file.size;
 }
 assignFiles(form,next);
 if(textarea&&references.length){
  const at=textarea.selectionEnd??textarea.value.length;
  textarea.setRangeText((at>0&&textarea.value[at-1]!=="\n"?"\n":"")+references.join("\n")+"\n",at,at,"end");
  textarea.dispatchEvent(new Event("input",{bubbles:true}));textarea.focus();
 }else{filesOf(form).dispatchEvent(new Event("input",{bubbles:true}));}
 tell(form,(next.length?next.length+" file(s) staged, not uploaded. ":"")+(failures.length?"Not staged (limit, empty file or message length): "+failures.join(", "):""));
}
export function installAttachmentEditor(root=document){
 if(typeof DataTransfer!=="function"||typeof File!=="function")return;
 const find=target=>target.closest?.("form[data-attachment-editor]");
 const dropTarget=(form,target)=>target===form.elements.body||form.hasAttribute("data-evidence-upload")&&target.closest?.("[data-evidence-drop]");
 root.addEventListener("reset",event=>{
  const form=event.target;
  if(!form.matches?.("form[data-note-attachments]"))return;
  const batch=batches.get(form);
  if(batch)void discardBatch(form,batch);
  state.delete(form);
  queueMicrotask(()=>{if(form.isConnected){show(form);tell(form,"");}});
 });
 root.addEventListener("paste",event=>{
  const form=find(event.target),files=Array.from(event.clipboardData?.files||[]);
  if(!form||!dropTarget(form,event.target)||!files.length)return;
  event.preventDefault();addFiles(form,files);
 });
 root.addEventListener("dragover",event=>{
  const form=find(event.target);
  if(form&&dropTarget(form,event.target)&&Array.from(event.dataTransfer?.types||[]).includes("Files"))event.preventDefault();
 });
 root.addEventListener("drop",event=>{
  const form=find(event.target),files=Array.from(event.dataTransfer?.files||[]);
  if(!form||!dropTarget(form,event.target)||!files.length)return;
  event.preventDefault();addFiles(form,files);
 });
 root.addEventListener("change",event=>{
  const form=find(event.target);
  if(form&&event.target===filesOf(form))addFiles(form,Array.from(event.target.files));
 });
 root.addEventListener("click",event=>{
  const cancel=event.target.closest?.("[data-cancel-upload]"),cancelForm=cancel&&find(cancel);
  if(cancelForm&&cancelForm.dataset.uploading!=="true"){
   const batch=batches.get(cancelForm);
   if(batch&&!batch.finalAttempted){event.preventDefault();discardBatch(cancelForm,batch).then(()=>{cancel.hidden=true;tell(cancelForm,"Upload cancelled; draft and selected files retained.")});}
   return;
  }
  const b=event.target.closest?.("[data-remove-staged]"),form=b&&find(b);
  if(!form||form.dataset.uploading==="true")return;
  const staged=state.get(form)||[],item=staged.find(item=>item.file.name===b.dataset.removeStaged);
  if(!item)return;
  const textarea=form.elements.body,at=textarea?textarea.value.indexOf(item.reference):-1;
  if(at>=0)textarea.setRangeText("",at,at+item.reference.length,"end");
  assignFiles(form,staged.filter(v=>v!==item));
  if(textarea){textarea.dispatchEvent(new Event("input",{bubbles:true}));textarea.focus();}else{filesOf(form).dispatchEvent(new Event("input",{bubbles:true}));}
  tell(form,"Removed "+item.file.name+". Remaining files are still staged.");
 });
}
function submitDirectAttachmentEditor(form){
 const progress=form.querySelector("[data-attachment-progress]"),data=new FormData(form);
 const controls=Array.from(form.elements).filter(v=>v.matches("button,input,textarea,select")&&!v.disabled);
 form.dataset.uploading="true";controls.forEach(v=>v.disabled=true);
 progress.hidden=false;progress.removeAttribute("value");tell(form,"Uploading attachments...");
 return new Promise((resolve,reject)=>{
  const xhr=new XMLHttpRequest();let settled=false;
  xhr.open("POST",form.action);
  const reply=form.hasAttribute("data-reply");if(reply)xhr.setRequestHeader("X-Wall-Reply","1");
  xhr.upload.onprogress=event=>{
   if(event.lengthComputable){
    progress.value=Math.round(event.loaded/event.total*100);tell(form,"Uploading attachments: "+progress.value+"%.");
   }
  };
  xhr.upload.onload=()=>{progress.removeAttribute("value");tell(form,form.hasAttribute("data-note-attachments")?"Upload sent; saving long description and attachments...":form.hasAttribute("data-evidence-upload")?"Upload sent; saving evidence...":"Upload sent; saving comment and files...")};
  function finish(message,success=false){
   if(settled)return;settled=true;
   controls.forEach(v=>v.disabled=false);delete form.dataset.uploading;progress.hidden=true;tell(form,message);
   if(success)resolve(reply?new URL(xhr.getResponseHeader("X-Wall-Reply-Location"),form.action).href:xhr.responseURL);else reject(Error(message));
  }
  xhr.onload=()=>{
   if(xhr.status>=200&&xhr.status<300){
    if(new URL(xhr.responseURL).pathname==="/login"){finish("Session expired. Your staged draft is retained; sign in before retrying.");return}
    if(reply&&(xhr.status!==204||!xhr.getResponseHeader("X-Wall-Reply-Location")||!xhr.getResponseHeader("X-Wall-Reply-Post"))){finish("No save receipt received. Draft and files retained; check the thread or retry the same submission.");return}
    finish(form.hasAttribute("data-note-attachments")?"Long description and attachments saved.":form.hasAttribute("data-evidence-upload")?"Evidence saved.":"Comment and attachments saved.",true);return;
   }
   const doc=new DOMParser().parseFromString(xhr.responseText,"text/html");
   finish((doc.querySelector("[data-wall-error]")?.textContent.trim()||"Upload failed ("+xhr.status+").")+" Draft and files retained.");
  };
  xhr.onerror=()=>finish("Connection interrupted. Check the thread before retrying; draft and files retained.");
  xhr.onabort=()=>finish("Upload interrupted. Check the thread before retrying; draft and files retained.");
  try{xhr.send(data)}catch{finish("Upload could not start. Draft and files retained.")}
 });
}

// Small submissions retain the normal multipart path, while larger ones
// reserve and transfer bounded chunks before publishing the same form.
const batches=new WeakMap();
const chunkSize=1<<20;
function stagedRequest(form,path,body,headers={},signal){
 return fetch("/attachment-staging/"+path,{method:"POST",credentials:"same-origin",body,signal,headers:{"X-Wall-CSRF":form.elements.csrf.value,...headers}}).then(async response=>{
  if(!response.ok)throw Error((await response.text()).trim()||"Upload failed ("+response.status+")");
  return response.json();
 });
}
async function discardBatch(form,batch){
 for(const item of batch.items){
  if(item.id)try{await stagedRequest(form,item.id+"/abort")}catch{/* expired reservations are pruned */}
 }
 batches.delete(form);
}
async function submitStagedAttachmentEditor(form,files){
 if(!globalThis.crypto?.subtle||typeof crypto.randomUUID!=="function")throw Error("Resumable uploads require HTTPS or localhost.");
 let batch=batches.get(form);
 if(batch&&(!batch.items.every((v,i)=>v.file===files[i])||batch.items.length!==files.length)){
  if(batch.finalAttempted)throw Error("A prior save may have succeeded. Retry the same files or check the card before changing the batch.");
  await discardBatch(form,batch);batch=null;
 }
 if(!batch){
  batch={event:crypto.randomUUID(),items:files.map(file=>({file,event:crypto.randomUUID(),id:"",received:0})),finalAttempted:false};
  batches.set(form,batch);
 }
 const data=new FormData(form);
 data.delete("attachment");
 const reply=form.hasAttribute("data-reply");
 const cardID=new URL(form.action).pathname.match(/^\/cards\/([^/]+)\/(?:posts|evidence|reference)$/)?.[1]||"";
 const progress=form.querySelector("[data-attachment-progress]"),cancel=form.querySelector("[data-cancel-upload]");
 const controls=Array.from(form.elements).filter(v=>v.matches("button,input,textarea,select")&&!v.disabled&&v!==cancel);
 form.dataset.uploading="true";controls.forEach(v=>v.disabled=true);progress.hidden=false;
 const controller=new AbortController();
 let cancelled=false;
 const onCancel=()=>{cancelled=true;controller.abort()};
 if(cancel){cancel.hidden=batch.finalAttempted;cancel.addEventListener("click",onCancel);}
 try{
  if(!batch.finalAttempted){
   const total=files.reduce((n,f)=>n+f.size,0);let sent=0;
   for(const item of batch.items){
    const v=await stagedRequest(form,"begin",JSON.stringify({card_id:cardID,event_id:item.event,name:item.file.name,size_bytes:item.file.size,sha256:""}),{"Content-Type":"application/json"},controller.signal);
    item.id=v.upload_id;item.received=v.received_bytes;
    if(item.received<0||item.received>item.file.size)throw Error("Invalid upload receipt");
    while(item.received<item.file.size){
     const chunk=await item.file.slice(item.received,item.received+chunkSize).arrayBuffer();
     const digest=Array.from(new Uint8Array(await crypto.subtle.digest("SHA-256",chunk)),x=>x.toString(16).padStart(2,"0")).join("");
     const receipt=await stagedRequest(form,item.id+"/chunk?offset="+item.received,chunk,{"Content-Type":"application/octet-stream","X-Wall-Chunk-SHA256":digest},controller.signal);
     if(receipt.received_bytes!==item.received+chunk.byteLength)throw Error("Unexpected staged upload offset");
     item.received=receipt.received_bytes;progress.value=Math.round((sent+item.received)/total*100);tell(form,"Uploading attachments: "+progress.value+"%.");
    }
    sent+=item.file.size;
   }
  }
  if(cancel)cancel.hidden=true;
  batch.finalAttempted=true;progress.removeAttribute("value");tell(form,"Saving staged attachments...");
  for(const item of batch.items)data.append("upload_id",item.id);
  if(!cardID)data.append("capture_event",batch.event);
  const values=new URLSearchParams();
  for(const [k,v] of data)if(typeof v==="string")values.append(k,v);
  const response=await fetch(form.action,{method:"POST",body:values,credentials:"same-origin",headers:reply?{"X-Wall-Reply":"1","X-Wall-Staged":"1"}:{"X-Wall-Staged":"1"}});
  const location=response.headers.get(reply?"X-Wall-Reply-Location":"X-Wall-Staged-Location");
  if(response.status!==204||!location||(reply&&!response.headers.get("X-Wall-Reply-Post"))){
   const doc=new DOMParser().parseFromString(await response.text(),"text/html");
   throw Error(doc.querySelector("[data-wall-error]")?.textContent.trim()||"No save receipt received. Retry the same submission.");
  }
  batches.delete(form);tell(form,"Saved.");
  return new URL(location,form.action).href;
 }catch(e){
  if(cancelled&&!batch.finalAttempted){await discardBatch(form,batch);throw Error("Upload cancelled; draft and selected files retained.")}
  throw Error(e.message+" Draft and selected files retained; retry to resume.");
 }finally{
  if(cancel){cancel.hidden=!batches.has(form)||batch.finalAttempted;cancel.removeEventListener("click",onCancel);}
  controls.forEach(v=>v.disabled=false);delete form.dataset.uploading;progress.hidden=true;
 }
}
export function submitAttachmentEditor(form){
 const files=Array.from(filesOf(form).files);
 const bytes=files.reduce((n,f)=>n+f.size,0);
 const direct=Number(form.dataset.directTransferBytes)||768*2**20;
 if(batches.has(form)||bytes>Math.min(direct,32*2**20)||files.length>500)return submitStagedAttachmentEditor(form,files);
 return submitDirectAttachmentEditor(form);
}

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
  if(next.length>=Number(form.dataset.maxFiles)||incoming.size<=0||incoming.size>Number(form.dataset.maxFileBytes)||total+incoming.size>Number(form.dataset.maxTotalBytes)){
   failures.push(incoming.name||"Unnamed file");continue;
  }
  const name=uniqueFileName(incoming.name,used);
  const file=name===incoming.name?incoming:new File([incoming],name,{type:incoming.type,lastModified:incoming.lastModified});
  const reference=textarea?attachmentMarkdown(name,file.type):"",at=textarea?(textarea.selectionEnd??textarea.value.length):0;
  const inserted=[...references,reference].join("\n"),separator=textarea&&at>0&&textarea.value[at-1]!=="\n"?1:0;
  if(textarea&&textarea.value.length+inserted.length+separator+1>textarea.maxLength){failures.push(name);continue}
  used.add(name);next.push({file,reference});if(!(form.dataset.replyDraftMissing==="true"&&textarea?.value.includes(reference)))references.push(reference);total+=file.size;
 }
 assignFiles(form,next);
 if(textarea&&references.length){
  const at=textarea.selectionEnd??textarea.value.length;
  textarea.setRangeText((at>0&&textarea.value[at-1]!=="\n"?"\n":"")+references.join("\n")+"\n",at,at,"end");
  textarea.dispatchEvent(new Event("input",{bubbles:true}));textarea.focus();
 }else if(!textarea){filesOf(form).dispatchEvent(new Event("input",{bubbles:true}));}
 tell(form,(next.length?next.length+" file(s) staged, not uploaded. ":"")+(failures.length?"Not staged (limit, empty file or message length): "+failures.join(", "):""));
}
export function installAttachmentEditor(root=document){
 if(typeof DataTransfer!=="function"||typeof File!=="function")return;
 const find=target=>target.closest?.("form[data-attachment-editor]");
 const dropTarget=(form,target)=>target===form.elements.body||form.hasAttribute("data-evidence-upload")&&target.closest?.("[data-evidence-drop]");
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
export function submitAttachmentEditor(form){
 const progress=form.querySelector("[data-attachment-progress]"),data=new FormData(form);
 const controls=Array.from(form.querySelectorAll("button,input,textarea,select")).filter(v=>!v.disabled);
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
  xhr.upload.onload=()=>{progress.removeAttribute("value");tell(form,form.hasAttribute("data-evidence-upload")?"Upload sent; saving evidence...":"Upload sent; saving comment and files...")};
  function finish(message,success=false){
   if(settled)return;settled=true;
   controls.forEach(v=>v.disabled=false);delete form.dataset.uploading;progress.hidden=true;tell(form,message);
   if(success)resolve(reply?new URL(xhr.getResponseHeader("X-Wall-Reply-Location"),form.action).href:xhr.responseURL);else reject(Error(message));
  }
  xhr.onload=()=>{
   if(xhr.status>=200&&xhr.status<300){
    if(new URL(xhr.responseURL).pathname==="/login"){finish("Session expired. Your staged draft is retained; sign in before retrying.");return}
    if(reply&&(xhr.status!==204||!xhr.getResponseHeader("X-Wall-Reply-Location")||!xhr.getResponseHeader("X-Wall-Reply-Post"))){finish("No save receipt received. Draft and files retained; check the thread or retry the same submission.");return}
    finish(form.hasAttribute("data-evidence-upload")?"Evidence saved.":"Comment and attachments saved.",true);return;
   }
   const doc=new DOMParser().parseFromString(xhr.responseText,"text/html");
   finish((doc.querySelector("[data-wall-error]")?.textContent.trim()||"Upload failed ("+xhr.status+").")+" Draft and files retained.");
  };
  xhr.onerror=()=>finish("Connection interrupted. Check the thread before retrying; draft and files retained.");
  xhr.onabort=()=>finish("Upload interrupted. Check the thread before retrying; draft and files retained.");
  try{xhr.send(data)}catch{finish("Upload could not start. Draft and files retained.")}
 });
}

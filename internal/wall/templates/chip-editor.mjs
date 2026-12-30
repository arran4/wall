// The native comma-separated control remains the submitted field and the
// no-script fallback. Suggestions are never grants until the enclosing form
// is explicitly submitted.
export function parseChips(value){
 return [...new Set(value.split(",").map(s=>s.trim()).filter(Boolean))];
}
export function joinChips(chips,pending=""){
 return parseChips([...chips,pending].join(",")).join(", ");
}
// Match the bounded category palette used by server-rendered card pills.
export function chipCategory(value){
 const colon=value.indexOf(":");
 if(colon<1)return "";
 const prefix=value.slice(0,colon).toLowerCase();
 const known=["project","agent","outcome","priority","kind","source"].indexOf(prefix);
 if(known>=0)return "category-"+known;
 let hash=2166136261;
 for(const byte of new TextEncoder().encode(prefix))hash=Math.imul(hash^byte,16777619)>>>0;
 return "category-"+(hash%6);
}
let sequence=0;
function enhance(source){
 if(source.dataset.chipEnhanced)return;
 const label=source.closest("label");
 if(!label)return;
 source.dataset.chipEnhanced="true";
 const kind=source.dataset.chipEditor,wrap=document.createElement("div"),list=document.createElement("div");
 // Capture has a local draft header. Move the same editable chip list
 // there instead of maintaining a second copy of the submitted values.
 const captureList=source.dataset.captureChipList&&source.form?.querySelector('[data-capture-chips="'+kind+'"]');
 wrap.className="chip-editor";list.className="chip-list";
 const input=document.createElement("input"),add=document.createElement("button");
 input.type="text";input.id="chip-input-"+(++sequence);input.placeholder=source.placeholder||"Add exact tag";
 input.setAttribute("autocomplete","off");
 if(source.list)input.setAttribute("list",source.list.id);
 label.htmlFor=input.id;source.hidden=true;
 add.type="button";add.textContent="Add";add.setAttribute("aria-label",kind==="access"?"Add access tag":"Add workflow label");
 let chips=parseChips(source.value);
 function publish(){
  source.value=joinChips(chips,input.value);
  source.dispatchEvent(new Event("input",{bubbles:true}));
 }
 function render(){
  list.replaceChildren();
  for(const value of chips){
   const button=document.createElement("button");
   button.type="button";button.className="pill "+(kind==="access"?"access-pill":"workflow-pill")+" "+chipCategory(value);
   const name=document.createElement("span"),cross=document.createElement("span");
   name.textContent=value;cross.textContent=" ×";cross.setAttribute("aria-hidden","true");
   button.append(name,cross);button.setAttribute("aria-label","Remove "+value);
   button.addEventListener("click",()=>{chips=chips.filter(c=>c!==value);render();publish();if(captureList){const menu=source.closest("details");if(menu)menu.open=true}input.focus()});
   list.append(button);
  }
 }
 function commit(){
  chips=parseChips(joinChips(chips,input.value));input.value="";render();publish();
 }
 input.addEventListener("input",publish);
 input.addEventListener("keydown",event=>{
  if(event.isComposing)return;
  if(event.key==="Enter"||event.key===","){
   event.preventDefault();commit();
  }
 });
 input.addEventListener("change",()=>{if(input.value.includes(","))commit()});
 add.addEventListener("click",()=>{commit();input.focus()});
 source.addEventListener("wall:restore-chip",()=>{chips=parseChips(source.value);input.value="";render()});
 source.form?.addEventListener("reset",()=>queueMicrotask(()=>{
  chips=parseChips(source.value);input.value="";render();
 }));
 const entry=document.createElement("div");entry.className="chip-entry";entry.append(input,add);
 if(captureList){captureList.append(list);wrap.append(entry)}else wrap.append(list,entry);
 label.after(wrap);render();
}
export function installChipEditor(root=document){
 const scan=()=>root.querySelectorAll("input[data-chip-editor]").forEach(enhance);
 scan();
 const observer=new MutationObserver(scan);
 observer.observe(root.documentElement||root,{childList:true,subtree:true});
}

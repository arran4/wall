// Selection is local, never a mutating form draft. Capture the original
// signed per-row watermark, even if WSS updates that row while selected.
export function installBulkRead(doc){
 let page=null,mode=false,expanded=false,busy=false,anchor="",selected=new Map();
 const main=()=>doc.querySelector("main[data-wall]");
 const controls=()=>main()?.querySelector("[data-bulk-controls]");
 const rows=()=>[...(main()?.querySelectorAll("tr[data-bulk-token][data-bulk-id]")||[])];
 const text=(node,value)=>{if(node&&node.textContent!==value)node.textContent=value};
 const status=value=>text(controls()?.querySelector("[data-bulk-status]"),value);
 function toggleRow(row,checked){
  const id=row.dataset.bulkId;
  if(checked){if(!selected.has(id))selected.set(id,row.dataset.bulkToken)}
  else selected.delete(id);
 }
 function sync(){
  const current=main();
  if(current!==page){page=current;mode=false;expanded=false;anchor="";selected.clear();busy=false}
  const bar=controls();if(!bar)return;
  const currentRows=rows(),visible=new Set(currentRows.map(row=>row.dataset.bulkId));
  let removed=0;for(const id of selected.keys())if(!visible.has(id)){selected.delete(id);removed++}
  if(removed&&!busy)status(removed+" selection(s) left this page.");
  if(anchor&&!visible.has(anchor))anchor="";
  bar.hidden=!currentRows.length&&!mode&&!bar.querySelector("[data-bulk-status]").textContent;
  const toggle=bar.querySelector("[data-bulk-toggle]");toggle.hidden=!currentRows.length&&!mode;toggle.disabled=busy;toggle.setAttribute("aria-pressed",String(mode));
  toggle.setAttribute("aria-expanded",String(mode&&expanded));
  bar.querySelector("[data-bulk-label]").hidden=mode;
  bar.querySelector("[data-bulk-count]").hidden=!mode;
  bar.querySelector("[data-bulk-actions]").hidden=!mode||!expanded;
  bar.querySelector("[data-bulk-cancel]").disabled=busy;
  bar.querySelector("[data-bulk-page]").disabled=busy||!currentRows.length;
  text(bar.querySelector("[data-bulk-count]"),selected.size+" selected");
  for(const button of bar.querySelectorAll("[data-bulk-apply]"))button.disabled=busy||!selected.size;
  for(const row of currentRows){
   const label=row.querySelector("[data-bulk-choice]"),box=row.querySelector("[data-bulk-check]");
   label.hidden=!mode;box.checked=selected.has(row.dataset.bulkId);box.disabled=busy;
  }
 }
 doc.addEventListener("click",async event=>{
  const button=event.target.closest?.("[data-bulk-toggle],[data-bulk-page],[data-bulk-check],[data-bulk-apply],[data-bulk-cancel]");
  if(!controls()||busy)return;
  if(!button){if(expanded&&!controls().contains(event.target)){expanded=false;sync()}return}
  if(button.hasAttribute("data-bulk-toggle")){
   if(!mode){mode=true;expanded=true;selected.clear();anchor="";status("")}
   else expanded=!expanded;
   sync();return
  }
  if(button.hasAttribute("data-bulk-cancel")){cancel();return}
  if(!mode)return;
  if(button.hasAttribute("data-bulk-page")){for(const row of rows())toggleRow(row,true);sync();return}
  if(button.hasAttribute("data-bulk-check")){
   const row=button.closest("tr[data-bulk-id]"),current=rows();
   if(event.shiftKey&&anchor){
    const a=current.findIndex(r=>r.dataset.bulkId===anchor),b=current.indexOf(row);
    if(a>=0&&b>=0){for(const item of current.slice(Math.min(a,b),Math.max(a,b)+1))toggleRow(item,button.checked)}
    else toggleRow(row,button.checked);
   }else toggleRow(row,button.checked);
   anchor=row.dataset.bulkId;sync();return;
  }
  const snapshot=page,bar=controls(),action=button.dataset.bulkApply;
  if(!selected.size)return;
  const body=new URLSearchParams({csrf:bar.dataset.csrf,read_action:action});
  for(const token of selected.values())body.append("selection",token);
  busy=true;status("Updating selected cards…");sync();
  try{
   const response=await fetch("/queue/read-batch",{method:"POST",body,credentials:"same-origin"});const result=await response.json().catch(()=>null);
   if(!response.ok||!result)throw Error(result?.error||"Could not update selection. Reload and retry.");
   if(main()!==snapshot)return;
   selected.clear();anchor="";mode=false;expanded=false;
   status("Updated "+result.Processed+" card(s). "+(result.StillUnread?result.StillUnread+" still unread. ":"")+(result.StillAttention?result.StillAttention+" still have directed notices.":""));
  }catch(error){if(main()===snapshot)status(error.message)}
  finally{if(main()===snapshot){busy=false;sync()}}
 });
 function cancel(){mode=false;expanded=false;selected.clear();anchor="";status("");sync();controls()?.querySelector("[data-bulk-toggle]").focus()}
 doc.addEventListener("keydown",event=>{
  if(event.key==="Escape"&&mode&&!busy&&!event.target.closest?.("dialog[open]")){
   event.preventDefault();cancel();
  }
 });
 const observer=new MutationObserver(sync);
 observer.observe(doc.body,{childList:true,subtree:true});
 sync();
}

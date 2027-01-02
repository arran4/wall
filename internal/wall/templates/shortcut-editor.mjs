import {isCurrentSearch,searchQuery} from "./live-search.mjs";
// Both queue and settings use the exact server composer. The basic text
// operand remains usable with a non-JS GET, including explicit UTC timestamps.
const noOperand=new Set(["read","unread","new","deferred","assigned","triagepending","claimable","working"]);
const dateOperand=new Set(["updated.before","updated.after","created.before","created.after","unread.before","unread.after"]);
const lists={tag:"formula-access-tags",label:"formula-workflow-labels","post.label":"formula-comment-labels","link.type":"formula-link-types"};
const hints={tag:"Choose an existing access tag, or enter its exact name.",label:"Choose an existing workflow label.", "post.label":"Choose an existing comment label.", "post.labels":"Expression over labels on one comment.", "link.host":"Host only, for example github.com.", "link.path":"Exact URL path beginning with /.", "link.type":"Primary, resource, or a named relationship type.",text:"Literal text (quotes are escaped for you).",word:"One complete word with supported regular English plurals: cat matches cats, not catfish.",exactword:"Exact complete token: cat matches CAT, not cats or catfish."};
function setupOperands(doc,fields){
 const field=fields.querySelector("[data-formula-field]").value,
 input=fields.querySelector("[data-formula-value]"),select=fields.querySelector("[data-query-select]"),
 day=fields.querySelector("[data-query-day]"),clock=fields.querySelector("[data-query-time]");
 const choices=doc.querySelector('template[data-query-options="'+field+'"]'),date=dateOperand.has(field),none=noOperand.has(field);
 fields.querySelector("[data-query-value-label]").hidden=!!choices||date||none;
 fields.querySelector("[data-query-select-label]").hidden=!choices;
 fields.querySelector("[data-query-date]").hidden=!date;
 input.disabled=!!choices||date||none;select.disabled=!choices;day.disabled=clock.disabled=!date;
 if(choices){select.replaceChildren(choices.content.cloneNode(true));select.required=false}else select.required=false;
 if(lists[field])input.setAttribute("list",lists[field]);else input.removeAttribute("list");
 input.placeholder=hints[field]||"Exact value";
 fields.querySelector("[data-formula-help]").textContent=none?"No value required.":date?"Before and after use strict boundaries. Local time is converted to UTC.":hints[field]||"Choose the matching value.";
}
function operand(form){
 const fields=form.querySelector("[data-query-fields]"),field=fields.querySelector("[data-formula-field]").value,select=fields.querySelector("[data-query-select]");
 if(noOperand.has(field))return "";
 if(dateOperand.has(field)){const day=fields.querySelector("[data-query-day]").value,time=fields.querySelector("[data-query-time]").value;return day+(time?"T"+time:"")}
 if(!select.disabled)return select.value;
 return fields.querySelector("[data-formula-value]").value;
}
// A saved row is refreshed in place. Unrelated forms keep their live nodes,
// unsaved formulas, focus and original optimistic revision.
function changed(form) {
 return [...form.querySelectorAll('input:not([type=hidden]),textarea')].some(el=>el.value!==el.defaultValue);
}
function status(form,message) {const node=form.querySelector('[data-shortcut-status]');if(node)node.textContent=message}
function context(doc){return doc.querySelector('#shortcut-group-context')?.value||''}
async function payload(response){
 if(!response.ok){let message='The filter could not be saved or previewed.';try{const json=await response.clone().json();message=json.error||message}catch{if(response.status===409)message='This filter changed. Your draft is retained; reload and review.';else if(response.status===400)message='Invalid formula or shortcut. Check its name, position and expression.'}throw Error(message)}
 return response.json()
}
function refreshRows(doc,html,acted,saved,replaceAll=false){
 const parsed=new DOMParser().parseFromString(html,'text/html'),incoming=parsed.querySelector('#shortcut-editor'),editor=doc.querySelector('#shortcut-editor');
 if(!incoming||!editor)throw Error('Could not refresh filters. Reload before editing again.');
 const current=editor.querySelector('#shortcut-rows'),fresh=incoming.querySelector('#shortcut-rows');
 const old=new Map([...current.children].map(form=>[form.dataset.shortcutRow,form])),desired=[],consumed=new Set();
 const oldNew=[...old.values()].find(f=>f.dataset.shortcutNew);
 for(const next of fresh.children){
  const id=next.dataset.shortcutRow;
  let prior=replaceAll?null:old.get(id);
  if(!replaceAll&&next.dataset.shortcutNew&&oldNew&&oldNew!==acted)prior=oldNew;
  if(prior&&prior!==acted&&(prior.dataset.shortcutNew||changed(prior)||prior.elements.revision.value===next.elements.revision.value)){
   const p=prior.elements.position;
   // Only update positions not independently edited. A stale edited
   // position must keep its original guard and conflict rather than move.
   if(p.value===p.defaultValue){
    p.value=p.defaultValue=next.elements.position.value;
    prior.elements.original_position.value=next.elements.original_position.value;
   }
   desired.push(prior);consumed.add(prior);
  }else{
   desired.push(next);
   if(prior){consumed.add(prior);saved(prior)}
   if(acted?.dataset.shortcutRow===id){status(next,'Saved.');next.querySelector('button[name=operation]')?.focus()}
  }
 }
 // Retain remotely removed dirty rows as explicit conflicting drafts.
 for(const prior of old.values())if(!replaceAll&&!consumed.has(prior)&&prior!==acted&&changed(prior)){
  status(prior,'This shortcut was removed elsewhere. Your draft is retained; copy it before reloading.');desired.push(prior);
 }
 if(acted)saved(acted);
 const keep=new Set(desired);for(const form of [...current.children])if(!keep.has(form)){saved(form);form.remove()}
 desired.forEach((form,i)=>{if(current.children[i]!==form)current.insertBefore(form,current.children[i]||null)});
 editor.dataset.snapshot=incoming.dataset.snapshot;
 if(acted){const currentSaved=[...current.children].find(f=>f.dataset.shortcutRow===acted.dataset.shortcutRow);currentSaved?.querySelector("button[name=operation]")?.focus()}
}
export function installShortcutEditor(doc,saved=()=>{}){
 let busy=false,trigger=null,previewGeneration=0,loadPlan=null,loadForm=null;
 const endpoint=(editor,op)=>editor.dataset.settingsPath+'/'+op;
 // Settings drafts are independent. A scoped read-only preview stays in the
 // edited row; it never calls Save and never affects another row or group.
 const inlineRequests=new WeakMap();let inlineGeneration=0;
 function inlinePreview(form,immediate=false){
  const prior=inlineRequests.get(form);if(prior){clearTimeout(prior.timer);prior.controller.abort()}
  const panel=form.querySelector("[data-shortcut-live-preview]"),message=panel.querySelector("[data-inline-preview-message]"),list=panel.querySelector("[data-inline-preview-cards]"),editor=doc.querySelector("#shortcut-editor"),scope=context(doc);
  panel.hidden=false;
  if(doc.querySelector("#shortcut-group-context")&&!scope){list.replaceChildren();message.textContent="Choose a group to preview matches.";return}
  const request={form,query:searchQuery(form),generation:++inlineGeneration,from:scope,controller:new AbortController()};
  inlineRequests.set(form,request);message.textContent="Checking formula…";
  const current=()=>isCurrentSearch(inlineRequests.get(form),request,request.generation,context(doc));
  const run=async()=>{
   if(!current())return;
   const body=new URLSearchParams({csrf:form.elements.csrf.value,query:form.elements.query.value,group:scope});
   try{
    const response=await fetch(endpoint(editor,"preview"),{method:"POST",body,credentials:"same-origin",signal:request.controller.signal});
    if(response.redirected)throw Error("Sign in again to preview.");
    const result=await payload(response);if(!current())return;
    message.textContent=result.Count+" matching cards"+(result.Count>result.Cards.length?" (showing first "+result.Cards.length+")":"")+". Unsaved preview.";
    list.replaceChildren();for(const card of result.Cards){const row=doc.createElement("li");row.textContent=card.Title+" · "+card.Status;list.append(row)}
   }catch(error){if(current())message.textContent=error.message+" Previous valid preview retained."}
  };
  if(immediate)run();else request.timer=setTimeout(run,250);
 }
 doc.addEventListener("input",event=>{
  const form=event.target.closest?.("form[data-shortcut-row]");
  if(form&&event.target===form.elements.query&&!event.isComposing)inlinePreview(form);
  else if(form&&event.target===form.elements.query){const prior=inlineRequests.get(form);if(prior){clearTimeout(prior.timer);prior.controller.abort();}}
 });
 doc.addEventListener("change",event=>{
  if(event.target.id!=="shortcut-group-context")return;
  for(const form of doc.querySelectorAll("form[data-shortcut-row]"))if(!form.querySelector("[data-shortcut-live-preview]").hidden)inlinePreview(form);
 });

 doc.addEventListener("change",event=>{
  const field=event.target.closest?.("[data-formula-field]");if(!field)return;
  const fields=field.closest("[data-query-fields]");fields.querySelector("[data-formula-value]").value="";setupOperands(doc,fields);
 },true);
 const inspections=new WeakMap();
 const queueForm=node=>node.closest?.("form[data-query-compose]");
 function visualButton(text,op,path,label){
  const b=doc.createElement("button");b.type="button";b.textContent=text;b.dataset.queryComposeOp=op;
  if(path!==undefined)b.dataset.queryNodePath=path;
  if(label)b.setAttribute("aria-label",label);
  return b;
 }
 function renderVisual(form,result,priorSort){
  const tray=form.querySelector("[data-query-tree]"),field=form.querySelector("[data-formula-sort]"),direction=form.querySelector("[data-formula-direction]");
  const summary=form.querySelector("[data-query-summary]"),order=form.querySelector("[data-query-order]");
  const names=new Map([...form.elements.field.options].map(o=>[o.value,o.textContent]));
  function nodeView(node,path=[]){
   const group=["AND","OR","NOT"].includes(node.op);
   const wrap=doc.createElement("div");wrap.className=group?"query-visual-group query-"+node.op.toLowerCase():"query-visual-leaf";
   const head=doc.createElement("span"),label=doc.createElement("span");
   head.className="query-node-head";label.className="pill";label.textContent=group?node.op:(names.get(node.op)||node.op)+(node.value?": "+node.value:"");
   head.append(label,visualButton("¬","negate",path.join("."),"Negate "+label.textContent),visualButton("×","remove",path.join("."),"Remove "+label.textContent));wrap.append(head);
   if(group){const children=doc.createElement("div");children.className="query-node-children";for(const [i,child] of node.children.entries())children.append(nodeView(child,[...path,i]));wrap.append(children)}
   return wrap;
  }
  tray.replaceChildren();if(result.tree)tray.append(nodeView(result.tree));else tray.textContent="No conditions.";
  const count=n=>!n?0:n.children?.length?n.children.reduce((v,c)=>v+count(c),0):1;
  summary.textContent=count(result.tree)?"("+count(result.tree)+")":"";
  if(field.value===priorSort[0]&&direction.value===priorSort[1]){
   field.value=result.sort_field||"updated";direction.value=result.sort_direction||"desc";
  }
  order.textContent=result.sort_field?"· "+([...field.options].find(o=>o.value===result.sort_field)?.textContent||result.sort_field)+" "+(result.sort_direction==="asc"?"↑":"↓"):"· default";
 }
 async function inspectQueue(form){
  if(!form.querySelector(".queue-query-picker")?.open)return;
  const query=form.elements.q,initial=query.value,status=form.querySelector("[data-query-inspect-status]"),tree=form.querySelector("[data-query-tree]");
  const priorSort=[form.querySelector("[data-formula-sort]").value,form.querySelector("[data-formula-direction]").value];
  const previous=inspections.get(form);previous?.abort();const controller=new AbortController();inspections.set(form,controller);
  tree.replaceChildren();status.textContent="Checking expression…";
  try{
   const body=new URLSearchParams({csrf:form.dataset.queryCsrf,query:initial,op:"inspect"});
   const result=await payload(await fetch(form.dataset.queryCompose,{method:"POST",body,credentials:"same-origin",signal:controller.signal}));
   if(!controller.signal.aborted&&query.value===initial&&form.isConnected){renderVisual(form,result,priorSort);status.textContent=""}
  }catch(error){if(!controller.signal.aborted&&query.value===initial){status.textContent=error.message;form.querySelector("[data-query-summary]").textContent="";form.querySelector("[data-query-order]").textContent="";}}
 }
 function exposeVisual(form){
  form.querySelector("[data-query-visual]").hidden=false;
  form.querySelector("[data-query-sort-tray]").hidden=false;
  form.querySelector("[data-query-compose-op=or]").hidden=false;
 }
 const inspectionTimers=new WeakMap();
 doc.addEventListener("toggle",event=>{
  const tray=event.target;if(!tray.matches?.(".queue-query-picker"))return;
  const form=queueForm(tray);if(!form)return;
  if(tray.open){exposeVisual(form);inspectQueue(form)}
  else{clearTimeout(inspectionTimers.get(form));inspections.get(form)?.abort()}
 },true);
 doc.addEventListener("input",event=>{
  const form=queueForm(event.target);if(!form||event.target!==form.elements.q||!form.querySelector(".queue-query-picker")?.open)return;
  clearTimeout(inspectionTimers.get(form));inspections.get(form)?.abort();
  form.querySelector("[data-query-tree]").replaceChildren();
  inspectionTimers.set(form,setTimeout(()=>inspectQueue(form),180));
 });
 async function composeQueue(form,op,field,value){
  if(form.dataset.composing==="true")return;
  const query=form.elements.q,initial=query.value,status=form.querySelector("[data-query-status]");
  const body=new URLSearchParams({csrf:form.dataset.queryCsrf,query:initial,op,field,value});
  form.dataset.composing="true";status.textContent="Updating expression…";
  try{const result=await payload(await fetch(form.dataset.queryCompose,{method:"POST",body,credentials:"same-origin"}));
   if(!form.isConnected)return;
   if(query.value!==initial){status.textContent="Search changed while composing; try again.";return}
   query.value=result.query;query.dispatchEvent(new Event("input",{bubbles:true}));status.textContent="Expression updated.";
   // Keep the tray open and focus the canonical field after changing a node.
   query.focus();
  }catch(error){status.textContent=error.message}finally{delete form.dataset.composing}
 }
 doc.addEventListener("submit",event=>{
  const form=event.target;if(!form.matches("form[data-query-compose]"))return;
  const add=event.submitter?.name==="add"?event.submitter.value:"";if(!add)return;
  event.preventDefault();event.stopImmediatePropagation();
  composeQueue(form,add==="exclude"?"not":"and",form.elements.field.value,operand(form));
 },true);
 doc.addEventListener("click",event=>{
  const button=event.target.closest?.("[data-query-compose-op]"),form=button&&queueForm(button);if(!form)return;
  const op=button.dataset.queryComposeOp;
  const field=op==="order"?form.querySelector("[data-formula-sort]").value:op==="or"?form.elements.field.value:button.dataset.queryNodePath||"";
  const value=op==="order"?form.querySelector("[data-formula-direction]").value:op==="or"?operand(form):"";
  composeQueue(form,op,field,value);
 });


 doc.addEventListener('submit',async event=>{
  const form=event.target;if(!form.matches('form[data-shortcut-row]'))return;
  event.preventDefault();event.stopImmediatePropagation();
  if(busy){status(form,"Another filter update is being saved. Try again shortly.");return}
  const op=event.submitter?.value||'save-one';
  if(op==='remove-one'&&!confirm('Remove this filter button?'))return;
  const editor=doc.querySelector('#shortcut-editor');busy=true;status(form,'Saving…');
  const body=new FormData(form,event.submitter);body.set("operation",op);body.set("group",context(doc));
  try{const response=await fetch(form.action,{method:'POST',body,credentials:'same-origin'});if(!response.ok)await payload(response);refreshRows(doc,await response.text(),form,saved);if(op==='remove-one'){editor.querySelector('[data-shortcut-page-status]').textContent='Removed filter.';editor.querySelector('input[name=name]')?.focus()}}
  catch(error){status(form,error.message)}
  finally{busy=false}
 },true);
 doc.addEventListener('submit',async event=>{
  const form=event.target;if(!form.matches('form[data-shortcut-load]'))return;
  event.preventDefault();event.stopImmediatePropagation();if(busy)return;
  const editor=doc.querySelector('#shortcut-editor'),dialog=doc.querySelector('#shortcut-load-dialog'),message=dialog.querySelector('[data-load-message]'),list=dialog.querySelector('[data-load-rows]'),confirmButton=dialog.querySelector('[data-load-confirm]');
  const body=new FormData(form,event.submitter);if(body.get('source')==='pack'){body.delete('file');body.delete('csv')}else if(!body.get('file')?.size){body.delete('file')}
  body.set('group',context(doc));loadForm=form;loadPlan=null;confirmButton.disabled=true;message.textContent='Preparing the preview…';list.replaceChildren();dialog.showModal();dialog.querySelector('[data-load-close]').focus();busy=true;
  try{const response=await fetch(endpoint(editor,'load/preview'),{method:'POST',body,credentials:'same-origin'});const result=await payload(response);if(!dialog.open)return;
   loadPlan=result;message.textContent=(result.Mode==='replace'?'Replace all filters in this scope and discard any unsaved shortcut drafts.':'Append to the existing filters in this scope; existing drafts are retained.')+' '+result.Rows.length+' filters after applying.';
   for(const row of result.Rows){const li=doc.createElement('li'),name=doc.createElement('strong'),query=doc.createElement('code');name.textContent=row.Position+'. '+row.Name;query.textContent=row.Query||'(all)';li.append(name,doc.createElement('br'),query);list.append(li)}
   confirmButton.textContent=result.Mode==='replace'?'Confirm replace':'Confirm append';confirmButton.disabled=false;
  }catch(error){message.textContent=error.message}finally{busy=false}
 },true);
 doc.addEventListener('click',async event=>{
  const button=event.target.closest?.('[data-load-confirm],[data-load-close]');if(!button)return;
  const dialog=doc.querySelector('#shortcut-load-dialog');
  if(button.hasAttribute('data-load-close')){if(!busy)dialog.close();return}
  if(!loadPlan||busy)return;const editor=doc.querySelector('#shortcut-editor'),message=dialog.querySelector('[data-load-message]'),plan=loadPlan,form=loadForm;
  busy=true;button.disabled=true;message.textContent='Applying the confirmed preview…';
  try{const body=new URLSearchParams({csrf:editor.dataset.csrf,plan:plan.Token,confirm:'1',group:context(doc)});const response=await fetch(endpoint(editor,'load/apply'),{method:'POST',body,credentials:'same-origin'});if(!response.ok)await payload(response);refreshRows(doc,await response.text(),null,saved,plan.Mode==='replace');saved(form);form.reset();loadForm=null;editor.querySelector('[data-shortcut-page-status]').textContent='Filter pack applied.';dialog.close();editor.querySelector('input[name=name]')?.focus()}
  catch(error){message.textContent=error.message;button.disabled=false}
  finally{busy=false}
 });
 doc.addEventListener('click',async event=>{
  const button=event.target.closest?.('[data-formula-op],[data-shortcut-preview],[data-preview-close]');if(!button)return;
  const editor=doc.querySelector('#shortcut-editor');if(!editor)return;
  if(button.hasAttribute('data-preview-close')){doc.querySelector('#shortcut-preview-dialog').close();return}
  const form=button.closest('form[data-shortcut-row]');if(!form)return;
  const body=new URLSearchParams({csrf:form.elements.csrf.value,query:form.elements.query.value,group:context(doc)});
  if(button.hasAttribute('data-formula-op')){
   const op=button.dataset.formulaOp;body.set('op',op);
   body.set('field',form.querySelector(op==='order'?'[data-formula-sort]':'[data-formula-field]').value);
   body.set('value',op==='order'?form.querySelector('[data-formula-direction]').value:operand(form));
   try{const response=await fetch(endpoint(editor,'compose'),{method:'POST',body,credentials:'same-origin'});const result=await payload(response);form.elements.query.value=result.query;form.elements.query.dispatchEvent(new Event('input',{bubbles:true}));form.elements.query.focus();status(form,'Formula updated; Save to keep it.')}catch(error){status(form,error.message)}
   return;
  }
  const dialog=doc.querySelector('#shortcut-preview-dialog'),message=dialog.querySelector('[data-preview-message]'),list=dialog.querySelector('[data-preview-cards]');
  const generation=++previewGeneration,previewInput=form.elements.query.value,previewScope=context(doc);trigger=button;message.textContent='Checking formula…';list.replaceChildren();dialog.showModal();dialog.querySelector('[data-preview-close]').focus();
  try{const response=await fetch(endpoint(editor,'preview'),{method:'POST',body,credentials:'same-origin'});const result=await payload(response);if(generation!==previewGeneration||!dialog.open||!form.isConnected||form.elements.query.value!==previewInput||context(doc)!==previewScope)return;message.textContent=result.Count+' matching cards'+(result.Count>result.Cards.length?' (showing first '+result.Cards.length+')':'')+'. No read state or cards changed.';for(const card of result.Cards){const row=doc.createElement('li');row.textContent=card.Title+' · '+card.Status;list.append(row)}}catch(error){if(generation===previewGeneration&&dialog.open&&form.isConnected&&form.elements.query.value===previewInput&&context(doc)===previewScope)message.textContent=error.message}
 });
 // Dialog.close() queues the close event. A user can reopen before that
 // event runs; in that case it belongs to the previous modal session.
 doc.addEventListener('close',event=>{
  if(event.target.open)return;
  if(event.target.id==='shortcut-preview-dialog'){++previewGeneration;trigger?.focus();trigger=null}
  if(event.target.id==='shortcut-load-dialog'){loadPlan=null;loadForm?.querySelector('button[type=submit]')?.focus();loadForm=null}
 },true);
 // Match the close button's existing busy guard. During confirmation a
 // request may already have committed; Escape must not discard its receipt.
 doc.addEventListener('cancel',event=>{if(event.target.id==='shortcut-load-dialog'&&busy)event.preventDefault()},true);
}

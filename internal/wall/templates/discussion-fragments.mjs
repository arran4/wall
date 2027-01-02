import {searchFields} from "./live-search.mjs";
// Compare incoming server HTML against the last server snapshot, not the
// live DOM (which may contain local fold, focus, wrap or copy feedback).
const snapshots = new WeakMap();
// Carry explicit disclosure across a temporary article/details transition.
const disclosure = new WeakMap();
const firstPresentation = new WeakSet();
const queueNavSkeletons = new WeakMap();
const key = node => node.dataset.wallFrame || node.id;
// Fresh server-generated event tokens alone are not a changed view. Keep
// an unsent or ambiguously committed form's original token across WSS.
const signatureOf=node=>node.outerHTML.replace(/<input type="hidden" name="(reply_event|option_event|rule_event)" value="[a-f0-9]{32}">/g,'<input type="hidden" name="$1" value="">').replace(/<input type="hidden" name="event_id" value="browser-note-[a-f0-9]{32}">/g,'<input type="hidden" name="event_id" value="browser-note-">');

function keyedChildren(parent) {
 const nodes = Array.from(parent.children), records = new Map();
 for (const node of nodes) {
  const id = key(node);
  if (!id || records.has(id)) return null;
  records.set(id, node);
 }
 return records;
}

function queueNavSkeleton(node){
 if(!node.cloneNode)return null;
 const clone=node.cloneNode(true);
 for(const count of clone.querySelectorAll("[data-filter-count]"))count.textContent="";
 return signatureOf(clone);
}
function rememberFrame(node){
 snapshots.set(node,signatureOf(node));
 if(node.dataset.wallFrame==="queue-nav")queueNavSkeletons.set(node,queueNavSkeleton(node));
 if(["header","heading","pills","access-group","workflow-label-group","card-evidence","card-footer"].includes(node.dataset.wallFrame))
  for(const child of node.children)rememberFrame(child);
}

function nestedFrame(id,current,next){
 if(!current||!next)return null;
 const old=keyedChildren(current),fresh=keyedChildren(next);
 if(!old||!fresh||!old.size||!fresh.size||[...old.values()].some(node=>!snapshots.has(node)))return null;
 const children=new Map();
 if(id==="header"||id==="pills"){
  for(const childID of id==="header"?["heading","pills"]:["access-group","workflow-label-group"]){
   const nested=nestedFrame(childID,old.get(childID),fresh.get(childID));
   if(nested)children.set(childID,nested);
  }
 }
 return {id,current,next,old,fresh,children};
}
function syncFrameAttributes(current,next){
 // Only structural containers, never native details/dialogs with local state.
 for(const attr of Array.from(current.attributes||[]))
  if(!next.hasAttribute(attr.name))current.removeAttribute(attr.name);
 for(const attr of Array.from(next.attributes||[]))
  if(current.getAttribute(attr.name)!==attr.value)current.setAttribute(attr.name,attr.value);
}

export function rememberDiscussion(main) {
 if (!main) return;
 snapshots.set(main, signatureOf(main));
 for (const child of main.children) rememberFrame(child);
 const thread = main.querySelector("[data-wall-frame=thread]");
 if (thread) for (const child of thread.children) snapshots.set(child, signatureOf(child));
 const rows=main.querySelector("[data-wall-frame=queue] tbody");
 if(rows)for(const child of rows.children)snapshots.set(child,signatureOf(child));
}

// Updating an executed search's default must not overwrite the live draft,
 // selection direction or caret. Avoid writing the same current value.
function refreshSearchDefault(current,fresh){
 const value=current.value,start=current.selectionStart,end=current.selectionEnd,direction=current.selectionDirection;
 if(current.defaultValue!==fresh.defaultValue)current.defaultValue=fresh.defaultValue;
 if(current.value!==value)current.value=value;
 if(typeof start==="number"&&typeof end==="number"&&
    (current.selectionStart!==start||current.selectionEnd!==end||current.selectionDirection!==direction))
  current.setSelectionRange(start,end,direction||"none");
}

// A new post is inserted into the existing thread. Unchanged nodes stay
// attached in place, so native disclosure, focus, selection and timers survive.
function applyKeyed(parent, incoming, old, fresh, force, nested = new Map(), anchor = "", preserve = new Set(), preserveSearch=false, inspect=null) {
 const desired = [], keep = new Set();
 let restoreReplyFocus=null;
 for (const [id, node] of fresh) {
  const prior = old.get(id), signature = signatureOf(node);
  let chosen = node;
  const child=nested.get(id);
  if(prior && preserve.has(id) && !force.has(id)){
   // Keep the entire unsent form, including its original concurrency guard.
   desired.push(prior);keep.add(prior);continue;
  }
  if (child && prior && !force.has(id)) {
   applyKeyed(child.current,child.next,child.old,child.fresh,force,child.children,anchor,preserve,preserveSearch,inspect);
   if(!inspect)syncFrameAttributes(prior,node);
   chosen = prior;
  } else if (id==="queue-search" && prior && !force.has(id) && prior.querySelector && node.querySelector) {
   if(snapshots.get(prior)===signature)chosen=prior;
   const oldForm=prior.querySelector("form[data-query-compose]"),nextForm=node.querySelector("form[data-query-compose]");
   const oldInput=oldForm?.elements.q,nextInput=nextForm?.elements.q;
   const oldCatalog=oldForm?.querySelector("[data-query-catalog]"),nextCatalog=nextForm?.querySelector("[data-query-catalog]");
   // The subscription still represents the executed query, not its local
   // draft. Refresh suggestions independently while keeping the live input,
   // caret, operands and disclosure attached.
   if(oldInput&&nextInput&&oldCatalog&&nextCatalog&&oldForm.getAttribute("action")===nextForm.getAttribute("action")&&(preserveSearch||oldInput.defaultValue===nextInput.defaultValue)){
    if(signatureOf(oldCatalog)!==signatureOf(nextCatalog)){if(inspect)inspect.changed.add(oldCatalog);else oldCatalog.replaceWith(nextCatalog)}
    if(preserveSearch&&!inspect){refreshSearchDefault(oldInput,nextInput);const heading=prior.querySelector("h1.sr-only"),newHeading=node.querySelector("h1.sr-only");if(heading&&newHeading)heading.textContent=newHeading.textContent;}
    chosen=prior;
   }
  } else if (["catalog-search","evidence-search"].includes(id)&&prior&&!force.has(id)&&prior.dataset.liveSearchFields===node.dataset.liveSearchFields&&prior.getAttribute("action")===node.getAttribute("action")) {
   const fields=searchFields(prior);
   if(fields.every(name=>prior.elements[name]&&node.elements[name]&&(preserveSearch||prior.elements[name].defaultValue===node.elements[name].defaultValue))){
    if(preserveSearch&&!inspect)for(const name of fields){const old=prior.elements[name],fresh=node.elements[name];if(old.type==="hidden")continue;refreshSearchDefault(old,fresh);}
    chosen=prior;
   }
  } else if (id==="queue-nav" && prior && !force.has(id) && queueNavSkeletons.get(prior) && queueNavSkeletons.get(prior)===queueNavSkeleton(node)) {
   // Counts are the only changed server data in this toolbar. Keep anchor,
   // agent chooser, focus and disclosure state while updating numbers.
   const currentCounts=prior.querySelectorAll("[data-filter-count]"),nextCounts=node.querySelectorAll("[data-filter-count]");
   if(currentCounts.length===nextCounts.length){currentCounts.forEach((count,i)=>{if(count.textContent!==nextCounts[i].textContent){if(inspect)inspect.changed.add(count);else count.textContent=nextCounts[i].textContent}});chosen=prior;}
  } else if (prior && !force.has(id) && snapshots.get(prior) === signature) {
   chosen = prior;
  }
  // A changed folded comment has fresh server content but keeps the reader's
  // explicit disclosure state. Article ↔ details transitions still take the
  // server default when the comment becomes resolved or reopened.
  if(!inspect&&chosen===node && prior && /^post-[0-9]+$/.test(id)) {
   const firstView=firstPresentation.has(prior)||prior.hasAttribute?.("data-unseen-post");
   if(firstView)firstPresentation.add(node);
   if(prior.tagName==="DETAILS" && node.tagName==="DETAILS")node.open=prior.open;
   const manual=prior.tagName==="DETAILS" ? (prior.open||disclosure.has(prior)?prior.open:undefined) : disclosure.get(prior);
   if(manual!==undefined)disclosure.set(node,manual);
   if(prior.tagName!=="DETAILS" && node.tagName==="DETAILS") {
    if(manual!==undefined)node.open=manual;
    else if(firstView)node.open=true;
    if(anchor==="#"+id)node.open=true;
   }
  }
  if(!inspect&&chosen===node && prior?.tagName==="ARTICLE" && prior.hasAttribute?.("data-owner-attention") && node.tagName==="DETAILS")node.open=true;
  if(!inspect&&id==="reply"&&chosen===node&&(prior?.hasAttribute("data-disposition-controls")&&node.hasAttribute("data-disposition-controls")||prior?.tagName==="DETAILS"&&node.tagName==="DETAILS")&&!force.has("reply")){
   if(node.tagName==="DETAILS")node.open=prior.open||node.open;else node.dataset.footerMode=prior.dataset.footerMode||node.dataset.footerMode;
   const active=prior.ownerDocument?.activeElement;
   if(active&&prior.contains(active)){
    const focused=active.hasAttribute("data-with-reply")?node.querySelector("[data-with-reply]"):active.name?node.querySelector("form[data-reply]")?.elements.namedItem(active.name):null;
    if(focused)restoreReplyFocus=()=>{focused.focus({preventScroll:true});if(typeof active.selectionStart==="number"&&focused.setSelectionRange)focused.setSelectionRange(active.selectionStart,active.selectionEnd)};
   }
  }
  if(!inspect)snapshots.set(chosen, signature);
  if(!inspect&&chosen===node&&id==="queue-nav")queueNavSkeletons.set(node,queueNavSkeleton(node));
  if(!inspect&&chosen===node&&["header","heading","pills","access-group","workflow-label-group","card-evidence","card-footer"].includes(node.dataset.wallFrame))for(const descendant of node.children)rememberFrame(descendant);
  desired.push(chosen);keep.add(chosen);
 }
 // Inspect exactly the same selection and ordering plan without mutating DOM,
 // client state, or server snapshots. Reordering can detach an existing node.
 if(inspect){
  const original=Array.from(parent.children), surviving=original.filter(node=>keep.has(node));
  for(const node of original)if(!keep.has(node))inspect.changed.add(node);
  desired.forEach((node,index)=>{
   if(surviving[index]===node)return;
   if(surviving.includes(node)){inspect.changed.add(node);surviving.splice(surviving.indexOf(node),1)}
   else inspect.insertions.push({before:surviving[index-1],after:surviving[index]});
   surviving.splice(index,0,node);
  });
  return;
 }
 // Remove obsolete nodes first: existing keyed nodes never need to detach
 // just because an earlier post changed its resolved state or disappeared.
 for (const node of Array.from(parent.children)) if (!keep.has(node)) node.remove();
 desired.forEach((node,index)=>{
  const at=parent.children[index];
  if (at!==node) parent.insertBefore(node,at||null);
 });
 restoreReplyFocus?.();
}

export function patchDiscussion(current,next,forceFrames = [],anchor = "",preserveFrames=[],preserveSearch=false,inspect=null) {
 if (!current?.dataset.card || current.dataset.card!==next.dataset.card || current.id!==next.id) return false;
 const old=keyedChildren(current),fresh=keyedChildren(next);
 if (!old||!fresh) return false;
 const oldThread=old.get("thread"),newThread=fresh.get("thread");
 let thread=null;
 if (oldThread&&newThread) {
  thread={id:"thread",current:oldThread,next:newThread,old:keyedChildren(oldThread),fresh:keyedChildren(newThread)};
  if (!thread.old||!thread.fresh) return false;
 }
 // Without an initial server snapshot, a full refresh is safer than keeping
 // potentially stale client state. Validate everything before the first edit.
 if ([...old.values()].some(node=>!snapshots.has(node))) return false;
 if (thread&&[...thread.old.values()].some(node=>!snapshots.has(node))) return false;
 const signature=signatureOf(next);
 const nested=new Map();
 if(thread)nested.set("thread",thread);
 const header=nestedFrame("header",old.get("header"),fresh.get("header"));
 if(header)nested.set("header",header);
 const evidence=nestedFrame("card-evidence",old.get("card-evidence"),fresh.get("card-evidence"));
 if(evidence)nested.set("card-evidence",evidence);
 const footer=nestedFrame("card-footer",old.get("card-footer"),fresh.get("card-footer"));
 if(footer)nested.set("card-footer",footer);
 if(preserveFrames.some(id=>!(old.has(id)&&fresh.has(id))&&!(footer?.old.has(id)&&footer?.fresh.has(id))))return false;
 applyKeyed(current,next,old,fresh,new Set(forceFrames),nested,anchor,new Set(preserveFrames),preserveSearch,inspect);
 if(inspect)return true;
 // Origin hydration is a same-card refresh, not a new view. Copy its
 // authoritative routing metadata while retaining keyed reader interaction.
 for(const field of ["title","origin","composeUrl","queueReturn","queueScope","draftScope","timezoneAuto"]){
  if(field in next.dataset)current.dataset[field]=next.dataset[field];
  else delete current.dataset[field];
 }
 snapshots.set(current,signature);
 return true;
}


export function sameServerFragment(current,next){
 return Boolean(current&&next&&current.id===next.id&&snapshots.get(current)===signatureOf(next));
}

// Queue navigation/filters and unchanged rows remain live DOM objects. Only
// changed rows, the pagination frame, or an explicitly changed form replace.
export function patchQueue(current,next,forceFrames=[],preserveSearch=false,inspect=null){
 if(!current||current.dataset.card||next.dataset.card||current.id!==next.id)return false;
 const old=keyedChildren(current),fresh=keyedChildren(next);
 if(!old||!fresh||!old.size||!fresh.size||[...old.values()].some(node=>!snapshots.has(node)))return false;
 const oldQueue=old.get("queue"),newQueue=fresh.get("queue");
 if(!oldQueue||!newQueue)return false;
 const a=oldQueue.querySelector("tbody"),b=newQueue.querySelector("tbody");
 if(!a||!b)return false;
 const rows={id:"queue",current:a,next:b,old:keyedChildren(a),fresh:keyedChildren(b)};
 if(!rows.old||!rows.fresh||[...rows.old.values()].some(node=>!snapshots.has(node)))return false;
 const signature=signatureOf(next);
 applyKeyed(current,next,old,fresh,new Set(forceFrames),new Map([["queue",rows]]),"",new Set(),preserveSearch,inspect);
 if(inspect)return true;
 current.dataset.title=next.dataset.title;
 if(preserveSearch){for(const key of ["composeUrl","queueReturn"])if(next.dataset[key]!==undefined)current.dataset[key]=next.dataset[key]}
 snapshots.set(current,signature);
 return true;
}

// Catalogue cards have keyed result sections and an independent read-only form.
// The group creation form is never replaced solely because a search changed.
export function patchCatalogue(current,next,forceFrames=[],preserveSearch=false,inspect=null){
 if(!current||current.id!==next.id||!["wall-groups","wall-projects"].includes(current.id))return false;
 const old=keyedChildren(current),fresh=keyedChildren(next);
 if(!old||!fresh||!old.has("catalog-search")||!fresh.has("catalog-search")||[...old.values()].some(node=>!snapshots.has(node)))return false;
 const signature=signatureOf(next);
 applyKeyed(current,next,old,fresh,new Set(forceFrames),new Map(),"",new Set(),preserveSearch,inspect);
 if(inspect)return true;
 current.dataset.title=next.dataset.title;
 snapshots.set(current,signature);return true;
}

// Return the real fragment mutation footprint. A fallback whole-view replacement
// is a changed region too; never infer safety from an unrecognised frame.
export function liveFragmentImpact(current,next,preserveFrames=[]){
 const impact={changed:new Set(),insertions:[]};
 if(!current||sameServerFragment(current,next))return impact;
 if(!next||!(patchDiscussion(current,next,[],"",preserveFrames,false,impact)||(!preserveFrames.length&&(patchQueue(current,next,[],false,impact)||patchCatalogue(current,next,[],false,impact)))))impact.changed.add(current);
 return impact;
}
// The latest thread may be shown while an old, protected footer is retained.
// Do not consider a partially applied snapshot identical to the full server view.
export function invalidateServerFragment(current){if(current)snapshots.delete(current)}

export function protectedFragmentImpact(impact,nodes,selection){
 const ranges=[];
 if(selection&&!selection.isCollapsed)for(let n=0;n<selection.rangeCount;n++)ranges.push(selection.getRangeAt(n));
 const intersects=(range,node)=>{try{return Boolean(node&&range.intersectsNode(node))}catch{return false}};
 return [...impact.changed].some(node=>nodes.some(protectedNode=>node===protectedNode||node.contains(protectedNode)||protectedNode.contains(node))||ranges.some(range=>intersects(range,node)))||
  impact.insertions.some(({before,after})=>ranges.some(range=>intersects(range,before)&&intersects(range,after)));
}

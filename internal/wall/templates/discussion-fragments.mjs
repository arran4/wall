// Compare incoming server HTML against the last server snapshot, not the
// live DOM (which may contain local fold, focus, wrap or copy feedback).
const snapshots = new WeakMap();
const key = node => node.dataset.wallFrame || node.id;

function keyedChildren(parent) {
 const nodes = Array.from(parent.children), records = new Map();
 for (const node of nodes) {
  const id = key(node);
  if (!id || records.has(id)) return null;
  records.set(id, node);
 }
 return records;
}

export function rememberDiscussion(main) {
 if (!main?.dataset.card) return;
 for (const child of main.children) snapshots.set(child, child.outerHTML);
 const thread = main.querySelector("[data-wall-frame=thread]");
 if (thread) for (const child of thread.children) snapshots.set(child, child.outerHTML);
}

// A new post is inserted into the existing thread. Unchanged nodes stay
// attached in place, so native disclosure, focus, selection and timers survive.
function applyKeyed(parent, incoming, old, fresh, force, thread = null) {
 const desired = [], keep = new Set();
 for (const [id, node] of fresh) {
  const prior = old.get(id), signature = node.outerHTML;
  let chosen = node;
  if (thread && id === "thread" && prior) {
   applyKeyed(prior,node,thread.old,thread.fresh,new Set());
   chosen = prior;
  } else if (prior && !force.has(id) && snapshots.get(prior) === signature) {
   chosen = prior;
  }
  snapshots.set(chosen, signature);
  desired.push(chosen);keep.add(chosen);
 }
 // Remove obsolete nodes first: existing keyed nodes never need to detach
 // just because an earlier post changed its resolved state or disappeared.
 for (const node of Array.from(parent.children)) if (!keep.has(node)) node.remove();
 desired.forEach((node,index)=>{
  const at=parent.children[index];
  if (at!==node) parent.insertBefore(node,at||null);
 });
}

export function patchDiscussion(current,next,forceFrames = []) {
 if (!current?.dataset.card || current.dataset.card!==next.dataset.card || current.id!==next.id) return false;
 const old=keyedChildren(current),fresh=keyedChildren(next);
 if (!old||!fresh) return false;
 const oldThread=old.get("thread"),newThread=fresh.get("thread");
 let thread=null;
 if (oldThread&&newThread) {
  thread={old:keyedChildren(oldThread),fresh:keyedChildren(newThread)};
  if (!thread.old||!thread.fresh) return false;
 }
 // Without an initial server snapshot, a full refresh is safer than keeping
 // potentially stale client state. Validate everything before the first edit.
 if ([...old.values()].some(node=>!snapshots.has(node))) return false;
 if (thread&&[...thread.old.values()].some(node=>!snapshots.has(node))) return false;
 applyKeyed(current,next,old,fresh,new Set(forceFrames),thread);
 current.dataset.title=next.dataset.title;
 return true;
}

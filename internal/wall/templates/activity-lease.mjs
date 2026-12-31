// Server remains authoritative; this hides an expired flag even on a stale or
// disconnected page while the existing WSS heartbeat updates filtered results.
export function workingDelay(expires,now) {
 const due=Number(expires);
 return Number.isFinite(due)&&due>now?due-now:0;
}
export function installActivityExpiry(root=document) {
 let timer;
 function sync(){
  clearTimeout(timer);
  const now=Date.now();let next=Infinity;
  for(const node of root.querySelectorAll("[data-working-until]")){
   const delay=workingDelay(node.dataset.workingUntil,now);
   if(!delay)node.hidden=true;
   else {node.hidden=false;next=Math.min(next,delay);}
  }
  if(Number.isFinite(next))timer=setTimeout(sync,next);
 }
 new MutationObserver(sync).observe(root.body,{childList:true,subtree:true,attributes:true,attributeFilter:["data-working-until"]});
 root.addEventListener("visibilitychange",sync);
 sync();
}

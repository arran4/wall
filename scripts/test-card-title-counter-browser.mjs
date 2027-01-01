import assert from "node:assert/strict";

export async function testCardTitleCounter({base,path,port,send,evaluate,waitDOM,waitFor,observedFrames,mcpCall}){
 const card=await mcpCall("wall_upsert_card",{title:"Title counter fixture",namespace:"pilot:browser",external_id:"native-title-counter",tags:["pilot:browser"],next_actor:"owner",initial_kind:"information",initial_post:"Initial historical comment"});
 const cardPath="/cards/"+card.id;
 const post=(body,event_id)=>mcpCall("wall_append_post",{id:card.id,body,kind:"information",event_id});
 await send("Page.navigate",{url:base+cardPath});
 await send("Page.bringToFront");
 await waitDOM("document.title==='Title counter fixture · Wall'&&document.hasFocus()&&document.visibilityState==='visible'&&document.querySelector('#live-connection')?.dataset.connectionState==='live'","initial card title/focus missing");
 // An actively viewed post does not trigger a notification.
 await post("Focused update","title-focused");
 await waitDOM("document.body.textContent.includes('Focused update')&&document.title==='Title counter fixture · Wall'","focused comment incorrectly incremented title");
 await evaluate(`(()=>{const f=document.querySelector('#reply form');f.elements.body.value='Unsaved title fixture';f.elements.body.dispatchEvent(new Event("input",{bubbles:true}));return true})()`);
 const second=await fetch("http://127.0.0.1:"+port+"/json/new?about:blank",{method:"PUT"}).then(r=>r.json());
 try{
  await fetch("http://127.0.0.1:"+port+"/json/activate/"+second.id);
  await waitDOM("document.visibilityState!=='visible'||!document.hasFocus()","second tab did not deactivate first");
  await post("Hidden update one","title-hidden-1");
  await post("Hidden update two","title-hidden-2");
  await waitDOM("document.title==='(2) Title counter fixture · Wall'","inactive title did not count two distinct new comments");
  await post("Hidden update two","title-hidden-2"); // exact idempotent replay
  const own=await send("Runtime.evaluate",{expression:`(async()=>{const f=document.querySelector('#reply form');const r=await fetch(f.action,{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,body:'Independent owner post',post_kind:'information'})});return r.ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(own.result.value,true);
  const frameCount=observedFrames.length;
  await mcpCall("wall_update_card_reference",{id:card.id,expected_revision:0,event_id:"title-note",description:"Metadata change only"});
  await waitFor(()=>observedFrames.slice(frameCount).some(f=>f.html.includes("Metadata change only")&&f.html.includes("Independent owner post")),"own post/metadata WSS snapshot missing");
  assert.equal(await evaluate("document.title"),"(2) Title counter fixture · Wall","own post, metadata or replay altered title");
  assert.equal(await evaluate("document.querySelector('#reply form').elements.body.value"),"Unsaved title fixture","live title update discarded draft");
  await evaluate("document.querySelector('.card-tabs a[href*=\"tab=reference\"]').click()");
  await waitDOM("new URL(location.href).searchParams.get('tab')==='reference'&&document.title==='(2) Title counter fixture · Wall'","same-card section reset the inactive counter");
  await evaluate("window.titleSocketCount=window.historyProofSockets.length;window.historyProofSockets.at(-1).close()");
  await post("Reconnect while inactive","title-reconnect");
  await waitDOM("window.historyProofSockets.length>window.titleSocketCount&&window.historyProofSockets.at(-1).readyState===1&&document.title==='(3) Title counter fixture · Wall'","reconnect did not recover the whole-card delta");
  await send("Page.bringToFront");
  await waitDOM("document.hasFocus()&&document.visibilityState==='visible'&&document.title==='Title counter fixture · Wall'","return to card did not clear title count");
 }finally{
  await fetch("http://127.0.0.1:"+port+"/json/close/"+second.id);
  await send("Page.bringToFront");
 }
 await evaluate(`(()=>{const f=document.querySelector('#reply form');const c=window.confirm;window.confirm=()=>true;try{f.querySelector('[data-discard-reply-draft]').click()}finally{window.confirm=c}})()`);
 await send("Page.navigate",{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'","could not restore card fixture");
 console.log("Native inactive card title count, actual two-tab focus, replay and draft retention passed");
}

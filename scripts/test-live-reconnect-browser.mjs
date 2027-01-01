import assert from "node:assert/strict";

// Real first/last WSS sockets and real failed WebSocket handshakes in between.
// HTTP stays available so the test also proves editing is not blocked by live
// update disconnection. Unit fixtures test the exact virtual-time schedule.
export async function testLiveReconnectBrowser({base,path,send,evaluate,waitDOM,submit}){
 await send("Page.navigate",{url:base+"/"});
 await waitDOM("document.querySelector('form[action=\"/cards\"]')","live reconnect capture missing");
 await submit("/cards",{title:"Live reconnect fixture",body:"Synthetic live reconnect",post_kind:"information"});
 await waitDOM("document.querySelector('h1')?.textContent==='Live reconnect fixture'&&document.querySelector('#live-connection')?.dataset.connectionState==='live'","initial live connection unhealthy");
 const card=await evaluate("location.pathname");
 await evaluate(`(()=>{
  const f=document.querySelector("#reply form");window.reconnectDraft=f;((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));
  f.elements.body.value="Retained live reconnect draft";f.elements.body.dispatchEvent(new Event("input",{bubbles:true}));
  f.elements.body.focus();f.elements.body.setSelectionRange(2,8);
  const active=window.historyProofSockets.at(-1),Native=window.WebSocket;
  window.reconnectSockets=[];window.reconnectBlocked=true;window.reconnectOriginal=Native;
  window.WebSocket=class extends Native{
   constructor(url,...rest){
    const u=new URL(url,location.href),wall=u.pathname==="/ws";
    if(wall&&window.reconnectBlocked)u.pathname="/__synthetic_wss_handshake_failure";
    super(u.href,...rest);if(wall)window.reconnectSockets.push(this);
   }
  };
  active.close();
 })()`);
 await waitDOM("document.querySelector('#live-connection').dataset.connectionState==='retrying'&&!document.querySelector('#live-connection').hidden","disconnect not visibly retrying");
 await waitDOM("document.querySelector('#live-connection').dataset.connectionState==='disconnected'&&!document.querySelector('[data-connection-retry]').hidden","automatic retry budget not exhausted");
 assert.equal(await evaluate("window.reconnectSockets.length"),4,"unexpected number of automatic attempts");
 assert.ok(await evaluate("document.querySelector('#reply form')===window.reconnectDraft&&window.reconnectDraft.elements.body.value==='Retained live reconnect draft'&&window.reconnectDraft.elements.body.selectionStart===2&&window.reconnectDraft.elements.body.selectionEnd===8"),"disconnect disturbed unsent reply/selection");
 assert.equal(await evaluate("Boolean(document.querySelector('dialog:modal'))"),false,"disconnect opened a blocking modal");
 await evaluate(`(()=>{const f=window.reconnectDraft;f.elements.body.focus();f.elements.body.setSelectionRange(f.elements.body.value.length,f.elements.body.value.length);return true})()`);
 await send("Input.insertText",{text:" while disconnected"});
 assert.ok(await evaluate("window.reconnectDraft.elements.body.value.endsWith(' while disconnected')"),"disconnection prevented editing");
 assert.equal(await evaluate("document.querySelector('#live-connection').dataset.connectionState"),"disconnected","editing suppressed persistent disconnect status");
 const remote=await send("Runtime.evaluate",{expression:`(async()=>{
  const f=window.reconnectDraft,body=new URLSearchParams({csrf:f.elements.csrf.value,body:"Informational post while WSS disconnected",post_kind:"information"});
  const result=await fetch(f.action,{method:"POST",body});return result.ok;
 })()`,awaitPromise:true,returnByValue:true});
 assert.equal(remote.result.value,true,"disconnected WSS prevented HTTP post");
 assert.equal(await evaluate("document.querySelector('.thread').textContent.includes('Informational post while WSS disconnected')"),false,"fixture did not actually disconnect live updates");
 await evaluate("window.reconnectBlocked=false;document.querySelector('[data-connection-retry]').click()");
 await waitDOM("document.querySelector('#live-connection').hidden&&document.querySelector('#live-connection').dataset.connectionState==='live'&&document.querySelector('.thread').textContent.includes('Informational post while WSS disconnected')","manual retry failed to reconcile latest snapshot");
 assert.equal(await evaluate("location.pathname"),card);
 assert.ok(await evaluate("document.querySelector('#reply form')===window.reconnectDraft&&window.reconnectDraft.elements.body.value.endsWith(' while disconnected')"),"reconnect discarded local draft");
 assert.equal(await evaluate("window.reconnectSockets.length"),5,"manual retry duplicated connection");
 // A healthy recovered connection gets its own fresh budget, not the
 // exhausted counter from the previous disconnect.
 await evaluate("window.reconnectSockets.at(-1).close()");
 await waitDOM("document.querySelector('#live-connection').dataset.connectionState==='retrying'","recovered connection did not retry again");
 await waitDOM("document.querySelector('#live-connection').dataset.connectionState==='live'&&window.reconnectSockets.length===6","healthy connection did not reset retry budget");
 await evaluate(`(()=>{window.WebSocket=window.reconnectOriginal;const f=window.reconnectDraft;const confirm=window.confirm;window.confirm=()=>true;try{f.querySelector("[data-discard-reply-draft]")?.click()}finally{window.confirm=confirm}})()`);
 await send("Page.navigate",{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.querySelector('#reply')","reconnect test did not restore original card");
 console.log("Native bounded failed WSS handshakes, persistent nonblocking Retry, HTTP editing and fresh draft-safe snapshot passed");
}

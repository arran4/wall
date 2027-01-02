import assert from "node:assert/strict";
import {connectCDP} from "./test-cross-tab-read-push-browser.mjs";

// Two independently subscribed, authenticated browser documents. Test form
// submission through the actual sender, not an injected fragment or polling.
export async function testSameCardReplyPush({base,path,port,send,evaluate,waitDOM,waitFor,mcpCall}){
 const debug="http://127.0.0.1:"+port;
 const browser=await connectCDP((await fetch(debug+"/json/version").then(r=>r.json())).webSocketDebuggerUrl);
 let other,target;
 const openReply=`(()=>{const toggle=document.querySelector("[data-with-reply]");if(toggle&&!toggle.checked)toggle.click();return true})()`;
 const bodyCount=(message)=>`[...document.querySelectorAll(".thread .post-body")].filter(p=>p.textContent.trim()===${JSON.stringify(message)}).length`;
 const receiverReady=`document.querySelector("#live-connection")?.dataset.connectionState==="live"&&Boolean(document.querySelector("#reply form"))`;
 async function openCard(external){
  const card=await mcpCall("wall_upsert_card",{title:"Same-card WSS "+external,namespace:"pilot:browser",external_id:"same-card-wss-"+external,tags:["pilot:browser"],next_actor:"owner",initial_kind:"information",initial_post:"Initial test comment"});
  const cardPath="/cards/"+card.id;
  await send("Page.navigate",{url:base+cardPath});
  await waitDOM(receiverReady,"sender card not live");
  await other.send("Page.navigate",{url:base+cardPath+"#reply"});
  await waitFor(()=>other.evaluate(receiverReady),"second card not live");
  await other.evaluate("window.sameCardDocument=document;window.sameCardSocket=window.sameCardSockets.at(-1);window.sameCardForm=document.querySelector('#reply form')");
  return cardPath;
 }
 async function post(cardPath,message,disposition){
  await send("Page.bringToFront");
  await evaluate(openReply);
  const before=other.frames.length,start=Date.now(),requests=other.requests.length;
  await evaluate(`(()=>{const f=document.querySelector("#reply form");f.elements.body.value=${JSON.stringify(message)};f.elements.body.dispatchEvent(new Event("input",{bubbles:true}));f.elements.reply_disposition.value=${JSON.stringify(disposition)};f.elements.reply_disposition.dispatchEvent(new Event("change",{bubbles:true}));f.elements.reply_navigation.value="stay";f.requestSubmit(document.querySelector("[data-reply-submit]"));return true})()`);
  await waitDOM(bodyCount(message)+"===1","sender did not commit exactly one reply");
  await waitFor(()=>other.frames.slice(before).some(f=>f.path===cardPath&&f.html.includes(message)),"new reply did not arrive on receiving WebSocket");
  await waitFor(()=>other.evaluate(bodyCount(message)+"===1"),"receiving discussion did not show exactly one reply");
  assert.ok(Date.now()-start<10000,"not immediate WebSocket push");
  assert.ok(await other.evaluate("window.sameCardDocument===document&&window.sameCardSocket===window.sameCardSockets.at(-1)"),"receiver document/socket was replaced");
  assert.equal(other.requests.slice(requests).filter(r=>r.method==="GET"&&new URL(r.url).pathname===cardPath).length,0,"receiver fetched page instead of using WSS");
 }
 try{
  ({targetId:target}=await browser.send("Target.createTarget",{url:"about:blank",background:true}));
  const info=await waitFor(async()=>(await fetch(debug+"/json/list").then(r=>r.json())).find(t=>t.id===target),"receiver target missing");
  other=await connectCDP(info.webSocketDebuggerUrl);
  await other.send("Page.enable");await other.send("Network.enable");
  await other.send("Page.addScriptToEvaluateOnNewDocument",{source:`{const Native=window.WebSocket;window.sameCardSockets=[];window.WebSocket=class extends Native{constructor(...args){super(...args);window.sameCardSockets.push(this)}};}`});
  const clean=await openCard("clean");
  await post(clean,"Plain same-card live reply","unchanged");
  await post(clean,"Revision-changing clean reply","complete");
  assert.ok(await other.evaluate("!document.querySelector('[data-apply-live-update]')"),"clean receiver should not be blocked");
  const dirty=await openCard("dirty");
  await other.evaluate(openReply);
  await other.evaluate(`(()=>{const f=document.querySelector("#reply form"),i=f.elements.body,file=f.querySelector('input[type="file"]'),dt=new DataTransfer();i.value="Retained draft";i.dispatchEvent(new Event("input",{bubbles:true}));dt.items.add(new File(["staged evidence"],"held.txt",{type:"text/plain"}));file.files=dt.files;file.dispatchEvent(new Event("change",{bubbles:true}));i.focus();i.setSelectionRange(2,7);window.sameCardDraft=i.value;window.sameCardRev=f.elements.reply_revision.value;window.sameCardEvent=f.elements.reply_event.value;window.sameCardFile=file.files[0];return true})()`);
  await post(dirty,"Revision-changing reply while draft staged","complete");
  const retained=`(()=>{const f=document.querySelector("#reply form"),i=f.elements.body;return window.sameCardForm===f&&i.value===window.sameCardDraft&&i.selectionStart===2&&i.selectionEnd===7&&f.elements.reply_revision.value===window.sameCardRev&&f.elements.reply_event.value===window.sameCardEvent&&f.querySelector('input[type="file"]').files[0]===window.sameCardFile})()`;
  assert.ok(await other.evaluate(retained),"receiving partial update detached or rebased draft");
  assert.ok(await other.evaluate("document.getElementById('updates').textContent.includes('New replies shown')&&Boolean(document.querySelector('[data-apply-live-update]'))"),"affected footer must keep explicit review");
  // A new full snapshot following a real reconnect must not duplicate the
  // displayed post, remove the staged file or silently advance the guard.
  await other.evaluate("window.sameCardSocket.close()");
  await waitFor(()=>other.evaluate(receiverReady+"&&window.sameCardSockets.at(-1)!==window.sameCardSocket&&Boolean(document.querySelector('[data-apply-live-update]'))"),"reconnect did not reconcile fresh card");
  assert.ok(await other.evaluate(retained),"reconnect lost original draft/guard/file");
  assert.equal(await other.evaluate(bodyCount("Revision-changing reply while draft staged")),1,"reconnect duplicated reply");
  await other.evaluate("document.querySelector('[data-apply-live-update]').click()");
  await waitFor(()=>other.evaluate("!document.querySelector('[data-apply-live-update]')&&document.querySelector('#reply form').elements.reply_revision.value!==window.sameCardRev"),"explicit review did not refresh affected footer");
  const after=await other.send("Runtime.evaluate",{expression:`(async()=>{const f=document.querySelector('#reply form'),file=f.querySelector('input[type="file"]').files[0];return f.elements.body.value===window.sameCardDraft&&file?.name==="held.txt"&&await file.text()==="staged evidence";})()`,returnByValue:true,awaitPromise:true});
  assert.equal(after.result.value,true,"explicit review lost draft or file bytes");
 }finally{
  other?.close();
  if(target)await browser.send("Target.closeTarget",{targetId:target});
  browser.close();
  await send("Page.navigate",{url:base+path});
  await waitDOM("location.pathname==="+JSON.stringify(path),"restore original fixture card failed");
 }
 console.log("Native two-tab reply push, changed revision, staged draft and explicit footer review/reconnect passed");
}

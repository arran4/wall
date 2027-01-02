import assert from "node:assert/strict";
import {setTimeout as delay} from "node:timers/promises";

// A real background target must never be visible before activation. The
// foreground queue keeps its original socket and document throughout.
export async function connectCDP(url){
 const ws=new WebSocket(url);
 await new Promise((resolve,reject)=>{ws.addEventListener("open",resolve,{once:true});ws.addEventListener("error",reject,{once:true})});
 let seq=0;const pending=new Map();const requests=[],frames=[];
 ws.addEventListener("message",event=>{
  const m=JSON.parse(event.data);
  if(m.method==="Network.requestWillBeSent")requests.push(m.params.request);
  if(m.method==="Network.webSocketFrameReceived"){try{const f=JSON.parse(m.params.response.payloadData);if(f.type==="fragment")frames.push(f)}catch{}}
  const p=pending.get(m.id);if(!p)return;
  pending.delete(m.id);clearTimeout(p.timer);
  if(m.error)p.reject(Error(m.error.message));else p.resolve(m.result);
 });
 const send=(method,params={})=>new Promise((resolve,reject)=>{
  const id=++seq,timer=setTimeout(()=>{pending.delete(id);reject(Error(method+" timed out"))},10000);
  pending.set(id,{resolve,reject,timer});ws.send(JSON.stringify({id,method,params}));
 });
 return {send,requests,frames,async evaluate(expression){
  const r=await send("Runtime.evaluate",{expression,returnByValue:true});
  if(r.exceptionDetails)throw Error(r.exceptionDetails.text);
  return r.result?.value;
 },close(){ws.close()}};
}

export async function testCrossTabReadPush({base,path,port,send,evaluate,waitDOM,waitFor,observedFrames,mcpCall}){
 const debug="http://127.0.0.1:"+port;
 const browser=await connectCDP((await fetch(debug+"/json/version").then(r=>r.json())).webSocketDebuggerUrl);
 const card=await mcpCall("wall_upsert_card",{title:"Cross-tab read push fixture",namespace:"pilot:browser",external_id:"cross-tab-read-push",tags:["pilot:browser"],next_actor:"owner",initial_kind:"information",initial_post:"Initial unread comment"});
 const queuePath="/?q="+encodeURIComponent("=Tag(pilot:browser)");
 const cardPath="/cards/"+card.id;
 const row='document.querySelector('+JSON.stringify('[data-wall-frame="row-'+card.id+'"]')+')';
 const pill=`${row}?.querySelector(".unread-pill")?.textContent`;
 const filter="document.querySelector('[data-filter-name=\"Browser pilot filter\"]')";
 const counts=()=>evaluate(`${filter}.querySelector("[data-filter-count]").textContent.match(/\\d+/g).map(Number)`);
 await send("Page.navigate",{url:base+queuePath});
 await send("Page.bringToFront");
 await waitDOM(`document.visibilityState==="visible"&&document.hasFocus()&&${pill}==="New"&&${filter}?.querySelector("[data-filter-count]")&&document.querySelector("#live-connection").dataset.connectionState==="live"`,"queue new fixture missing or not active");
 await evaluate("window.crossTabReadProbe={document:document,ws:window.historyProofSockets.at(-1)}");
 const before=await counts();
 const q=await evaluate("location.pathname+location.search");
 const rawRow=html=>html.split('data-wall-frame="row-'+card.id+'"')[1]?.split("</tr>")[0]||"";

 async function openAndCheck(label,expectedCounts){
  let target,other;
  try{
   ({targetId:target}=await browser.send("Target.createTarget",{url:"about:blank",background:true}));
   const info=await waitFor(async()=>(await fetch(debug+"/json/list").then(r=>r.json())).find(t=>t.id===target),"background target missing");
   other=await connectCDP(info.webSocketDebuggerUrl);
   await other.send("Page.enable");await other.send("Network.enable");
   await other.send("Page.addScriptToEvaluateOnNewDocument",{source:`
    window.readPushVisibility=[document.visibilityState];
    document.addEventListener("visibilitychange",()=>window.readPushVisibility.push(document.visibilityState));
   `});
   await other.send("Page.navigate",{url:base+cardPath});
   await waitFor(()=>other.evaluate("document.readyState==='complete'&&document.querySelector('h1')?.textContent==='Cross-tab read push fixture'&&document.querySelector('#live-connection')?.dataset.connectionState==='live'"),"background card not rendered/subscribed");
   assert.equal(await other.evaluate("document.visibilityState"),"hidden","background target was visible");
   assert.deepEqual(await other.evaluate("window.readPushVisibility"),["hidden"],"card became visible before activation");
   await delay(1200);
   assert.equal(other.requests.filter(r=>new URL(r.url).pathname===cardPath+"/read").length,0,"never-visible card generated a read request");
   assert.equal(await evaluate(pill),label,"background opening changed queue read label");
   const frameFrom=observedFrames.length,started=Date.now();
   await browser.send("Target.activateTarget",{targetId:target});
   await waitFor(()=>other.evaluate("document.visibilityState==='visible'&&document.hasFocus()"),"card did not become active");
   await waitFor(()=>other.requests.some(r=>new URL(r.url).pathname===cardPath+"/read"&&r.method==="POST"&&r.postData?.includes("read_state=opened")),"visible card did not POST opened");
   // First require real WebSocket fragment evidence; then the queue tab DOM
   // must update without navigation, refresh, manual interaction or heartbeat polling.
   await waitFor(()=>observedFrames.slice(frameFrom).some(f=>f.path===q&&rawRow(f.html)&&!rawRow(f.html).includes("unread-pill")),"opened card did not proactively push its queue row over WebSocket");
   assert.ok(Date.now()-started<10000,"read-to-WebSocket latency exceeded 10 seconds (heartbeat is 30 seconds)");
   await waitDOM(`${row}&&! ${pill}&&window.crossTabReadProbe.document===document&&window.crossTabReadProbe.ws===window.historyProofSockets.at(-1)`,"queue card label did not update on same WSS subscription/document");
   await waitFor(async()=>JSON.stringify(await counts())===JSON.stringify(expectedCounts),"queue filter counts did not update across tabs");
   assert.ok(Date.now()-started<10000,"queue label/count did not update proactively");
  }finally{
   other?.close();
   if(target)await browser.send("Target.closeTarget",{targetId:target});
   await send("Page.bringToFront");
  }
 }
 try{
  const cleared=before.map(v=>v-1);
  await openAndCheck("New",cleared);
  await mcpCall("wall_append_post",{id:card.id,body:"A subsequent remote reply",kind:"information",event_id:"cross-tab-read-later"});
  await waitDOM(`${pill}==="Unread"`,"later remote reply did not update queue to Unread");
  await waitFor(async()=>JSON.stringify(await counts())===JSON.stringify([cleared[0],cleared[1]+1]),"later reply did not increment unread only");
  await openAndCheck("Unread",cleared);
 }finally{
  browser.close();
  await send("Page.navigate",{url:base+path});
  await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'","cross-tab fixture restore failed");
 }
 console.log("Native background then foreground card clears New and Unread in another tab via immediate WSS, with live filter counts and no reload");
}

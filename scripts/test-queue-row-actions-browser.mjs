import assert from 'node:assert/strict';

export async function testQueueRowActions({base,send,evaluate,waitDOM,mcpCall}) {
 const add=(letter,kind)=>mcpCall('wall_upsert_card',{title:'Queue row action fixture '+letter,namespace:'pilot:browser',external_id:'queue-row-action-'+letter,tags:['pilot:browser'],next_actor:'owner',initial_kind:kind,initial_post:'Synthetic queue action fixture'});
 const handoff=await add('A','action'), work=await add('B','information');
 const row=id=>'document.querySelector('+JSON.stringify('[data-wall-frame=row-'+id+']')+')';
 const menu=id=>row(id)+'?.querySelector("[data-queue-row-menu]>summary")';
 const queue=q=>base+'/?q='+encodeURIComponent(q);
 const ownerQuery='=AND(Text("Queue row action fixture") ActionFor(owner)) OrderBy(title,asc)';
 const allQuery='=Text("Queue row action fixture") OrderBy(title,asc)';
 const modal='document.querySelector(".wall-editor-dialog:modal")';
 const navigate=async q=>{
  await send('Page.navigate',{url:queue(q)});
  await waitDOM('location.pathname==="/" && document.querySelector("[data-queue-row-menu]")','queue row actions fixture missing');
 };
 const open=async id=>{
  await waitDOM(menu(id),'row action menu missing');
  await evaluate(menu(id)+'.click()');
  await waitDOM(modal+'?.querySelector("[data-queue-action-error]")','row action dialog not open');
 };
 const click=selector=>evaluate(modal+'.querySelector('+JSON.stringify(selector)+').click()');
 const read=async id=>(await mcpCall('wall_get_card',{id})).card;
 await navigate(ownerQuery);
 await waitDOM(row(handoff.id)+'&&'+row(work.id),'both queue rows missing');
 await evaluate('window.queueActionAddress=location.href;window.queueActionMain=document.querySelector("main[data-wall]");window.queueActionUnrelated='+row(work.id)+';'+menu(handoff.id)+'.focus()');
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
 await waitDOM(modal+'?.querySelector("button[name=next_actor]:not([disabled])")','keyboard row handoff unavailable');
 assert.ok(await evaluate(modal+'?.querySelector("button[value=done]").disabled'),'unresolved actionable item allowed quick closure');
 await click('button[name=next_actor]');
 await waitDOM('!'+modal+'&&!'+row(handoff.id)+'&&'+row(work.id),'handoff not reflected in owner queue');
 assert.ok(await evaluate("location.href===window.queueActionAddress&&window.queueActionMain===document.querySelector('main[data-wall]')&&window.queueActionUnrelated==="+row(work.id)),'handoff performed navigation or replaced unaffected row');
 assert.equal((await read(handoff.id)).next_actor,'assigned_agent');
 // Real stale revision while exact-date confirmation is open: form and
 // reviewed instant must still be present after the conflict.
 await open(work.id);
 await click('.queue-row-schedule>summary');
 const preview=async local=>{
  await evaluate('(()=>{const f='+modal+'.querySelector("[data-schedule-preview]");f.elements.due_local.value='+JSON.stringify(local)+';f.elements.due_local.dispatchEvent(new Event("input",{bubbles:true}));f.requestSubmit()})()');
  await waitDOM(modal+'?.querySelector("[data-schedule-confirm] code")','row schedule preview missing');
 };
 await preview('2035-01-04T11:42');
 const instant=await evaluate(modal+'.querySelector("[data-schedule-confirm] code").textContent');
 const changed=await send('Runtime.evaluate',{expression:'(()=>{const f='+modal+'.querySelector("form[action$=\\"/update\\"]");const data=new FormData(f);data.set("labels","outcome:row-test");return fetch(f.action,{method:"POST",body:data}).then(r=>r.ok)})()',awaitPromise:true,returnByValue:true});
 assert.equal(changed.result?.value,true,'fixture concurrent mutation failed');
 await click('[data-schedule-confirm] button');
 await waitDOM(modal+'?.querySelector("[data-queue-action-error]").textContent.includes("changed")','stale confirmation did not report inline conflict');
 assert.equal(await evaluate(modal+'.querySelector("[data-schedule-confirm] code").textContent'),instant,'reviewed exact instant lost after conflict');
 assert.equal(await evaluate(modal+'.querySelector("[data-schedule-preview] input[name=due_local]").value'),'2035-01-04T11:42');
 assert.equal((await read(work.id)).status,'inbox');
 await click('.queue-row-popover>[data-close-card-menu]');
 await waitDOM('!'+modal,'row action error dialog did not close');
 const latest=await read(work.id);
 // Apply the pending WSS update if present; the row's captured revision
 // must never be silently changed inside an open editor.
 await evaluate('document.querySelector("#updates button")?.click()');
 await waitDOM(row(work.id)+'?.dataset.queueRevision==='+JSON.stringify(String(latest.revision)),'new revision missing after closing stale form');
 await open(work.id);
 await click('.queue-row-schedule>summary');
 await preview('2035-01-05T12:43');
 await click('[data-schedule-confirm] button');
 await waitDOM('!'+modal+'&&!'+row(work.id),'snooze did not remove card from owner queue');
 assert.ok(await evaluate("window.queueActionMain===document.querySelector('main[data-wall]')&&location.href===window.queueActionAddress"),'snooze navigated away');
 assert.equal((await read(work.id)).status,'scheduled');
 await navigate(allQuery);
 await open(work.id);
 await click('.queue-row-schedule>summary');
 await click('button[value=return-now]');
 await waitDOM('!'+modal+'&&'+row(work.id)+'?.querySelector(".state-pill.inbox")','return now did not update the all-filter row');
 await open(work.id);
 // A disconnected WebSocket must fall back to one scoped queue fragment,
 // without navigating to the card or losing unrelated list state.
 await evaluate('(()=>{window.queueActionFallbackGets=0;const old=window.fetch;window.fetch=(u,o)=>{if((o?.method||"GET")==="GET"&&new Headers(o?.headers).get("X-Wall-Fragment")==="1")window.queueActionFallbackGets++;return old(u,o)};window.wallSocket.close()})()');
 await waitDOM("window.wallSocket.readyState===3",'queue socket did not disconnect');
 await click('button[value=done]');
 await waitDOM('!'+modal+'&&'+row(work.id)+'?.querySelector(".state-pill.done")','quick close did not update row');
 assert.ok(await evaluate('window.queueActionFallbackGets>=1'),'offline row action did not use queue-fragment fallback');
 await open(work.id);
 assert.ok(await evaluate(modal+'.textContent.includes("Snooze unavailable:")&&'+modal+'.querySelector("button[value=inbox]")'),'closed menu offers invalid or missing actions');
 await click('button[value=inbox]');
 await waitDOM('!'+modal+'&&'+row(work.id)+'?.querySelector(".state-pill.inbox")','reopen from queue failed');
 assert.equal((await read(work.id)).next_actor,'owner');
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
 try{
  assert.ok(await evaluate(menu(work.id)+'.getBoundingClientRect().width>0'),'mobile row action is hidden');
  await open(work.id);
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM('!'+modal+'&&document.activeElement==='+menu(work.id),'mobile Escape or focus restoration failed');
 }finally{await send('Emulation.clearDeviceMetricsOverride')}
 console.log('Native contextual row actions, WSS/filter/DOM preservation, stale schedule inputs, offline fragment fallback, cancel/close/reopen, mobile keyboard passed');
}

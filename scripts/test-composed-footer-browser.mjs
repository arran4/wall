import assert from 'node:assert/strict';

export async function testComposedFooter({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/agents'});
 await waitDOM("document.querySelector('form[action=\"/agents\"]')",'composed fixture agent form missing');
 await submit('/agents',{name:'Compose 383 writer',tags:'agent:compose-383',permission:'write'});
 await waitDOM("document.body.textContent.includes('Copy this direct bearer token now')",'composed fixture agent unavailable');
 const ids=[];
 for(const [suffix,tags] of [['A','agent:compose-383'],['B',''],['C','agent:compose-383']]){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('form[action=\"/cards\"]')",'composed capture missing');
  await submit('/cards',{title:'Compose 383 '+suffix,tags,labels:'compose-383-proof',body:'Original information',post_kind:'information'});
  await waitDOM('document.querySelector("h1")?.textContent==='+JSON.stringify('Compose 383 '+suffix),'composed card missing');
  ids.push(await evaluate('location.pathname'));
 }
 const [a,b,c]=ids,q='=AND(Label("compose-383-proof"),Status(inbox)) OrderBy(title,asc)';
 await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(q)});
 await waitDOM("document.querySelector('a[href="+JSON.stringify(a)+"]')",'composed queue missing');
 await evaluate("document.querySelector('a[href="+JSON.stringify(a)+"]').click()");
 await waitDOM('location.pathname==='+JSON.stringify(a)+'&&document.querySelector("[data-composed-actions]:not([hidden])")','composed controls missing');
 for(const width of [1100,390]){
  await send('Emulation.setDeviceMetricsOverride',{width,height:900,deviceScaleFactor:1,mobile:false});
  assert.ok(await evaluate("(()=>{const f=document.querySelector('[data-composed-actions]'),r=f.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1&&[...f.querySelectorAll('input')].every(i=>i.getBoundingClientRect().width<32)})()"),'composed controls overflowed or stretched to full width at '+width);
 }
 await send('Emulation.clearDeviceMetricsOverride');
 await evaluate('(()=>{const toggle=document.querySelector("[data-with-reply]");if(toggle.checked)toggle.click();document.querySelector("input[name=compose_route][value=queue_agent]").click();})()');
 const named=await evaluate('[...document.querySelector("#reply form").elements.reply_agent.options].find(o=>o.textContent.includes("Compose 383 writer")).value');
 await evaluate('(()=>{const f=document.querySelector("#reply form");f.elements.reply_agent.value='+JSON.stringify(named)+';f.elements.reply_agent.dispatchEvent(new Event("change",{bubbles:true}));document.querySelector(\'[data-rapid-nav][value="nav:next"]\').click();})()');
 await waitDOM('location.pathname==='+JSON.stringify(b)+'&&document.querySelector("[data-disposition-indicator]:not([hidden])")','ineligible fixture not reached');
 assert.equal(await evaluate('document.querySelector("#reply form").elements.reply_disposition.value'),'unchanged');
 assert.ok(await evaluate('document.querySelector("[data-disposition-indicator]").textContent.includes("saved recipient is unchanged")&&document.querySelector("[data-lock-label]").textContent.includes("Send")'));
 await evaluate('document.querySelector(\'[data-rapid-nav][value="nav:next"]\').click()');
 await waitDOM('location.pathname==='+JSON.stringify(c)+'&&document.querySelector("#reply form").elements.reply_agent.value==='+JSON.stringify(named),'remembered named recipient not restored on eligible card');
 await evaluate('(()=>{const f=document.querySelector("#reply form");document.querySelector("[data-compose-snooze]").click();f.elements.reply_navigation.value="stay";f.elements.reply_navigation.dispatchEvent(new Event("change",{bubbles:true}));f.elements.due_preset.value="custom";f.elements.due_preset.dispatchEvent(new Event("change",{bubbles:true}));f.elements.due_local.value="2035-01-02T10:00";})()');
 await waitDOM('document.querySelector("#reply form").elements.reply_disposition.value==="schedule"&&document.querySelector("[data-compose-snooze]").checked&&document.querySelector("input[name=compose_route][value=queue_agent]").checked&&document.querySelector("[data-compose-close]").disabled','incompatible close or combined send+snooze not reflected');
 assert.equal(await evaluate('document.querySelector("#reply form").elements.return_actor.value'),'assigned_agent');
 assert.ok(await evaluate('document.querySelector("[data-options-submit]").textContent.includes("Preview snooze")&&document.querySelector("[data-options-submit]").textContent.includes("Compose 383 writer")'));
 await evaluate('document.querySelector("[data-options-submit]").click()');
 await waitDOM('document.querySelector("[data-reply-schedule-confirm]:not([hidden])")&&document.querySelector("[data-reply-schedule-time]").textContent.includes("Compose 383 writer")&&document.querySelector("#reply form").elements.reply_schedule_token.value','named wake preview not signed');
 assert.equal(await evaluate('document.querySelector("[data-next-actor]").dataset.nextActor'),'owner');
 assert.ok(await evaluate('document.querySelector("[data-options-submit]").textContent.includes("Compose 383 writer")'));
 await evaluate('document.querySelector("[data-options-submit]").click()');
 await waitDOM('document.querySelector(".state-pill.scheduled")','combined scheduled action did not commit');
 assert.equal(await evaluate('document.querySelector("[data-next-actor]").dataset.nextActor'),'owner','scheduled card entered active agent queue');
 assert.equal(await evaluate('document.querySelectorAll(".thread [id^=post-]").length'),1,'schedule without reply created a comment');
 await evaluate('(()=>{const f=document.querySelector("[data-card-schedule-editor]");f.open=true;f.querySelector("button[value=return-now]").click()})()');
 await waitDOM('document.querySelector(".state-pill.inbox")&&document.querySelector("[data-next-actor=assigned_agent]")','wake did not route to named eligible agent');
 await send('Page.navigate',{url:base+path});
 await waitDOM('location.pathname==='+JSON.stringify(path)+'&&document.readyState==="complete"','composed fixture restore failed');
 console.log('Native composed footer, saved route across unavailable card, atomic named snooze and wake passed');
}

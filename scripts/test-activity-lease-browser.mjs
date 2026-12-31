import assert from 'node:assert/strict';

export async function testActivityLeaseBrowser({base,send,evaluate,waitDOM,mcpCall}){
 const card=await mcpCall('wall_upsert_card',{title:'Native finite activity fixture',namespace:'pilot:browser',external_id:'finite-activity-fixture',tags:['pilot:browser'],next_actor:'assigned_agent',initial_kind:'information',initial_post:'A working lease is not a task status'});
 await send('Page.navigate',{url:base+'/cards/'+card.id});
 await waitDOM("document.querySelector('h1')?.textContent==='Native finite activity fixture'&&document.querySelector('[data-wall-frame=working]')",'activity card did not load');
 await waitDOM("document.querySelector('#live-connection')?.dataset.connectionState==='live'",'activity subscription not ready');
 await evaluate('window.activityPageProof=42');
 const begin=await mcpCall('wall_card_activity',{id:card.id,operation:'begin',expected_revision:card.revision,event_id:'native-activity-begin',minutes:1});
 assert.ok(begin.activity.active&&begin.generation);
 await waitDOM("document.querySelector('[data-working-until] a')?.textContent==='Working'&&!document.querySelector('[data-working-until]').hidden",'Working not shown by live fragment');
 assert.equal(await evaluate('window.activityPageProof'),42,'activity update must not reload the page');
 assert.ok(await evaluate("document.querySelector('[data-working-until] a').title.includes('Last confirmed')"));
 // Prove the local timer independently of the server clock; this does not
 // change the server lease or skip its authoritative expiry tests.
 await evaluate("document.querySelector('[data-working-until]').dataset.workingUntil=String(Date.now()+200)");
 await waitDOM("document.querySelector('[data-working-until]')?.hidden===true",'stale activity flag did not hide itself');
 await mcpCall('wall_card_activity',{id:card.id,operation:'end',generation:begin.generation,event_id:'native-activity-end'});
 await waitDOM("!document.querySelector('[data-working-until]')",'ended activity flag still rendered');
 assert.equal(await evaluate('window.activityPageProof'),42);
 const next=await mcpCall('wall_card_activity',{id:card.id,operation:'begin',expected_revision:card.revision,event_id:'native-activity-next',minutes:1});
 const query='=AND(Working() Text("Native finite activity fixture"))';
 await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(query)});
 await waitDOM("document.querySelector('[data-working-until] a')?.textContent==='Working'",'Working query did not show current row');
 await waitDOM("document.querySelector('#live-connection')?.dataset.connectionState==='live'",'activity queue not live');
 await evaluate('window.activityQueueProof=42');
 await mcpCall('wall_card_activity',{id:card.id,operation:'end',generation:next.generation,event_id:'native-activity-end-next'});
 await waitDOM("document.querySelector('[data-wall-frame=queue-empty]')?.textContent.includes('No cards')",'Working queue did not remove ended row');
 assert.equal(await evaluate('window.activityQueueProof'),42,'activity queue update must remain partial');
 console.log('Native Working indicator, local expiry, actual MCP end, scoped query and WSS partial update passed');
}

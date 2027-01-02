import assert from 'node:assert/strict';

// Real scoped MCP fixtures and native browser render/navigation, with
// ordinary read actions, directed notices and actual task disposition distinct.
export async function testCardDispositionBrowser({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/agents'});
 await submit('/agents',{name:'Disposition proof agent',tags:'pilot:disposition-proof',permission:'write'});
 await waitDOM("Boolean(document.querySelector('.important textarea[readonly]'))",'disposition grant missing');
 const token=await evaluate("document.querySelector('.important textarea[readonly]').value");
 let rpcID=0;
 const call=async(name,args)=>{
  const r=await fetch(base+'/mcp',{method:'POST',headers:{Authorization:'Bearer '+token,'Content-Type':'application/json',Accept:'application/json, text/event-stream','MCP-Protocol-Version':'2025-06-18'},body:JSON.stringify({jsonrpc:'2.0',id:++rpcID,method:'tools/call',params:{name,arguments:args}})});
  assert.equal(r.status,200); const result=await r.json();
  assert.ok(!result.error&&!result.result?.isError,JSON.stringify(result));
  return result.result.structuredContent;
 };
 const create=(name,next_actor,initial_kind,initial_post)=>call('wall_upsert_card',{title:'Disposition proof '+name,namespace:'pilot:disposition-proof',external_id:name,tags:['pilot:disposition-proof'],next_actor,initial_kind,initial_post});
 const thread=id=>call('wall_get_card',{id});
 const append=async(id,kind,body,extra={})=>{
  const guard=extra.next_actor?{expected_revision:(await thread(id)).card.revision}:{};
  return call('wall_append_post',{id,kind,body,event_id:'disposition-proof-'+(++rpcID),...guard,...extra});
 };
 const mixed=await create('mixed','owner','action','**Decision needed:** choose forward merges.\nDetails below.');
 const first=(await thread(mixed.id)).posts[0];
 await append(mixed.id,'information','Completed! Action required: misleading prose only.');
 const second=await append(mixed.id,'action','**Review needed:** verify the build.',{next_actor:'owner'});
 await append(mixed.id,'information','Private working detail must stay out of a queue excerpt.',{agent_note:true});
 const legacy=await create('legacy','owner','legacy','Unclassified old context');
 const closing=await create('closing','assigned_agent','information','Routine progress');
 await call('wall_update_card',{id:closing.id,status:'done',expected_revision:(await thread(closing.id)).card.revision,event_id:'disposition-proof-close'});
 const notice=await append(closing.id,'information','Verified complete. No human action required.',{owner_attention:true});

 const nav=async(q)=>{await send('Page.navigate',{url:base+'/?'+new URLSearchParams({q})});await waitDOM("document.querySelector('[data-wall-frame=queue]')",'disposition queue missing')};
 const cardRow=id=>`document.querySelector(${JSON.stringify('tr[data-bulk-id="'+id+'"]')})`;
 const inspect=id=>evaluate(`(()=>{const n=${cardRow(id)};return n?{text:n.textContent,turn:n.querySelector('[data-queue-turn]')?.dataset.queueTurn,hrefs:[...n.querySelectorAll('a[data-queue-turn],a[data-pending-notice]')].map(a=>a.getAttribute('href')),notice:!!n.querySelector('[data-pending-notice]'),callout:!!n.querySelector('[data-card-disposition],.disposition-excerpt'),read:n.querySelector('[data-wall-frame=read-state]>summary').textContent,height:n.getBoundingClientRect().height}:null})()`);
 const inbox='=AND(Text("Disposition proof") Status(inbox) OR(ActionFor(owner) AttentionFor(owner)))';
 await send('Emulation.setDeviceMetricsOverride',{width:1972,height:880,deviceScaleFactor:1,mobile:false});
 await nav(inbox);
 await waitDOM(`${cardRow(mixed.id)}&&${cardRow(legacy.id)}`,'owner action/legacy missing');
 let item=await inspect(mixed.id);
 assert.equal(item.turn,'owner');
 assert.ok(!item.callout&&item.text.includes('Your turn')&&!item.text.includes('Decision needed: choose forward merges.')&&!item.text.includes('misleading prose')&&!item.text.includes('Private working detail'),'expanded action content leaked into index');
 console.log('Compact index desktop row '+Math.round(item.height)+'px at 1972px viewport');
 const exact='/cards/'+mixed.id+'?after='+(first.id-1)+'#post-'+first.id;
 assert.ok(item.hrefs.includes(exact),'exact oldest action deep link absent');
 const legacyView=await inspect(legacy.id);
 assert.ok(!legacyView.callout&&legacyView.turn==='owner'&&!legacyView.text.includes('1 action')&&!legacyView.text.includes('Unclassified old context'));
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:820,deviceScaleFactor:1,mobile:false});
 assert.ok(await evaluate(`(()=>{const n=${cardRow(mixed.id)},pill=n.querySelector('[data-queue-turn]'),r=pill.getBoundingClientRect();return r.height<=40&&r.left>=0&&r.right<=innerWidth+1&&!n.querySelector('[data-card-disposition]')})()`),'mobile index turn pill wraps or overflows');
 console.log('Compact index mobile row '+Math.round((await inspect(mixed.id)).height)+'px at 390px viewport');
 await send('Emulation.clearDeviceMetricsOverride');
 assert.equal(await inspect(closing.id),null,'closed report leaked into active Inbox');

 // Hand work back without resolving the preceding owner actions. It stays
 // in the unified Inbox only because of the independently directed notice.
 await evaluate('window.dispositionProofDocument=true');
 const agentAction=await append(mixed.id,'action','Verify CI as the agent.',{next_actor:'assigned_agent'});
 await append(mixed.id,'information','I will recheck CI. No owner action needed now.',{owner_attention:true});
 await waitDOM(`${cardRow(mixed.id)}?.querySelector('[data-queue-turn]')?.dataset.queueTurn==='assigned_agent'&&${cardRow(mixed.id)}.querySelector('[data-pending-notice]')`,'live handoff/notice projection not refreshed');
 assert.equal(await evaluate('window.dispositionProofDocument'),true,'queue updated by full page reload instead of live fragment');
 item=await inspect(mixed.id);
 assert.ok(!item.callout&&item.text.includes("Agent's turn")&&item.notice&&!item.text.includes('Owner work still open')&&!item.text.includes('Verify CI as the agent.'));
 await evaluate(`${cardRow(mixed.id)}.querySelector('.queue-card-title a[data-nav]').click()`);
 await waitDOM(`location.pathname===${JSON.stringify('/cards/'+mixed.id)}&&document.querySelector('.card-header [data-card-disposition="update"]')`,'card header disposition missing after opening index row');
 assert.ok(await evaluate(`[...document.querySelectorAll('.card-header [data-card-disposition] a')].some(a=>a.getAttribute('href').endsWith('#post-${agentAction.id}'))`),'detailed agent action absent from card');
 await evaluate(`[...document.querySelectorAll('.card-header [data-card-disposition] a')].find(a=>a.getAttribute('href').endsWith('#post-${first.id}')).click()`);
 await waitDOM(`location.pathname===${JSON.stringify('/cards/'+mixed.id)}&&location.hash===${JSON.stringify('#post-'+first.id)}&&document.querySelector('#post-${first.id}')&&document.querySelector('.card-header [data-card-disposition="update"]')`,'exact post navigation/card header failed');
 assert.equal(await evaluate('location.hash'),'#post-'+first.id);
 assert.ok(await evaluate(`document.querySelector('#post-${first.id} [data-post-disposition]').textContent.includes('Open action — for you')`));
 assert.ok(await evaluate(`document.querySelector('.card-header [data-card-disposition]').textContent.includes('Owner work still open (not your current turn)')`));
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:820,deviceScaleFactor:1,mobile:false});
 assert.ok(await evaluate("(()=>{const n=document.querySelector('.card-header [data-card-disposition]'),r=n.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1&&n.scrollWidth<=n.clientWidth+1})()"),'mobile callout overflows');
 await send('Emulation.clearDeviceMetricsOverride');

 // Dedicated completed report query retains a previously normally-read
 // report. Notice ACK is a separate operation and never completes a task.
 const reports='=AND(Status(done) AttentionFor(owner))';
 await nav(reports);
 await waitDOM(`${cardRow(closing.id)}&&document.querySelector('.queue-report-count.pending')`,'completed reports missing');
 item=await inspect(closing.id);
 assert.ok(!item.callout&&item.notice&&item.hrefs.some(h=>h.endsWith('#post-'+notice.id))&&!item.turn&&!item.text.includes('Verified complete. No human action required.'),'completed report must stay compact and link to notice');
 await evaluate(`(()=>{const r=${cardRow(closing.id)};const d=r.querySelector('[data-wall-frame=read-state]');d.open=true;d.querySelector('form button').click()})()`);
 await waitDOM(`${cardRow(closing.id)}?.querySelector('[data-wall-frame=read-state]>summary')?.textContent==='Read'&&${cardRow(closing.id)}.querySelector('[data-pending-notice]')`,'ordinary read incorrectly dismissed report');
 // Non-discussion header includes a pending notice but doesn't acknowledge
 // any unrendered post. A #3 explicit acknowledgment change can land later.
 await send('Page.navigate',{url:base+'/cards/'+closing.id+'?tab=reference'});
 await waitDOM("document.querySelector('.card-header [data-card-disposition=complete] [data-pending-notice]')",'completed header notice missing');
 assert.equal(await evaluate("document.querySelector('.card-header').dataset.attentionPosts"),'');
 assert.ok(await evaluate("document.querySelector('.state-pill.done')"));
 const saved=await thread(closing.id);
 assert.equal(saved.card.status,'done');
 assert.equal(saved.card.next_actor,'none');
 assert.equal(saved.posts.find(p=>p.id===notice.id).done,false);
 if(path){await send('Page.navigate',{url:base+path});await waitDOM(`location.pathname===${JSON.stringify(path)}`,'disposition fixture return failed')}
 console.log('Native compact index rows, live mixed handoff, exact card action links, legacy, mobile, discussion callouts and independent completed report/read passed');
}

import assert from 'node:assert/strict';
import {mkdir,writeFile} from 'node:fs/promises';
import {join} from 'node:path';

// Use real browser owner submissions and authenticated MCP posts, not markup
// fixtures. The agent's name deliberately resembles the owner's label.
export async function testOwnPostBrowser({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/agents'});
 await submit('/agents',{name:'Owner',tags:'pilot:own-post-proof',permission:'write'});
 await waitDOM("Boolean(document.querySelector('.important textarea[readonly]'))",'authorship agent grant missing');
 const token=await evaluate("document.querySelector('.important textarea[readonly]').value");
 let rpcID=0;
 const call=async(name,args)=>{
  const r=await fetch(base+'/mcp',{method:'POST',headers:{Authorization:'Bearer '+token,'Content-Type':'application/json',Accept:'application/json, text/event-stream','MCP-Protocol-Version':'2025-06-18'},body:JSON.stringify({jsonrpc:'2.0',id:++rpcID,method:'tools/call',params:{name,arguments:args}})});
  assert.equal(r.status,200);
  const result=await r.json();assert.ok(!result.error&&!result.result?.isError,JSON.stringify(result));
  return result.result.structuredContent;
 };
 const card=await call('wall_upsert_card',{title:'Comment authorship fixture',namespace:'pilot:own-post-proof',external_id:'native-own-post-proof',tags:['pilot:own-post-proof'],next_actor:'owner',initial_kind:'action',initial_post:'Agent report: the change is ready for review.'});
 const target='/cards/'+card.id;
 await send('Page.navigate',{url:base+target});
 await waitDOM("document.querySelector('#reply[data-enhanced]')",'authorship reply fixture missing');
 await submit(target+'/posts',{body:'My reply: please keep the existing defaults.',post_kind:'legacy',reply_disposition:'unchanged',reply_navigation:'stay'});
 // An actual attributed user summary is still authored by the agent.
 const summary=await call('wall_append_post',{id:card.id,kind:'summary',body:'The user asked to keep existing defaults.',source_refs:['source:synthetic-authorship-fixture'],event_id:'native-own-post-summary'});
 const thread=await call('wall_get_card',{id:card.id});
 const direct=thread.posts.find(p=>p.body==='My reply: please keep the existing defaults.');
 const report=thread.posts.find(p=>p.body==='Agent report: the change is ready for review.');
 assert.ok(direct&&report&&summary.id);
 const own='#post-'+direct.id, other='#post-'+report.id, sum='#post-'+summary.id;
 const select=(s)=>`document.querySelector(${JSON.stringify(s)})`;
 await waitDOM(`${select(own)}?.classList.contains('own-post')&&${select(sum)}`,'own authorship or agent summary not rendered');
 const inspect=(s)=>evaluate(`(()=>{const node=${select(s)},a=node.matches('article')?node:node.querySelector('article'),rail=a.querySelector('aside');return {cue:a.querySelector('.own-post-cue')?.textContent||'',name:a.querySelector('.agent-display-name').textContent,color:getComputedStyle(rail).backgroundColor,edge:getComputedStyle(a).borderInlineStartWidth,content:getComputedStyle(a).backgroundColor,own:a.classList.contains('own-post')}})()`);
 const mine=await inspect(own), agent=await inspect(other), userSummary=await inspect(sum);
 assert.ok(mine.own&&mine.cue==='You'&&mine.name.includes('Owner')&&!agent.own&&!agent.cue&&agent.name==='agent:Owner'&&!userSummary.own&&!userSummary.cue&&userSummary.name==='User summary by agent:Owner');
 assert.notEqual(mine.color,agent.color,'own metadata rail visually identical');
 assert.notEqual(mine.edge,agent.edge,'own accent stripe missing');
 assert.equal(mine.content,agent.content,'comment body background changed');
 const proof=process.env.WALL_OWN_POST_SCREENSHOT_DIR;
 if(proof){
  await mkdir(proof,{recursive:true});
  await send('Emulation.setDeviceMetricsOverride',{width:1200,height:920,deviceScaleFactor:1,mobile:false});
  await evaluate(`${select(other)}.scrollIntoView({block:'start'});window.scrollBy(0,-110)`);
  const shot=await send('Page.captureScreenshot',{format:'png'});
  await writeFile(join(proof,'own-post-desktop.png'),Buffer.from(shot.data,'base64'));
 }
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:820,deviceScaleFactor:1,mobile:false});
 await evaluate(`${select(own)}.scrollIntoView({block:'center'})`);
 assert.ok(await evaluate(`(()=>{const n=${select(own)},a=n.querySelector('aside'),b=n.getBoundingClientRect();return b.left>=0&&b.right<=innerWidth+1&&a.scrollWidth<=a.clientWidth+1&&a.contains(n.querySelector('.own-post-cue'))})()`),'compact rail or author cue overflow');
 if(proof){
  const shot=await send('Page.captureScreenshot',{format:'png'});
  await writeFile(join(proof,'own-post-mobile.png'),Buffer.from(shot.data,'base64'));
 }
 await send('Emulation.clearDeviceMetricsOverride');
 // A direct legacy owner reply can be marked done; once actually presented,
 // its folded header must retain the same own-author cue.
 await evaluate(`${select(own)}.querySelector('.post-body').scrollIntoView({block:'center'})`);
 await waitDOM(`fetch !== undefined && ${select(own)}`,'owner reply not available');
 await submit(target+'/posts/'+direct.id+'/done',{done:'1'});
 await send('Page.navigate',{url:base+target});
 await waitDOM(`${select(own)}?.matches('details.own-post')&&${select(own)}.querySelector('summary .own-post-cue')?.textContent==='You'`,'folded own reply lost cue');
 await evaluate(`${select(own)}.open=true`);
 assert.equal(await evaluate(`${select(own)}.querySelector('article.post.own-post aside .own-post-cue').textContent`),'You');
 if(path){
  await send('Page.navigate',{url:base+path});
  await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'",'could not restore parent browser fixture');
 }
 console.log('Native own-author emphasis, deceptive agent name, attributed summary, compact rail and folded cue passed');
}

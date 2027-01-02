import assert from 'node:assert/strict';
import {mkdir,writeFile} from 'node:fs/promises';
import {join} from 'node:path';

// Use a real authenticated MCP agent to author choices and real owner clicks
// to execute them. No hidden simulated action, rendered fixture or HTTP spoof.
export async function testCommentChoicesBrowser({base,path='/',send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/agents'});
 await submit('/agents',{name:'Decision browser agent',tags:'pilot:decision',permission:'write'});
 await waitDOM("Boolean(document.querySelector('.important textarea[readonly]'))",'choice agent grant missing');
 const token=await evaluate("document.querySelector('.important textarea[readonly]').value");
 let rpcID=0;
 const call=async(name,args)=>{
  const r=await fetch(base+'/mcp',{method:'POST',headers:{Authorization:'Bearer '+token,'Content-Type':'application/json',Accept:'application/json, text/event-stream','MCP-Protocol-Version':'2025-06-18'},body:JSON.stringify({jsonrpc:'2.0',id:++rpcID,method:'tools/call',params:{name,arguments:args}})});
  assert.equal(r.status,200);
  const result=await r.json();assert.ok(!result.error&&!result.result?.isError,JSON.stringify(result));
  return result.result.structuredContent;
 };
 const definitions=[
  {id:'forward',label:'Use forward merges',response:'Keep the reviewed commits.',then:{resolve:true,route:'assigned_agent'}},
  {id:'rebase',label:'Use true rebase',response:'Rebase the reviewed commits.',then:{resolve:true,route:'assigned_agent'}}
 ];
 const fixture=async name=>{
  const card=await call('wall_upsert_card',{title:name,namespace:'pilot:decision',external_id:name,tags:['pilot:decision'],next_actor:'assigned_agent',initial_kind:'information',initial_post:'Ordinary context only'});
  const post=await call('wall_append_post',{id:card.id,event_id:name,body:'Decision needed: choose the branch strategy.',kind:'action',next_actor:'owner',expected_revision:card.revision,response_choices:definitions});
  return {card,post,target:'/cards/'+card.id,selector:'#post-'+post.id};
 };
 const direct=await fixture('Native direct decision');
 await send('Page.navigate',{url:base+direct.target});
 await waitDOM("document.querySelector('[data-choice-id=forward] form [name=choice_mode][value=default]') && document.querySelector('#reply[data-enhanced]')",'default choice form missing');
 assert.equal(await evaluate("document.querySelectorAll('[data-choice-id]').length"),2);
 assert.ok(await evaluate("document.querySelector('[data-choice-id=forward]').textContent.includes('Keep the reviewed commits.')&&document.querySelector('[data-choice-id=forward]').textContent.includes('send to assigned agent')"));
 const proof=process.env.WALL_COMMENT_CHOICE_SCREENSHOT_DIR;
 if(proof){
  await mkdir(proof,{recursive:true});
  await send('Emulation.setDeviceMetricsOverride',{width:1200,height:920,deviceScaleFactor:1,mobile:false});
  await evaluate("document.querySelector('.comment-response-choices').scrollIntoView({block:'center'})");
  const shot=await send('Page.captureScreenshot',{format:'png'});
  await writeFile(join(proof,'comment-choice-defaults.png'),Buffer.from(shot.data,'base64'));
 }
 await evaluate("document.querySelector('[data-choice-id=forward] form button').click()");
 await waitDOM("document.querySelector('.comment-choice-receipt')&&document.body.textContent.includes('Keep the reviewed commits.')",'direct response receipt missing');
 const first=await call('wall_get_card',{id:direct.card.id});
 assert.equal(first.card.status,'inbox');
 assert.equal(first.card.next_actor,'assigned_agent');
 assert.equal(first.posts.length,3);
 const firstSource=first.posts.find(p=>p.id===direct.post.id), firstResponse=first.posts.find(p=>p.id===firstSource.response_event.response_post_id);
 assert.ok(firstSource.done&&firstResponse.actor==='owner'&&firstResponse.body===definitions[0].response);
 assert.equal(firstSource.response_event.event_id,`comment:${firstSource.id}:action:forward`);

 const edited=await fixture('Native edited decision');
 await send('Page.navigate',{url:base+edited.target});
 await waitDOM("document.querySelector('[data-choice-id=rebase] details[data-dialog-editor]>summary')&&document.querySelector('#reply[data-enhanced]')",'choice inspect missing');
 await evaluate("document.querySelector('[data-choice-id=rebase] details[data-dialog-editor]>summary').click()");
 await waitDOM("document.querySelector('dialog:modal form[data-response-choice] textarea')",'choice editor not a modal');
 assert.ok(await evaluate("document.querySelector('dialog:modal').textContent.includes('this invocation only')&&document.querySelector('dialog:modal').textContent.includes('When Comment(')"));
 await evaluate("document.querySelector('dialog:modal textarea').value='Unsaved discarded edit';document.querySelector('dialog:modal .dialog-close').click()");
 await waitDOM("!document.querySelector('dialog:modal')",'choice cancel failed');
 assert.equal((await call('wall_get_card',{id:edited.card.id})).posts.length,2);
 await evaluate("document.querySelector('[data-choice-id=rebase] details[data-dialog-editor]>summary').click()");
 await waitDOM("document.querySelector('dialog:modal textarea')?.value==='Rebase the reviewed commits.'",'cancel changed stored default');
 await evaluate(`(()=>{const f=document.querySelector('dialog:modal form[data-response-choice]');f.elements.response.value='Keep the branch for further review.';f.elements.response.dispatchEvent(new Event('input',{bubbles:true}));f.elements.resolve.checked=false;f.elements.route.value='owner';f.elements.route.dispatchEvent(new Event('change',{bubbles:true}));})()`);
 assert.ok(await evaluate("document.querySelector('dialog:modal [data-response-choice-preview]').textContent.includes('Leave this decision open; keep in owner queue')"),'edited Then preview mismatch');
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:820,deviceScaleFactor:1,mobile:false});
 assert.ok(await evaluate("(()=>{const d=document.querySelector('dialog:modal'),r=d.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1&&d.scrollWidth<=d.clientWidth+1})()"),'choice dialog overflow on mobile');
 if(proof){
  const shot=await send('Page.captureScreenshot',{format:'png'});
  await writeFile(join(proof,'comment-choice-edit-mobile.png'),Buffer.from(shot.data,'base64'));
 }
 await send('Emulation.clearDeviceMetricsOverride');
 await evaluate("document.querySelector('dialog:modal form[data-response-choice] button[type=submit]').click()");
 await waitDOM("!document.querySelector('dialog:modal')&&document.querySelector('.comment-choice-receipt')&&document.body.textContent.includes('Keep the branch for further review.')",'edited choice receipt missing');
 const second=await call('wall_get_card',{id:edited.card.id});
 assert.equal(second.card.next_actor,'owner');
 assert.equal(second.posts.length,3);
 const source=second.posts.find(p=>p.id===edited.post.id), response=second.posts.find(p=>p.id===source.response_event.response_post_id);
 assert.ok(!source.done&&source.response_event.edited&&!source.response_event.then.resolve&&source.response_event.then.route==='owner');
 assert.equal(source.response_choices.find(x=>x.id==='rebase').response,definitions[1].response);
 assert.equal(response.actor,'owner');assert.equal(response.body,'Keep the branch for further review.');
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'",'return after choice fixture failed');
 console.log('Native MCP-authored response buttons, direct click, modal cancel/edit/execute, immutable defaults and owner-attributed receipt passed');
}

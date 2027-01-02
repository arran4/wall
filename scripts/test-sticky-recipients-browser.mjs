import assert from 'node:assert/strict';

export async function testStickyRecipients({base,path,send,evaluate,waitDOM,submit}){
 for(const [name,tags] of [['Routing Alpha','agent:recipient-a'],['Routing Beta','agent:recipient-b'],['Routing Gamma','agent:recipient-c'],['Routing Delta','agent:recipient-a']]){
  await send('Page.navigate',{url:base+'/agents'});
  await waitDOM("document.querySelector('form[action=\"/agents\"]')",'routing writer registration missing');
  await submit('/agents',{name,tags,permission:'write'});
  await waitDOM("document.body.textContent.includes('Copy this direct bearer token now')",'routing writer registration failed');
 }
 const ids=[];
 for(const [title,tags] of [['Recipient A','agent:recipient-a'],['Recipient B','agent:recipient-b'],['Recipient C','agent:recipient-c'],['Recipient D','']]){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('form[action=\"/cards\"]')",'routing capture missing');
  await submit('/cards',{title,tags,labels:'recipient-fixture',body:'Synthetic routing check',post_kind:'information'});
  await waitDOM('document.querySelector("h1")?.textContent==='+JSON.stringify(title),'routing fixture missing');
  ids.push(await evaluate('location.pathname'));
 }
 const [a,b,c,d]=ids;
 const q='=AND(Label("recipient-fixture"),Status(inbox)) OrderBy(title,asc)';
 await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(q)});
 await waitDOM("document.querySelector('a[href="+JSON.stringify(a)+"]')",'routing search missing');
 await evaluate("document.querySelector('a[href="+JSON.stringify(a)+"]').click()");
 await waitDOM('location.pathname==='+JSON.stringify(a)+"&&document.querySelector('#reply[data-enhanced=true]')",'routing contextual footer missing');
 const choose=async(agent,nav,reply)=>{
  await evaluate(`(()=>{const f=document.querySelector('#reply form'),t=document.querySelector('[data-with-reply]');if(t.checked!==${reply})t.click();f.elements.reply_disposition.value='queue_agent';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_agent.value=${JSON.stringify(agent)};f.elements.reply_agent.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value=${JSON.stringify(nav)};f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));})()`);
 };
 await choose('first_available','next',false);
 await evaluate("document.querySelector('[data-options-submit]').click()");
 await waitDOM('location.pathname==='+JSON.stringify(b)+"&&document.querySelector('#reply form')?.elements.reply_agent.value==='first_available'&&!document.querySelector('[data-disposition-indicator]:not([hidden])')",'generic policy did not survive many-to-one next');
 const named=await evaluate("[...document.querySelector('#reply form').elements.reply_agent.options].find(o=>o.textContent.includes('Routing Beta')).value");
 await choose(named,'next',true);
 await evaluate("document.querySelector('#reply form').elements.body.value='Verified named send';document.querySelector('#reply form').requestSubmit()");
 await waitDOM('location.pathname==='+JSON.stringify(c)+"&&document.querySelector('[data-disposition-indicator]:not([hidden])')?.textContent.includes('Saved recipient unavailable')",'named choice failed to signal unavailable on different card');
 assert.equal(await evaluate("document.querySelector('#reply form').elements.reply_disposition.value"),"unchanged","unavailable name did not have explicit safe effective fallback");
 assert.ok(await evaluate("document.querySelector('[data-lock-label]').textContent.includes('Send')&&!document.querySelector('[data-reply-submit]').disabled"),"fallback overwrote saved named route");
 assert.equal(await evaluate("document.querySelector('[data-reply-agent-picker]').hidden"),false,'recipient reselection hidden');
 await choose('first_available','bottom',false);
 await evaluate("document.querySelector('[data-options-submit]').click()");
 await waitDOM('location.pathname==='+JSON.stringify(d)+"&&document.querySelector('[data-disposition-indicator]:not([hidden])')?.textContent.includes('No eligible')",'generic policy failed to reach empty live bottom');
 assert.ok(await evaluate("document.querySelector('#reply form').elements.reply_disposition.value==='unchanged'&&!document.querySelector('[data-options-submit]').disabled&&document.querySelector('[data-lock-label]').textContent.includes('Send')"),"empty recipient fallback overwrote remembered request");
 await evaluate("(()=>{const f=document.querySelector('#reply form');f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));})()");
 assert.equal(await evaluate("document.querySelector('[data-options-submit]').disabled"),false,'explicit None could not clear unavailable policy');
 // Card B was sent to its named writer. Verify context changes both modes
 // through the real footer; a move without comment must not manufacture one.
 await send('Page.navigate',{url:base+b});
 await waitDOM("document.querySelector('#reply[data-enhanced=true]')&&document.querySelector('[data-next-actor=assigned_agent]')",'agent-queued fixture missing');
 const pickContext=async(disposition,reply)=>{
  await evaluate(`(()=>{const f=document.querySelector('#reply form'),t=document.querySelector('[data-with-reply]');if(t.checked!==${reply})t.click();f.elements.reply_disposition.value=${JSON.stringify(disposition)};f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='stay';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));})()`);
 };
 assert.equal(await evaluate("document.querySelector('#reply option[value=queue_owner]').textContent"),"Move to my queue");
 assert.equal(await evaluate("document.querySelector('#reply option[value=queue_agent]').textContent"),"Keep in current agent queue");
 await pickContext("queue_owner",true);
 await evaluate("document.querySelector('#reply form').elements.body.value='Owner will handle this';document.querySelector('#reply form').requestSubmit()");
 await waitDOM("document.querySelector('[data-next-actor=owner]')&&document.body.textContent.includes('Owner will handle this')&&document.querySelector('#reply option[value=queue_owner]')?.textContent==='Keep in my queue'",'reply and owner route did not commit together');
 const count=await evaluate("document.querySelectorAll('.thread [id^=post-]').length");
 await choose(named,'stay',false);
 await evaluate("document.querySelector('[data-options-submit]').click()");
 await waitDOM("document.querySelector('[data-next-actor=assigned_agent]')&&document.querySelector('#reply option[value=queue_owner]')?.textContent==='Move to my queue'",'standalone agent route failed');
 await pickContext("queue_owner",false);
 await evaluate("document.querySelector('[data-options-submit]').click()");
 await waitDOM("document.querySelector('[data-next-actor=owner]')&&document.querySelector('#reply option[value=queue_owner]')?.textContent==='Keep in my queue'",'standalone owner route failed');
 assert.equal(await evaluate("document.querySelectorAll('.thread [id^=post-]').length"),count,'standalone route manufactured a comment');
 await pickContext("queue_none",false);
 await evaluate("document.querySelector('[data-options-submit]').click()");
 await waitDOM("document.querySelector('[data-next-actor=none]')&&document.querySelector('#reply option[value=queue_none]')?.textContent==='Keep no pending action'",'explicit no-pending route failed');
 assert.equal(await evaluate("document.querySelectorAll('.thread [id^=post-]').length"),count,'no-pending route manufactured a comment');
 await send('Page.navigate',{url:base+path});
 await waitDOM('location.pathname==='+JSON.stringify(path)+"&&document.readyState==='complete'",'routing fixture restore failed');
}

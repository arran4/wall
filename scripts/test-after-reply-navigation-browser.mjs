import assert from 'node:assert/strict';

export async function testAfterReplyNavigation({base,path,send,evaluate,waitDOM,submit}){
 const ids=[];
 for(const title of ["Nav244 A","Nav244 B","Nav244 C"]){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete' && document.querySelector('form[action=\"/cards\"]')",'reply navigation capture missing');
  await submit('/cards',{title,body:"Navigation fixture",labels:"nav-fixture-244",post_kind:"information"});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify(title),'reply navigation fixture missing');
  ids.push(await evaluate("location.pathname"));
 }
 const [a,b,c]=ids;
 const search='=AND(Label("nav-fixture-244"),Status(inbox)) OrderBy(title,asc)';
 const open=async (destination,query=search)=>{
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(query)});
  await waitDOM("document.querySelector('a[href="+JSON.stringify(destination)+"]')&&document.querySelector('input[name=q]').value==="+JSON.stringify(query),'captured navigation search missing');
  await evaluate("document.querySelector('a[href="+JSON.stringify(destination)+"]').click()");
  await waitDOM("location.pathname==="+JSON.stringify(destination)+"&&document.querySelector('#reply form')?.elements.origin.value",'card lost current search context');
 };
 // Live boundary modes work in Options without a mutation and do not
 // bounce away when the selected card is still the boundary.
 const chooseBoundary=async (mode,expected)=>{
  await evaluate(`(()=>{const f=document.querySelector('#reply form');const t=document.querySelector('[data-with-reply]');if(t.checked)t.click();f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value=${JSON.stringify(mode)};f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()`);
  await waitDOM(`location.pathname===${JSON.stringify(expected)}&&location.search===''&&!document.querySelector('#reply form')?.dataset.optionSubmitting`,'live boundary did not reach the expected clean card');
 };
 const updatedSearch='=AND(Label("nav-fixture-244"),Status(inbox)) OrderBy(updated,desc)';
 await open(b,updatedSearch);
 await chooseBoundary('top',c);
 await chooseBoundary('bottom',a);
 await chooseBoundary('bottom',a);
 await open(b);
 await chooseBoundary('top',a);
 await chooseBoundary('bottom',c);
 await chooseBoundary('bottom',c);
 await open(b);
 await evaluate("(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));f.elements.body.value='Verified complete; advance';f.elements.reply_disposition.value='complete';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
 await waitDOM("document.querySelector('[data-reply-submit]').textContent==='Reply, close card & next'",'combined reply action label missing');
 // The operation is routed only after a valid save receipt.
 await evaluate("document.querySelector('#reply form').requestSubmit()");
 await waitDOM("location.pathname==="+JSON.stringify(c)+"&&document.querySelector('h1')?.textContent==='Nav244 C'&&!new URL(location.href).searchParams.has('origin')",'close-and-next did not preserve clean contextual navigation');
 await open(a);
 const preview=async()=>{
  await evaluate("(()=>{const f=document.querySelector('#reply form');const t=document.querySelector('[data-with-reply]');if(t.checked)t.click();f.elements.reply_disposition.value='schedule';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));f.elements.due_preset.value='custom';f.elements.due_preset.dispatchEvent(new Event('change',{bubbles:true}));f.elements.due_local.value='2035-01-02T14:37';f.elements.return_actor.value='owner';document.querySelector('[data-options-submit]').click()})()");
  await waitDOM("document.querySelector('[data-reply-schedule-confirm]:not([hidden])')&&document.querySelector('[data-options-submit]').textContent==='Snooze & next'&&location.pathname==="+JSON.stringify(a),'preview moved before timer receipt');
 };
 await preview();
 await evaluate("document.querySelector('[data-reply-schedule-edit]').click()");
 await waitDOM("!document.querySelector('#reply form').elements.reply_schedule_token.value&&location.pathname==="+JSON.stringify(a)+"&&document.querySelector('.state-pill.inbox')",'cancelling schedule preview mutated or navigated');
 await preview();
 await evaluate("document.querySelector('[data-options-submit]').click()");
 await waitDOM("location.pathname==="+JSON.stringify(c)+"&&document.querySelector('h1')?.textContent==='Nav244 C'",'Snooze & next did not wait for actual timer receipt');
 await send('Page.navigate',{url:base+a});
 await waitDOM("document.querySelector('.state-pill.scheduled')",'Snooze & next did not persist timer');
 assert.ok(await evaluate("document.querySelector('[data-wall-frame=wake-display]')?.textContent.includes('2035-01-02')"));
 // With one remaining result the live top stays on it. Closing it and
 // selecting bottom returns the same now-empty search, not another queue.
 await open(c);
 await chooseBoundary('top',c);
 await evaluate("(()=>{const f=document.querySelector('#reply form');const t=document.querySelector('[data-with-reply]');if(t.checked)t.click();f.elements.reply_disposition.value='complete';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='bottom';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()");
 await waitDOM("location.pathname==='/'&&new URL(location.href).searchParams.get('q')==="+JSON.stringify(search),'empty live boundary did not return to the same search');
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'",'failed to restore native fixture page');
}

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
 const open=async destination=>{
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(search)});
  await waitDOM("document.querySelector('a[href="+JSON.stringify(destination)+"]')&&document.querySelector('input[name=q]').value==="+JSON.stringify(search),'captured navigation search missing');
  await evaluate("document.querySelector('a[href="+JSON.stringify(destination)+"]').click()");
  await waitDOM("location.pathname==="+JSON.stringify(destination)+"&&document.querySelector('#reply form')?.elements.origin.value",'card lost current search context');
 };
 await open(b);
 await evaluate("(()=>{const f=document.querySelector('#reply form');f.closest('details').open=true;f.elements.body.value='Verified complete; advance';f.elements.reply_disposition.value='complete';f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
 await waitDOM("document.querySelector('[data-reply-submit]').textContent==='Reply, close card & next'",'combined reply action label missing');
 // The operation is routed only after a valid save receipt.
 await evaluate("document.querySelector('#reply form').requestSubmit()");
 await waitDOM("location.pathname==="+JSON.stringify(c)+"&&document.querySelector('h1')?.textContent==='Nav244 C'&&!new URL(location.href).searchParams.has('origin')",'close-and-next did not preserve clean contextual navigation');
 await open(a);
 const preview=async()=>{
  await evaluate("document.querySelector('.footer-menu').open=true;document.querySelector('[data-snooze-next]').click()");
  await waitDOM("document.querySelector('[data-status-editor][open] [data-route-schedule]:not([hidden]) form[data-schedule-preview]')?.elements.schedule_navigation.value==='next'",'footer Snooze & next did not reuse shared preview');
  await submit(a+'/schedule/preview',{due_preset:'custom',due_local:'2035-01-02T14:37',return_status:'inbox',return_actor:'owner'});
  await waitDOM("document.querySelector('[data-schedule-confirm] button')?.textContent==='Snooze & next'&&location.pathname==="+JSON.stringify(a),'preview moved before timer receipt');
 };
 await preview();
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await waitDOM("!document.querySelector('[data-status-editor][open]')&&location.pathname==="+JSON.stringify(a)+"&&document.querySelector('.state-pill.inbox')",'cancelling schedule preview mutated or navigated');
 await preview();
 await submit(a+'/schedule',{});
 await waitDOM("location.pathname==="+JSON.stringify(c)+"&&document.querySelector('h1')?.textContent==='Nav244 C'",'Snooze & next did not wait for actual timer receipt');
 await send('Page.navigate',{url:base+a});
 await waitDOM("document.querySelector('.state-pill.scheduled')",'Snooze & next did not persist timer');
 assert.ok(await evaluate("document.querySelector('[data-wall-frame=wake-display]')?.textContent.includes('2035-01-02')"));
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'",'failed to restore native fixture page');
}

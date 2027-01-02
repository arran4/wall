import assert from 'node:assert/strict';

// Compact shared Options | Reply, no global server preference. Verify the
// actual CLI browser frame, sticky/override/replay, draft and context safety.
export async function testClosedCardBrowser({base,path,send,evaluate,waitDOM,submit}){
 const cards={};
 for(const suffix of ['A','B','C','D','E']){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'options capture missing');
  await submit('/cards',{title:'Options fixture '+suffix,body:'Synthetic context only',post_kind:'information'});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify('Options fixture '+suffix),'options fixture missing');
  cards[suffix]=await evaluate('location.pathname');
 }
 const queue='/?'+new URLSearchParams({q:'=Text("Options fixture") Status(inbox) OrderBy(title,asc)'});
 async function open(suffix){
  await send('Page.navigate',{url:base+queue});
  await waitDOM("document.querySelector('a[href="+JSON.stringify(cards[suffix])+"]')",'options queue missing');
  await evaluate("document.querySelector('a[href="+JSON.stringify(cards[suffix])+"]').click()");
  await waitDOM("location.pathname==="+JSON.stringify(cards[suffix])+"&&document.querySelector('#reply[data-enhanced]')",'options origin missing');
 }
 const choose=async(disposition,navigation)=>evaluate(`(()=>{
  const f=document.querySelector('#reply form'),choice=${JSON.stringify(disposition)},close=f.querySelector('[data-compose-close]');
  if(choice==='complete'){if(!close.checked)close.click()}
  else {if(close.checked)close.click();const route=[...f.querySelectorAll('input[name=compose_route]')].find(r=>r.value===choice);if(!route.checked)route.click()}
  f.elements.reply_navigation.value=${JSON.stringify(navigation)};
  f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));return true
 })()`);
 const commit=()=>evaluate("((t)=>{if(t.checked)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('[data-options-submit]').click()");
 const check=async(suffix,value)=>waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify('Options fixture '+suffix)+"&&document.querySelector('#reply form')?.elements.reply_disposition.value==="+JSON.stringify(value),'choice or navigation mismatch '+suffix+' '+value);
 await open('A');
 await check('A','unchanged');
 assert.ok(await evaluate("document.querySelector('[data-with-reply]').checked&&!document.querySelector('[data-footer-reply-panel]').hidden&&document.querySelector('[data-composed-actions]').getClientRects().length>0&&document.querySelector('[data-compose-close]').getClientRects().length>0&&document.querySelector('input[name=compose_route][value=unchanged]').checked&&document.querySelector('select[name=reply_disposition]').getClientRects().length===0&&document.querySelector('select[name=reply_navigation]').getClientRects().length>0"));
 // Native checkbox toggles by Space; the shared editor and footer remain stable.
 await evaluate("document.querySelector('[data-with-reply]').focus()");
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',windowsVirtualKeyCode:32});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32});
 await waitDOM("!document.querySelector('[data-with-reply]').checked&&document.querySelector('[data-footer-reply-panel]').hidden",'keyboard uncheck failed');
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:' ',code:'Space',windowsVirtualKeyCode:32});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:' ',code:'Space',windowsVirtualKeyCode:32});
 await waitDOM("document.querySelector('#reply').dataset.footerMode==='reply'&&!document.querySelector('[data-footer-reply-panel]').hidden",'keyboard Reply failed');
 await evaluate("(()=>{const f=document.querySelector('#reply form');window.optionsDraft=f;f.elements.body.value='Unsent options draft';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));return true})()");
 await choose('complete','next');
 await evaluate("((t)=>{if(t.checked!==false)t.click()})(document.querySelector('[data-with-reply]'))");
 assert.ok(await evaluate("document.querySelector('[data-options-submit]').textContent==='Close card & next'&&document.querySelector('[data-lock-label]').textContent.includes('Close')"));
 await evaluate("window.confirm=()=>false;document.querySelector('[data-options-submit]').click();window.confirm=()=>true");
 assert.ok(await evaluate("document.querySelector('#reply form')===window.optionsDraft&&window.optionsDraft.elements.body.value==='Unsent options draft'&&document.querySelector('.state-pill.inbox')"));
 // Override None once while Close remains remembered. No reply or close is
 // committed on the first card; the next card restores the remembered disposition.
 await evaluate("document.querySelector('[data-action-once]').click()");
 await choose('unchanged','next');
 assert.ok(await evaluate("document.querySelector('[data-action-once]').checked&&document.querySelector('[data-lock-label]').textContent.includes('Close')"));
 await commit();await check('B','complete');
 assert.ok(await evaluate("!document.querySelector('[data-action-once]').checked"));
 // Toggle on/off must preserve remembered choice; switching tabs must not
 // discard the temporary value. Explicitly choose close for this action.
 await evaluate("document.querySelector('[data-action-once]').click()");
 await choose('unchanged','next');
 await evaluate("document.querySelector('[data-action-once]').click()");
 await check('B','complete');
 await evaluate("document.querySelector('[data-action-once]').click()");
 // Actual response is lost after an Options close commits. Retry exactly.
 await evaluate(`(()=>{const t=document.querySelector('[data-with-reply]');if(t.checked)t.click();window.oldOptionsFetch=window.fetch;window.fetch=async(...args)=>{if(args[1]?.headers?.['X-Wall-Options']==='1'){window.fetch=window.oldOptionsFetch;const r=await window.oldOptionsFetch(...args);if(r.status!==204)throw Error('fixture did not commit');throw Error('synthetic lost Options receipt')}return window.oldOptionsFetch(...args)};document.querySelector('[data-options-submit]').click();return true})()`);
 await waitDOM("document.querySelector('[data-option-error]').textContent.includes('synthetic lost Options receipt')&&document.querySelector('[data-options-submit]').textContent.includes('Retry')",'lost options receipt did not retain exact retry');
 assert.equal(await evaluate('location.pathname'),cards.B);
 assert.ok(await evaluate("document.querySelector('[data-action-once]').checked"));
 await commit();await check('C','complete');
 // Reply tab uses the same remembered disposition and navigation, posts atomically;
 // standalone close did not create a comment.
 await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));const f=document.querySelector('#reply form');f.elements.body.value='Verified close from shared Reply';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));");
 assert.ok(await evaluate("document.querySelector('[data-reply-submit]').textContent==='Reply, close card & next'"));
 await evaluate("document.querySelector('[data-reply-submit]').click()");
 await check('D','complete');
 const inspect=async suffix=>{const r=await send('Runtime.evaluate',{expression:`fetch(${JSON.stringify(cards[suffix])}).then(r=>r.text()).then(h=>{const d=new DOMParser().parseFromString(h,'text/html');return {closed:d.querySelector('.state-pill.done')!==null,posts:d.querySelectorAll('.thread > [id^=post-]').length}})`,awaitPromise:true,returnByValue:true});return r.result.value};
 assert.deepEqual(await inspect('B'),{closed:true,posts:1});assert.deepEqual(await inspect('C'),{closed:true,posts:2});assert.deepEqual(await inspect('A'),{closed:false,posts:1});
 // A one-shot override belongs to the current card, even if we navigate
 // without posting. Reload the same card, then open another from the same query.
 await evaluate("document.querySelector('[data-action-once]').click()");
 await choose('unchanged','next');
 assert.ok(await evaluate("document.querySelector('[data-action-once]').checked"));
 await evaluate("window.footerReloadProbe=true");
 await send('Page.reload');
 await waitDOM("!window.footerReloadProbe&&document.querySelector('#reply[data-enhanced]')&&document.querySelector('[data-action-once]').checked&&document.querySelector('#reply form').elements.reply_disposition.value==='unchanged'",'same card override lost on reload');
 async function viaQueue(suffix){
  await evaluate("document.querySelector('.footer-actions > a[data-nav]').click()");
  await waitDOM("document.querySelector('a[href="+JSON.stringify(cards[suffix])+"]')",'same-session queue missing');
  await evaluate("document.querySelector('a[href="+JSON.stringify(cards[suffix])+"]').click()");
  await check(suffix,'complete');
  assert.ok(await evaluate("!document.querySelector('[data-action-once]').checked"));
 }
 await viaQueue('A');
 await viaQueue('D');
 // Previous and Back are distinct; a new search clears the remembered choice. No ordinary
 // history navigation can close another card.

 await choose('unchanged','previous');await commit();await check('A','unchanged');
 assert.ok(await evaluate("document.querySelector('#reply form').elements.body.value==='Unsent options draft'"));
 await send('Page.navigate',{url:base+cards.E});
 await waitDOM("document.querySelector('#reply[data-enhanced]')&&document.querySelector('h1')?.textContent==='Options fixture E'&&document.querySelector('[data-lock-label]').textContent==='Session default: automatic'",'remembered choice escaped its search context');
 // Small viewport and unavailable directed navigation remain contained.
 await send('Emulation.setDeviceMetricsOverride',{width:360,height:720,deviceScaleFactor:1,mobile:true});
 await waitDOM("innerWidth===360&&document.querySelector('#reply').getBoundingClientRect().right<=innerWidth",'compact footer overflows viewport');
 await send('Emulation.clearDeviceMetricsOverride');
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.querySelector('#reply[data-enhanced]')",'fixture return failed');
 console.log('Native Options/Reply shared action, keyboard, draft/cancel, sticky defaults and one-shot overrides, exact lost receipt replay, context isolation and mobile passed');
}

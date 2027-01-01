import assert from 'node:assert/strict';

export async function testAtomicSupersede({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'replacement capture missing');
 await submit('/cards',{title:'Atomic replacement fixture',body:'Old procedure alpha',post_kind:'action'});
 await waitDOM("document.querySelector('h1')?.textContent==='Atomic replacement fixture'&&document.querySelector('[data-comment-resolution-open]')",'replacement fixture missing');
 const first=await evaluate("Number(document.querySelector('[data-comment-resolution-open]').closest('[id^=post-]').id.slice(5))");
 await evaluate("document.querySelector('[data-comment-resolution-open]').click()");
 await waitDOM("document.querySelector('[data-comment-menu][open] [data-supersede-picker]')&&document.activeElement.matches('[data-comment-resolution-first]')&&!document.querySelector('[data-comment-role-editor][open]')",'state control did not open resolution menu');
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await waitDOM("!document.querySelector('[data-comment-menu][open]')&&document.activeElement.matches('[data-comment-resolution-open]')",'resolution menu did not restore focus');
 const cardPath=await evaluate('location.pathname');
 await submit(cardPath+'/posts',{body:'Old procedure beta',post_kind:'action',reply_disposition:'unchanged',reply_navigation:'stay'});
 await waitDOM("document.querySelectorAll('[data-supersede-reply-add]').length===2",'missing action suggestions');
 const ids=await evaluate("Array.from(document.querySelectorAll('[data-supersede-reply-add]'),b=>Number(b.dataset.supersedeReplyAdd))");
 assert.ok(ids.includes(first));
 await evaluate("(()=>{const f=document.querySelector('#reply form');f.querySelector('[data-supersede-reply]').open=true;for(const b of f.querySelectorAll('[data-supersede-reply-add]'))b.click();f.elements.supersede_reason.value='Corrected equivalent procedure';f.elements.supersede_reason.dispatchEvent(new Event('input',{bubbles:true}));f.elements.body.value='New replacement procedure';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));return f.elements.post_kind.value})()").then(v=>assert.equal(v,'action'));
 assert.equal(await evaluate("document.querySelectorAll('[data-supersede-reply-add][aria-pressed=true]').length"),2);
 // Switching to options does not clear the draft or resolve any action.
 await evaluate("document.querySelector('[data-with-reply]').click();document.querySelector('[data-with-reply]').click()");
 assert.equal(await evaluate("document.querySelector('#reply form').elements.supersedes_post_ids.value.split(',').length"),2);
 assert.equal(await evaluate("document.querySelector('#reply form').elements.supersede_reason.value"),'Corrected equivalent procedure');
 await evaluate("(()=>{const f=document.querySelector('#reply form');f.elements.reply_disposition.value='unchanged';f.elements.reply_navigation.value='stay';f.requestSubmit()})()");
 await waitDOM("document.body.textContent.includes('New replacement procedure')&&document.querySelectorAll('.comment-resolution-state.resolved').length===2&&document.querySelectorAll('.comment-resolution-state.open').length===1",'atomic supersession failed');
 for(const id of ids){
  assert.equal(await evaluate("document.querySelector('#post-"+id+" [data-comment-resolution-open]').textContent"),'Superseded');
  assert.ok(await evaluate("document.querySelector('#post-"+id+" .comment-resolution a')?.textContent.includes('Replacement #')"));
 }
 assert.equal(await evaluate("document.querySelector('#reply form').elements.supersedes_post_ids.value"),'');
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'&&document.querySelector('#reply')",'replacement fixture return failed');
 console.log('Native task resolution shortcut, multi-action supersession, mode draft retention and atomic replacement links passed');
}

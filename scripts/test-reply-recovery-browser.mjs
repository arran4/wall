import assert from 'node:assert/strict';

// Real server and real browser: no synthetic 409s. Only the lost HTTP
// acknowledgment is simulated, after the actual server has committed.
export async function testReplyRecoveryBrowser({base,send,evaluate,waitDOM,submit}){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('form[action=\"/cards\"] .chip-editor')",'reply recovery capture form missing');
  await evaluate("document.querySelector('form[action=\"/cards\"]').closest('details').open=true");
  await submit('/cards',{title:'Reply recovery fixture',body:'Only starting context',post_kind:'information'});
  await waitDOM("location.pathname.startsWith('/cards/')&&document.querySelector('#reply form')",'fixture missing');
  const path=await evaluate('location.pathname');
  await evaluate(`(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));window.protectedReply=f;window.protectedReplyRev=f.elements.reply_revision.value;window.staleReplyEvent=f.elements.reply_event.value;window.staleReplyCount=document.querySelectorAll('.thread > [id^=post-]').length;f.elements.body.value='Unsaved synthetic reply';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));const d=new DataTransfer();d.items.add(new File(['stale draft proof'],'recovery.txt',{type:'text/plain'}));f.elements.body.setSelectionRange(f.elements.body.value.length,f.elements.body.value.length);f.elements.body.dispatchEvent(new ClipboardEvent('paste',{clipboardData:d,bubbles:true,cancelable:true}));f.elements.reply_disposition.value='complete';f.elements.reply_navigation.value='stay';return true})()`);
  const change=await send('Runtime.evaluate',{expression:`(async()=>{const f=window.protectedReply,card=document.querySelector('main[data-wall]').dataset.card;return (await fetch('/cards/'+card+'/update',{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,expected_revision:f.elements.reply_revision.value,title:'Updated title'})})).ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(change.result.value,true);
  await waitDOM("document.getElementById('updates').textContent.includes('Apply update')",'card edit did not leave stale draft');
  await evaluate("window.protectedReply.requestSubmit()");
  await waitDOM("document.querySelector('[data-reply-error]').textContent.includes('card changed before this reply saved')&&!window.protectedReply.dataset.replySubmitting",'real stale reply conflict was not reported');
  // Distinguish the second response from the first still-visible error,
  // particularly when a multipart attachment stages asynchronously.
  await evaluate("document.querySelector('[data-reply-error]').textContent='';window.protectedReply.requestSubmit()");
  await waitDOM("document.querySelector('[data-reply-error]').textContent.includes('card changed before this reply saved')&&!window.protectedReply.dataset.replySubmitting&&!window.protectedReply.dataset.uploading",'stale reply retry not retained');
  await evaluate("document.querySelector('[data-reply-rebase]').click()");
  await waitDOM("document.querySelector('#reply form')!==window.protectedReply&&document.querySelector('[data-reply-draft-status]').textContent.includes('Previous attempt was not saved')",'receipt-checked stale recovery did not reopen current card');
  assert.ok(await evaluate(`(()=>{const f=document.querySelector('#reply form');return f.elements.reply_event.value!==window.staleReplyEvent&&BigInt(f.elements.reply_revision.value)>BigInt(window.protectedReplyRev)&&f.elements.body.value.includes('Unsaved synthetic reply')&&f.elements.attachment.files[0]?.name==='recovery.txt'&&f.elements.reply_disposition.value==='unchanged'&&f.elements.reply_navigation.value==='stay'&&document.querySelectorAll('.thread > [id^=post-]').length===window.staleReplyCount})()`),'stale recovery lost files/text or mutated card');
  await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('#reply form').requestSubmit()");
  await waitDOM("[...document.querySelectorAll('.thread > [id^=post-]')].filter(p=>p.textContent.includes('Unsaved synthetic reply')).length===1&&document.querySelector('#reply textarea').value===''",'reviewed new reply did not save once');
  console.log('PASS native stale reply recovery real 409 twice, preserves draft/files, submits only on explicit retry');
  await evaluate(`(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));f.elements.body.value='Lost receipt proof';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.elements.reply_disposition.value='unchanged';window.originalEvent=f.elements.reply_event.value;window.originalForm=f;window.nativeFetch=window.fetch;window.fetch=async(...args)=>{if(args[1]?.headers?.['X-Wall-Reply']==='1'){window.fetch=window.nativeFetch;const r=await window.nativeFetch(...args);if(r.status!==204)throw Error('fixture commit failed');throw Error('Synthetic lost receipt')}return window.nativeFetch(...args)};f.requestSubmit();return true})()`);
  await waitDOM("document.querySelector('[data-reply-error]').textContent.includes('Synthetic lost receipt')",'lost receipt not preserved');
  await evaluate("document.querySelector('[data-reply-rebase]').click()");
  await waitDOM("document.querySelector('[data-reply-error]').textContent.includes('saved receipt')",'committed lost receipt incorrectly allowed new event');
  assert.ok(await evaluate("window.originalForm===document.querySelector('#reply form')&&window.originalForm.elements.body.value==='Lost receipt proof'&&window.originalForm.elements.reply_event.value===window.originalEvent"));
  await evaluate("window.originalForm.requestSubmit()");
  await waitDOM("[...document.querySelectorAll('.thread > [id^=post-]')].filter(p=>p.textContent.includes('Lost receipt proof')).length===1&&document.querySelector('#reply textarea').value===''",'receipt retry duplicate or failed');
  console.log('PASS native committed lost receipt rejected rebase, original event retry returns exactly one comment');

  // Old event really persists over a full browser refresh, exactly the
  // owner's report. A fresh view must not silently rebase it.
  const old=await evaluate(`(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));f.elements.body.value='Draft restored after refresh';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.elements.reply_disposition.value='complete';return [f.elements.reply_event.value,f.elements.reply_revision.value]})()`);
  const secondChange=await send('Runtime.evaluate',{expression:`(async()=>{const f=document.querySelector('#reply form'),card=document.querySelector('main[data-wall]').dataset.card;return (await fetch('/cards/'+card+'/update',{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,expected_revision:f.elements.reply_revision.value,title:'Updated again'})})).ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(secondChange.result.value,true);
  await waitDOM("document.getElementById('updates').textContent.includes('Apply update')",'second stale fixture missing');
  await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('#reply form').requestSubmit()");
  await waitDOM("document.querySelector('[data-reply-error]').textContent.includes('card changed before this reply saved')&&!document.querySelector('#reply form').dataset.replySubmitting",'stale reply pre-reload missing');
  await send('Page.reload');
  await waitDOM("document.querySelector('#reply form')?.elements.body.value==='Draft restored after refresh'&&document.querySelector('[data-reply-draft-status]').textContent.includes('Previous submission was not confirmed')",'failed attempted draft was not restored after reload');
  assert.deepEqual(await evaluate("(()=>{const f=document.querySelector('#reply form');return [f.elements.reply_event.value,f.elements.reply_revision.value]})()"),old);
  await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]')); ((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('#reply form').requestSubmit()");
  await waitDOM("document.querySelector('[data-reply-error]').textContent.includes('card changed before this reply saved')&&!document.querySelector('#reply form').dataset.replySubmitting",'stale 409 did not repeat after page reload');
  await evaluate("document.querySelector('[data-reply-refresh]').click()");
  await waitDOM("document.querySelector('[data-reply-error]').textContent.includes('Security token refreshed')",'security token refresh failed');
  assert.deepEqual(await evaluate("(()=>{const f=document.querySelector('#reply form');return [f.elements.reply_event.value,f.elements.reply_revision.value]})()"),old);
  await evaluate("document.querySelector('[data-reply-rebase]').click()");
  await waitDOM("document.querySelector('[data-reply-draft-status]').textContent.includes('Previous attempt was not saved')",'reloaded stale draft not recovered');
  assert.equal(await evaluate("document.querySelector('#reply form').elements.reply_disposition.value"),'unchanged');
  await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('#reply form').requestSubmit()");
  await waitDOM("[...document.querySelectorAll('.thread > [id^=post-]')].filter(p=>p.textContent.includes('Draft restored after refresh')).length===1&&document.querySelector('#reply textarea').value===''",'reloaded reply did not save exactly once');
  console.log('PASS native repeated 409 across browser reload and CSRF refresh, receipt-checked rebase preserves draft and new submit once');
}

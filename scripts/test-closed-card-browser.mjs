import assert from 'node:assert/strict';

// Use the actual capture, origin-sorted queue, folded reply and close form.
// The successor's lifecycle remains untouched by navigation.
export async function testClosedCardBrowser({base,path,send,evaluate,waitDOM,submit}){
 for(const title of ['Close fixture A','Close fixture B']){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete' && document.querySelector('form[action=\"/cards\"]')",'close fixture capture missing');
  await submit('/cards',{title,body:'Synthetic context only',post_kind:'information'});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify(title),'close fixture missing');
 }
 const queue='/'+ '?' + new URLSearchParams({q:'=Text("Close fixture") Status(inbox) OrderBy(title,asc)'});
 await send('Page.navigate',{url:base+queue});
 await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.queue')?.textContent.includes('Close fixture A')&&document.querySelector('.queue')?.textContent.includes('Close fixture B')",'close fixture queue missing');
 await evaluate("Array.from(document.querySelectorAll('.queue a[data-nav]')).find(a=>a.textContent==='Close fixture A').click()");
 await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('h1')?.textContent==='Close fixture A'&&document.querySelector('details#reply')",'close fixture A navigation failed');
 const first=await evaluate('location.pathname');
 assert.ok(await evaluate("!document.querySelector('details#reply').open"),'reply opens before requested');
 await evaluate("document.querySelector('.post [data-comment-menu]>summary').click()");
 await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-comment-reply]')",'reply on card action missing');
 await evaluate("document.querySelector('.wall-editor-dialog [data-comment-reply]').click()");
 await waitDOM("document.querySelector('details#reply').open&&document.activeElement.name==='body'",'reply action did not expand and focus composer');
 await evaluate(`(()=>{const f=document.querySelector('#reply form');window.foldProof=f;f.elements.body.value='Unsubmitted folded reply';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('details#reply>summary').click();return true})()`);
 await waitDOM("!document.querySelector('details#reply').open&&window.foldProof.elements.body.value==='Unsubmitted folded reply'",'fold destroyed draft');
 await evaluate(`(()=>{const f=window.foldProof;void fetch(f.action,{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,body:'Information while reply is folded',post_kind:'information'})});return true})()`);
 await waitDOM("document.getElementById('updates').textContent.includes('Apply update')&&window.foldProof===document.querySelector('#reply form')",'live update destroyed folded draft');
 await evaluate("document.querySelector('details#reply>summary').click()");
 assert.ok(await evaluate("window.foldProof.elements.body.value==='Unsubmitted folded reply'&&window.foldProof.elements.reply_disposition.value==='unchanged'"),'reopening lost draft/disposition');
 // Discard only the test draft through a deliberate reload, then close.
 await send('Page.reload',{ignoreCache:true});
 await waitDOM("document.readyState==='complete'&&document.querySelector('#reply textarea').value===''&&document.querySelector('[data-close-next] button')",'fresh close action missing');
 await evaluate("document.querySelector('[data-close-next] button').click()");
 await waitDOM("document.querySelector('h1')?.textContent==='Close fixture B'&&document.querySelector('.state-pill.inbox')",'close did not navigate to eligible next card');
 assert.equal(await evaluate("document.querySelector('.state-pill').classList.contains('done')"),false);
 const firstClosed=await send('Runtime.evaluate',{expression:`fetch(${JSON.stringify(first)}).then(r=>r.text()).then(h=>new DOMParser().parseFromString(h,'text/html').querySelector('.state-pill').textContent)`,awaitPromise:true,returnByValue:true});
 assert.match(firstClosed.result.value,/Closed/);
 await evaluate("document.querySelector('[data-close-next] button').click()");
 await waitDOM("location.pathname==='/'&&document.querySelector('.queue')&&!document.querySelector('.queue').textContent.includes('Close fixture A')&&!document.querySelector('.queue').textContent.includes('Close fixture B')",'last close did not return captured queue');
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('#reply')",'close proof return failed');
 console.log('Native folded reply draft, action focus, WSS and successful close-next/queue fallback passed');
}

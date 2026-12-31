import assert from 'node:assert/strict';

// Use the actual capture, origin-sorted queue, folded reply and close form.
// The successor's lifecycle remains untouched by navigation.
export async function testClosedCardBrowser({base,path,send,evaluate,waitDOM,submit,withDelayedNavigationModule}){
 let preferenceFixture;
 for(const title of ['Preference fixture','Close fixture A','Close fixture B']){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete' && document.querySelector('form[action=\"/cards\"]')",'close fixture capture missing');
  await submit('/cards',{title,body:'Synthetic context only',post_kind:'information'});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify(title),'close fixture missing');
  if(title==='Preference fixture')preferenceFixture=await evaluate('location.pathname');
 }
 const queue='/'+ '?' + new URLSearchParams({q:'=Text("Close fixture") Status(inbox) OrderBy(title,asc)'});
 await send('Page.navigate',{url:base+queue});
 await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.queue')?.textContent.includes('Close fixture A')&&document.querySelector('.queue')?.textContent.includes('Close fixture B')",'close fixture queue missing');
 await evaluate("Array.from(document.querySelectorAll('.queue a[data-nav]')).find(a=>a.textContent==='Close fixture A').click()");
 await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('h1')?.textContent==='Close fixture A'&&document.querySelector('details#reply')",'close fixture A navigation failed');
 const first=await evaluate('location.pathname');
 // Simulate another tab successfully committing a different footer preference.
 // The already visible Next must remain navigation, not become a mutation.
 const other=await send('Runtime.evaluate',{expression:`(async()=>{const h=await fetch(${JSON.stringify(preferenceFixture)}).then(r=>r.text());const f=new DOMParser().parseFromString(h,'text/html').querySelector('[data-footer-direction=next] .footer-menu form');const body=new URLSearchParams({csrf:f.elements.csrf.value,expected_revision:f.elements.expected_revision.value,origin:f.elements.origin.value,footer_action:'close-back'});return (await fetch(f.getAttribute('action'),{method:'POST',body})).ok})()`,awaitPromise:true,returnByValue:true});assert.equal(other.result.value,true);
 await waitDOM("document.querySelector('.footer-actions')?.dataset.footerFrozen==='true'&&document.querySelector('[data-footer-direction=next] .footer-primary')?.tagName==='A'",'other tab changed visible safe Next into a mutation');
 assert.ok(await evaluate("!document.querySelector('details#reply').open"),'reply opens before requested');
 await evaluate("document.querySelector('.post [data-comment-menu]>summary').click()");
 await waitDOM("document.querySelector('[data-comment-menu][open] [data-comment-reply]')",'reply on card action missing');
 await evaluate("document.querySelector('[data-comment-menu][open] [data-comment-reply]').click()");
 await waitDOM("document.querySelector('details#reply').open&&document.activeElement.name==='body'",'reply action did not expand and focus composer');
 await evaluate(`(()=>{const f=document.querySelector('#reply form');window.foldProof=f;f.elements.body.value='Unsubmitted folded reply';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('details#reply>summary').click();return true})()`);
 await waitDOM("!document.querySelector('details#reply').open&&window.foldProof.elements.body.value==='Unsubmitted folded reply'",'fold destroyed draft');
 await evaluate(`(()=>{const f=window.foldProof;void fetch(f.action,{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,body:'Information while reply is folded',post_kind:'information'})});return true})()`);
 await waitDOM("document.querySelector('.thread').textContent.includes('Information while reply is folded')&&!document.getElementById('updates').textContent.includes('Apply update')&&window.foldProof===document.querySelector('#reply form')&&!document.querySelector('details#reply').open",'unrelated live post deferred or destroyed folded draft');
 await evaluate("document.querySelector('details#reply>summary').click()");
 assert.ok(await evaluate("window.foldProof.elements.body.value==='Unsubmitted folded reply'&&window.foldProof.elements.reply_disposition.value==='unchanged'"),'reopening lost draft/disposition');
 // The safe initial primary is pure navigation. Denying a deliberate close
 // must keep the folded draft and current card without any mutation.
 assert.ok(await evaluate("document.querySelector('[data-footer-direction=next] .footer-primary').tagName==='A'&&!document.querySelector('[data-footer-direction=next] .footer-primary').textContent.includes('Close')"));
 await evaluate("window.footerConfirmCount=0;window.oldConfirm=window.confirm;window.confirm=()=>{window.footerConfirmCount++;return false};document.querySelector('[data-footer-direction=next] .footer-menu>summary').click();document.querySelector('[data-footer-direction=next] .footer-menu button[value=close-next]').click();window.confirm=window.oldConfirm");
 assert.equal(await evaluate('window.footerConfirmCount'),1);
 assert.ok(await evaluate("document.querySelector('#reply textarea').value==='Unsubmitted folded reply'&&document.querySelector('.state-pill.inbox')"),'cancelled footer action discarded draft or mutated card');
 // A deliberate reload now restores the unsent draft; explicitly discard it before closing.
 await send('Page.reload',{ignoreCache:true});
 await waitDOM("document.readyState==='complete'&&document.querySelector('#reply textarea').value==='Unsubmitted folded reply'&&document.querySelector('[data-discard-reply-draft]:not([hidden])')",'reload lost unsent draft');
 await evaluate("window.oldConfirm=window.confirm;window.confirm=()=>true;document.querySelector('[data-discard-reply-draft]').click();window.confirm=window.oldConfirm");
 await waitDOM("document.querySelector('#reply textarea').value===''&&document.querySelector('[data-footer-direction=next] .footer-menu button[value=close-next]')",'explicit discard did not restore close action');
 await evaluate("document.querySelector('[data-footer-direction=next] .footer-menu>summary').click();document.querySelector('[data-footer-direction=next] .footer-menu button[value=close-next]').click()");
 await waitDOM("document.querySelector('h1')?.textContent==='Close fixture B'&&document.querySelector('.state-pill.inbox')",'close did not navigate to eligible next card');
 assert.equal(await evaluate("document.querySelector('.state-pill').classList.contains('done')"),false);
 const firstClosed=await send('Runtime.evaluate',{expression:`fetch(${JSON.stringify(first)}).then(r=>r.text()).then(h=>new DOMParser().parseFromString(h,'text/html').querySelector('.state-pill').textContent)`,awaitPromise:true,returnByValue:true});
 assert.match(firstClosed.result.value,/Closed/);
 await waitDOM("document.querySelector('button.footer-primary[value=close-next]')",'successful close did not become primary');
 await evaluate("document.querySelector('button.footer-primary[value=close-next]').click()");
 await waitDOM("location.pathname==='/'&&document.querySelector('.queue')&&!document.querySelector('.queue').textContent.includes('Close fixture A')&&!document.querySelector('.queue').textContent.includes('Close fixture B')",'last close did not return captured queue');
 // Create an independent writable agent and two assigned owner tasks.
 await send('Page.navigate',{url:base+'/agents'});
 await submit('/agents',{name:'Footer fixture writer',tags:'access:footer-fixture',permission:'write'});
 await waitDOM("location.pathname==='/agents' && document.body.textContent.includes('Footer fixture writer')",'footer fixture agent missing');
 for(const title of ['Handoff fixture A','Handoff fixture B']){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('form[action=\"/cards\"] select[name=assignment]')",'handoff capture missing');
  const assignment=await evaluate("Array.from(document.querySelector('form[action=\"/cards\"] select[name=assignment]').options).find(o=>o.textContent.includes('Footer fixture writer')).value");
  await submit('/cards',{title,body:'Synthetic context only',post_kind:'information',assignment});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify(title),'handoff fixture missing');
 }
 const handoffQueue='/?'+new URLSearchParams({q:'=Text("Handoff fixture") ActionFor(owner) OrderBy(title,asc)'});
 await withDelayedNavigationModule(async()=>{
  await send('Page.navigate',{url:base+handoffQueue});
  await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.queue')?.textContent.includes('Handoff fixture A')&&document.querySelector('.queue')?.textContent.includes('Handoff fixture B')",'enhanced handoff queue missing');
 });
 const handoffLink="Array.from(document.querySelectorAll('.queue a[data-nav]')).find(a=>a.textContent==='Handoff fixture A')";
 const expectedOrigin=JSON.parse(Buffer.from(await evaluate(handoffLink+".dataset.wallOrigin"),'base64url').toString('utf8'));
 assert.match(expectedOrigin.q,/Handoff fixture/);
 await evaluate(handoffLink+".click()");
 await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('h1')?.textContent==='Handoff fixture A'",'handoff origin missing');
 const actualOrigin=JSON.parse(Buffer.from(await evaluate("document.querySelector('main[data-wall]').dataset.origin"),'base64url').toString('utf8'));
 for(const field of ['q','p','i','k'])assert.equal(actualOrigin[field],expectedOrigin[field],`handoff lost captured queue origin (${field})`);
 const handoffFirst=await evaluate('location.pathname');
 await evaluate("document.querySelector('[data-footer-direction=next] .footer-menu>summary').click();document.querySelector('[data-footer-direction=next] .footer-menu button[value=agent-next]').click()");
 await waitDOM("document.querySelector('h1')?.textContent==='Handoff fixture B'&&document.querySelector('button.footer-primary[value=agent-next]')",'agent handoff next or remembered primary failed');
 assert.ok(await evaluate("document.querySelector('[data-wall-frame=next-actor-display]').dataset.nextActor==='owner'"),'next card was routed too');
 const handed=await send('Runtime.evaluate',{expression:`fetch(${JSON.stringify(handoffFirst)}).then(r=>r.text()).then(h=>new DOMParser().parseFromString(h,'text/html').querySelector('[data-wall-frame=next-actor-display]').dataset.nextActor)`,awaitPromise:true,returnByValue:true});assert.match(handed.result.value,/assigned_agent/);
 await evaluate("document.querySelector('[data-footer-direction=next] .footer-menu>summary').click();document.querySelector('[data-footer-direction=next] .footer-menu button[value=agent-back]').click()");
 await waitDOM("location.pathname==='/'&&document.querySelector('.queue')&&!document.querySelector('.queue').textContent.includes('Handoff fixture A')&&!document.querySelector('.queue').textContent.includes('Handoff fixture B')",'agent handoff back failed');
 await send('Page.navigate',{url:base+handoffFirst});
 await waitDOM("document.querySelector('.footer-reason')?.textContent.includes('Already queued')",'remembered ineligible handoff should explain safe fallback');
 await evaluate("document.querySelector('[data-footer-direction=next] .footer-menu>summary').click();document.querySelector('[data-footer-direction=next] .footer-menu button[value=next]').click()");
 await waitDOM("location.pathname!=="+JSON.stringify(handoffFirst),'safe default reset did not navigate');
 // Two linked directions use the same preference, but act on only the
 // currently displayed card. A closed card remains safe in its old origin.
 for(const suffix of ['A','B','C']){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'previous capture missing');
  await submit('/cards',{title:'Previous fixture '+suffix,body:'Synthetic context',post_kind:'information'});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify('Previous fixture '+suffix),'previous fixture missing');
 }
 const previousQueue='/?'+new URLSearchParams({q:'=Text("Previous fixture") Status(inbox) OrderBy(title,asc)'});
 await withDelayedNavigationModule(async()=>{
  await send('Page.navigate',{url:base+previousQueue});
  await waitDOM("document.readyState==='complete'&&document.querySelector('.queue')?.textContent.includes('Previous fixture C')",'previous queue missing');
 });
 await evaluate("Array.from(document.querySelectorAll('.queue a[data-nav]')).find(a=>a.textContent==='Previous fixture B').click()");
 await waitDOM("document.querySelector('h1')?.textContent==='Previous fixture B'&&history.state?.wallOrigin===document.querySelector('main[data-wall]').dataset.origin",'middle previous fixture missing');
 const previousMiddle=await evaluate('location.pathname'),middleOrigin=await evaluate('history.state.wallOrigin');
 await evaluate("document.querySelector('[data-footer-previous-panel]').open=true;document.querySelector('[data-footer-direction=previous]>.footer-menu>summary').click();document.querySelector('[data-footer-direction=previous] .footer-menu button[value=close-previous]').click()");
 await waitDOM("document.querySelector('h1')?.textContent==='Previous fixture A'&&document.querySelector('button.footer-primary[value=close-next]')&&document.querySelector('button.footer-primary[value=close-previous]')",'close previous did not link disposition or navigate backward');
 assert.equal(await evaluate("document.querySelector('.state-pill').classList.contains('inbox')"),true,'predecessor unexpectedly closed');
 // Reopen the closed card with its captured origin; normal previous/next
 // links remain enabled but no invalid mutation can become primary.
 await send('Page.navigate',{url:base+previousMiddle+'?origin='+encodeURIComponent(middleOrigin)});
 await waitDOM("document.querySelector('h1')?.textContent==='Previous fixture B'&&document.querySelector('.state-pill.done')&&document.querySelector('[data-footer-direction=previous] a.footer-primary')&&document.querySelector('[data-footer-direction=next] a.footer-primary')",'closed middle card did not demote both unsafe choices');
 assert.ok(await evaluate("document.querySelector('[data-footer-direction=previous] button[value=close-previous]').disabled&&document.querySelector('[data-footer-direction=next] button[value=close-next]').disabled"));
 await evaluate("document.querySelector('[data-footer-direction=previous] .footer-menu>summary').click();document.querySelector('[data-footer-direction=previous] .footer-menu button[value=previous]').click()");
 await waitDOM("document.querySelector('h1')?.textContent==='Previous fixture A'&&!document.querySelector('button.footer-primary')",'previous & remember did not reset both directions');
 await evaluate("document.querySelector('[data-footer-previous-panel]').open=true");
 await waitDOM("document.querySelector('[data-footer-direction=previous] span.footer-primary[aria-disabled=true]')",'first eligible card did not show disabled previous primary');
 const disabledGeometry=direction=>`(()=>{const group=document.querySelector('[data-footer-direction=${direction}]'),primary=group.querySelector('span.footer-primary[aria-disabled=true]'),menu=group.querySelector('.footer-menu'),p=primary.getBoundingClientRect(),m=menu.getBoundingClientRect(),style=getComputedStyle(primary);return primary.tabIndex<0&&p.height>=34&&Math.abs(p.height-m.height)<=2&&Math.abs(p.right-m.left)<=1&&parseFloat(style.borderLeftWidth)>0&&!group.querySelector('button.footer-primary')})()`;
 assert.ok(await evaluate(disabledGeometry('previous')),'disabled previous primary must align as a noninteractive split control');
 await evaluate("document.querySelector('[data-footer-direction=previous] .footer-menu>summary').click()");
 assert.ok(await evaluate("document.querySelector('[data-footer-direction=previous] .footer-menu').open&&document.querySelector('[data-footer-direction=previous] .footer-menu a[data-nav]').textContent.includes('Back to')"),'previous menu must remain available at boundary');
 await evaluate("document.querySelector('[data-footer-direction=previous] .footer-menu').open=false");
 await evaluate("document.querySelector('[data-footer-direction=next] a.footer-primary').click()");
 await waitDOM("document.querySelector('h1')?.textContent==='Previous fixture C'&&!new URL(location.href).searchParams.has('origin')",'next did not skip closed middle card');
 await waitDOM("document.querySelector('[data-footer-direction=next] span.footer-primary[aria-disabled=true]')",'last eligible card did not show disabled next primary');
 assert.ok(await evaluate(disabledGeometry('next')),'disabled next primary must align as a noninteractive split control');
 await evaluate("document.querySelector('[data-footer-direction=next] .footer-menu>summary').click()");
 assert.ok(await evaluate("document.querySelector('[data-footer-direction=next] .footer-menu').open&&document.querySelector('[data-footer-direction=next] .footer-menu a[data-nav]').textContent.includes('Back to')"),'next menu must remain available at boundary');
 assert.ok(await evaluate("document.querySelector('[data-footer-direction=next] template[data-footer-safe-direction]').content.querySelector('span.footer-primary[aria-disabled=true]')"+"!==null"),'safe fallback must share disabled primary markup');
 console.log('Native Previous closes only current card, links preference, and navigates closed origins safely');
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('#reply')",'close proof return failed');
 assert.ok(await evaluate("!document.querySelector('button.footer-primary')"),'explicit safe Next preference reset failed');
 console.log('Native folded reply draft, denied footer action, close and agent handoff, remembered action and safe reset passed');
}

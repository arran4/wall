import assert from 'node:assert/strict';

// Real browser pointer/keyboard exercise: header uses the guarded Options
// receipt, not an empty reply; captured and live navigation use the same query.
export async function testHeaderOptions({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/agents'});
 await waitDOM("document.querySelector('form[action=\"/agents\"]')","header fixture agent form missing");
 await submit('/agents',{name:'Header342 Agent',tags:'agent:header342',permission:'write'});
 await waitDOM("document.body.textContent.includes('Copy this direct bearer token now')","header fixture agent not registered");
 const ids=[];
 for(const title of ['Header342 A','Header342 B','Header342 C']){
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('form[action=\"/cards\"]')","header fixture capture missing");
  await submit('/cards',{title,tags:'agent:header342',labels:'header342-fixture',body:'One original comment',post_kind:'information'});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify(title),"header card not created");
  ids.push(await evaluate('location.pathname'));
 }
 const [a,b,c]=ids,query='=AND(Label("header342-fixture"),Status(inbox)) OrderBy(title,asc)';
 const open=async destination=>{
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(query)});
  await waitDOM("document.querySelector('a[href="+JSON.stringify(destination)+"]')","header fixture search missing");
  await evaluate("document.querySelector('a[href="+JSON.stringify(destination)+"]').click()");
  await waitDOM("location.pathname==="+JSON.stringify(destination)+"&&document.querySelector('#reply form')?.elements.origin.value&&document.querySelector('[data-header-options]:not([hidden])')","header query context missing");
 };
 const click=async selector=>{
  const p=await evaluate(`(()=>{const e=document.querySelector(${JSON.stringify(selector)});if(!e||e.disabled)throw Error("Missing or disabled: "+${JSON.stringify(selector)});e.scrollIntoView({block:"nearest"});const r=e.getBoundingClientRect(),x=r.left+r.width/2,y=r.top+r.height/2;if(!e.contains(document.elementFromPoint(x,y)))throw Error("Header control is obscured: "+${JSON.stringify(selector)});return {x,y}})()`);
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',...p});
  await send('Input.dispatchMouseEvent',{type:'mousePressed',...p,button:'left',clickCount:1});
  await send('Input.dispatchMouseEvent',{type:'mouseReleased',...p,button:'left',clickCount:1});
 };
 const menu='[data-header-actions-menu]';
 const openMenu=async()=>{
  if(!await evaluate("document.querySelector('[data-header-actions-menu]').open"))await click(menu+'>summary');
  await waitDOM("document.querySelector('[data-header-actions-menu]').open","header menu failed to open");
  assert.ok(await evaluate("(()=>{const r=document.querySelector('[data-header-actions-menu]>div').getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1})()"),"header menu overflowed horizontally");
  assert.equal(await evaluate("document.querySelector('[data-header-options] textarea, [data-header-options] [data-reply-submit]')!==null"),false,"header exposed a reply composer");
 };
 const nav=async(mode,expected)=>{
  await openMenu();await click('[data-header-navigation="'+mode+'"]');
  await waitDOM("location.pathname==="+JSON.stringify(expected)+"&&!document.querySelector('#reply form')?.dataset.optionSubmitting","header navigation failed");
  assert.equal(await evaluate("new URL(location.href).searchParams.has('origin')"),false,"internal origin escaped clean URL");
 };
 const route=async(disposition)=>{
  await openMenu();
  await evaluate(`(()=>{const d=document.querySelector('[data-header-disposition]');d.value=${JSON.stringify(disposition)};d.dispatchEvent(new Event("change",{bubbles:true}));if(d.value==="queue_agent"){const a=document.querySelector('[data-header-agent]');a.value="first_available";a.dispatchEvent(new Event("change",{bubbles:true}))}})()`);
 };
 try{
  await send('Emulation.setDeviceMetricsOverride',{width:1100,height:900,deviceScaleFactor:1,mobile:false});
  await open(b);
  const before=await evaluate("document.querySelector('[data-next-actor]').dataset.nextActor");
  assert.equal(before,'owner','fixture must begin in the owner queue');
  // Open by keyboard; Escape restores focus, then use real pointer navigation.
  await evaluate("document.querySelector('[data-header-actions-menu]>summary').focus()");
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await waitDOM("document.querySelector('[data-header-actions-menu]').open","header keyboard open missing");
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('[data-header-actions-menu]').open&&document.activeElement.matches('[data-header-actions-menu]>summary')","header Escape focus failed");
  await nav('previous',a);await openMenu();
  assert.ok(await evaluate("document.querySelector('[data-header-navigation=previous]').disabled"),"first result allowed nonexistent previous");
  await nav('next',b);await nav('top',a);await nav('bottom',c);await nav('previous',b);
  assert.equal(await evaluate("document.querySelector('[data-next-actor]').dataset.nextActor"),before,"pure header navigation changed queue");
  assert.equal(await evaluate("document.querySelectorAll('.thread [id^=post-]').length"),1);
  // Keep an unrelated remembered footer preference; an explicit header
  // command must not post, replace the selection, or discard a draft.
  await evaluate("(()=>{const f=document.querySelector('#reply form');const t=document.querySelector('[data-with-reply]');if(t.checked)t.click();f.elements.reply_disposition.value='queue_none';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));t.click();f.elements.body.value='Unsent header342 draft';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));window.confirm=()=>true})()");
  await route('queue_agent');
  await evaluate("document.querySelector('#reply form').elements.option_revision.value='999999999'");
  await click('[data-header-apply=next]');
  await waitDOM("document.querySelector('[data-header-option-error]:not([hidden])')?.textContent&&document.querySelector('[data-header-option-reset]:not([hidden])')&&!document.querySelector('#reply form').dataset.optionSubmitting","stale header route was not rejected");
  assert.equal(await evaluate('location.pathname'),b,"rejected route advanced");
  assert.equal(await evaluate("document.querySelector('[data-next-actor]').dataset.nextActor"),before,"rejected route mutated");
  assert.equal(await evaluate("document.querySelector('#reply form').elements.body.value"),"Unsent header342 draft");
  await click('[data-header-option-reset]');
  await waitDOM("!document.querySelector('#reply form')?.dataset.optionNeedsRefresh&&document.querySelector('#reply form').elements.body.value==='Unsent header342 draft'","review latest lost draft");
  await route('queue_agent');await click('[data-header-apply=next]');
  await waitDOM("location.pathname==="+JSON.stringify(c)+"&&document.querySelector('#reply form')?.elements.origin.value","route-and-next did not advance after receipt");
  assert.equal(await evaluate("document.querySelector('#reply form').elements.reply_disposition.value"),"queue_none","header overwrote footer preference");
  await nav('previous',b);
  await waitDOM("document.querySelector('[data-next-actor=assigned_agent]')&&document.querySelector('#reply form').elements.body.value==='Unsent header342 draft'","route or saved unsent draft missing on revisit");
  assert.equal(await evaluate("document.querySelectorAll('.thread [id^=post-]').length"),1,"header route manufactured a comment");
  await evaluate('window.confirm=()=>true');await route('queue_owner');await click('[data-header-apply=stay]');
  await waitDOM("document.querySelector('[data-next-actor=owner]')&&!document.querySelector('#reply form')?.dataset.optionSubmitting","header move to my queue failed");
  assert.equal(await evaluate("document.querySelector('#reply form').elements.body.value"),"Unsent header342 draft");
  assert.equal(await evaluate("document.querySelectorAll('.thread [id^=post-]').length"),1);
  await nav('next',c);await openMenu();
  assert.equal(await evaluate("document.querySelector('[data-header-navigation=next]').textContent"),"Next (back to search)");
  await click('[data-header-navigation=next]');
  await waitDOM("location.pathname==='/'&&new URL(location.href).searchParams.get('q')==="+JSON.stringify(query),"end-of-list returned to a different query");
  // A bare card URL has no explicit origin but the server deliberately
  // anchors it in the default Inbox. Header must mirror this real fallback.
  await send('Page.navigate',{url:base+a});
  await waitDOM("document.querySelector('[data-header-options]:not([hidden])')&&document.querySelector('#reply form')?.elements.origin.value","direct card fallback header unavailable");
  await send('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:true});
  await openMenu();
  assert.ok(await evaluate("(()=>{const f=document.querySelector('.footer-actions'),r=document.querySelector('#reply form'),p=document.querySelector('[data-header-navigation=previous]'),n=document.querySelector('[data-header-navigation=next]');return document.querySelector('.site-breadcrumb a').textContent==='Back to Inbox'&&r.elements.origin.value===document.querySelector('main').dataset.origin&&Boolean(f.dataset.searchContext)&&p.disabled===!f.dataset.previousUrl&&!n.disabled&&n.textContent===(f.dataset.nextUrl?'Next':'Next (back to search)')&&['top','bottom','back'].every(v=>!document.querySelector('[data-header-navigation='+v+']').disabled)})()"),"direct card header differs from the real default Inbox navigation");
  const fallback=await evaluate("new URL(document.querySelector('.footer-actions').dataset.searchContext,location.href).pathname+new URL(document.querySelector('.footer-actions').dataset.searchContext,location.href).search");
  await click('[data-header-navigation=back]');
  await waitDOM("location.pathname+location.search==="+JSON.stringify(fallback),"mobile header Back did not return to the actual default Inbox");
 }finally{
  await send('Emulation.clearDeviceMetricsOverride');
  await send('Page.navigate',{url:base+path});
  await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'","header fixture restored");
 }
 console.log('Native header keyboard/pointer navigation, exact search context, stale receipt, no-reply routing, draft and preference preservation passed');
}

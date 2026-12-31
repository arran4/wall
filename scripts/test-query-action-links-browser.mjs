import assert from 'node:assert/strict';

export async function testQueryActionLinks({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'query link capture missing');
 await submit('/cards',{title:'Query link spacing fixture',body:'Synthetic filter controls',post_kind:'information',labels:'review',tags:'access:query-link-layout'});
 await waitDOM("document.querySelector('h1')?.textContent==='Query link spacing fixture'&&document.querySelector('[data-wall-frame=read-state]>summary')?.textContent.trim()==='Read'",'query link card not ready/read');
 const card=await evaluate('location.pathname'), key=async name=>{
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:name,code:name,windowsVirtualKeyCode:name==='Tab'?9:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:name,code:name,windowsVirtualKeyCode:name==='Tab'?9:27});
 };
 const prove=async(selector,first,second,trigger=null)=>{
  const s=JSON.stringify(selector),expr=`document.querySelector(${s})`;
  await evaluate(trigger?`document.querySelector(${JSON.stringify(trigger)}).click()`:`${expr}.querySelector('summary').click()`);
  await waitDOM(`${expr}.querySelector('.query-link-actions a')?.getBoundingClientRect().width>0`,'query link menu did not open '+selector);
  const proof=await evaluate(`(()=>{const group=${expr}.querySelector('.query-link-actions'),links=[...group.querySelectorAll(':scope>a')],rect=group.getBoundingClientRect(),[a,b]=links.map(x=>x.getBoundingClientRect());window.queryLinkGroup=group;links[0].focus();return {role:group.getAttribute('role'),labels:links.slice(0,2).map(x=>x.textContent),hrefs:links.slice(0,2).map(x=>new URL(x.href).searchParams.get('q')),native:links.every(x=>x.tagName==='A'&&x.hasAttribute('data-nav')&&x.tabIndex>=0),gap:b.left-a.right>=3||b.top-a.bottom>=3,contained:links.every(x=>{const r=x.getBoundingClientRect();return r.width>0&&r.left>=rect.left-1&&r.right<=rect.right+1})}})()`);
  assert.equal(proof.role,'group');assert.deepEqual(proof.labels,[first,second]);
  assert.ok(proof.hrefs.every(Boolean)&&proof.hrefs[0]!==proof.hrefs[1]&&/not\(/i.test(proof.hrefs[1]),'distinct include/exclude queries lost');
  assert.ok(proof.native&&proof.gap&&proof.contained,'query links touch, overflow or lose native navigation: '+selector);
  await key('Tab');
  assert.ok(await evaluate("document.activeElement===window.queryLinkGroup.querySelectorAll(':scope>a')[1]&&getComputedStyle(document.activeElement).outlineStyle!=='none'"),'second query link not independently keyboard-focusable');
  await key('Escape');
 };
 await send('Emulation.setDeviceMetricsOverride',{width:380,height:780,deviceScaleFactor:1,mobile:false});
 try{
  await prove('.card-header [data-wall-frame="read-state"]','Add Read to query','Add NOT Read to query');
  await prove('.card-header [data-status-editor]','Include status in query','Exclude status from query');
  await prove('.card-header [data-wall-frame="pill-workflow-review"]','Include in query','Exclude from query');
  await prove('.wall-editor-dialog:modal [data-sharing-row="access:query-link-layout"]','Include in query','Exclude from query','.card-header [data-sharing-focus="access:query-link-layout"]');
 }finally{await send('Emulation.clearDeviceMetricsOverride')}
 await send('Page.navigate',{url:base+'/?q='+encodeURIComponent('=Text("Query link spacing fixture")')});
 await waitDOM(`[...document.querySelectorAll('.queue a[data-nav]')].some(a=>new URL(a.href).pathname===${JSON.stringify(card)})&&document.querySelector('.queue-pills [data-wall-frame=read-state] summary')`,'query link queue fixture missing');
 await prove('.queue-pills [data-wall-frame="read-state"]','Add Read to query','Add NOT Read to query');
 await send('Page.navigate',{url:base+path});
 await waitDOM(`location.pathname===${JSON.stringify(path)}&&document.querySelector('#reply')`,'query link fixture return failed');
 console.log('Native query links: separated read/status/workflow/access, narrow wrap, keyboard focus and queue read passed');
}

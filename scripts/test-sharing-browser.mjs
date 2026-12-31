import assert from 'node:assert/strict';

export async function testSharingBrowser({base,send,evaluate,waitDOM,submit}) {
  // Register synthetic existing connections with the same exact tag.
  for(const name of ['Sharing Alpha','Sharing Beta']){
    await send('Page.navigate',{url:base+'/agents'});
    await waitDOM("document.querySelector('form[action=\\\"/agents\\\"]')",'agent registration form missing');
    await submit('/agents',{name,tags:'agent:shared-browser',permission:'write'});
    await waitDOM("document.body.textContent.includes('Copy this direct bearer token now')",'synthetic agent registration missing');
  }
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('form[action=\\\"/cards\\\"] .chip-editor')",'sharing fixture capture missing');
  await evaluate("document.querySelector('form[action=\\\"/cards\\\"]').closest('details').open=true");
  await submit('/cards',{title:'Shared browser fixture',tags:'custom:browser',body:'Fixture comment'});
  await waitDOM("location.pathname.startsWith('/cards/')&&document.querySelector('h1').textContent==='Shared browser fixture'",'fixture creation failed');
  const open=async()=>{await evaluate("document.querySelector('[data-sharing-editor] > summary').click()");await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-sharing-choice]')",'sharing dialog missing')};
  const choose=async()=>{await evaluate("(()=>{const input=document.querySelector('.wall-editor-dialog [data-sharing-search]');input.value=[...document.querySelectorAll('#sharing-agent-catalog option')].find(o=>o.value.startsWith('Sharing Alpha')).value;input.dispatchEvent(new Event('input',{bubbles:true}));return true})()");await waitDOM("document.querySelector('.wall-editor-dialog [data-sharing-preview]').textContent.includes('Sharing Alpha')&&document.querySelector('.wall-editor-dialog [data-sharing-preview]').textContent.includes('Sharing Beta')",'shared tag named preview missing')};
  await open();await choose();
  assert.equal(await evaluate("document.querySelectorAll('[data-sharing-editor]').length"),1,'duplicate sharing editor');
  await evaluate("document.querySelector('.wall-editor-dialog button[value=add]').click()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('button[data-sharing-focus=\\\"agent:shared-browser\\\"]')&&!document.querySelector('[data-wall-frame=assignment-display]')",'add access incorrectly assigned or failed');
  await evaluate("document.querySelector('button[data-sharing-focus=\\\"agent:shared-browser\\\"]').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-sharing-row=\\\"agent:shared-browser\\\"]')&&document.activeElement.dataset.sharingRow==='agent:shared-browser'",'access pill did not focus exact shared row');
  assert.equal(await evaluate("document.activeElement.textContent.includes('Sharing Alpha')&&document.activeElement.textContent.includes('Sharing Beta')&&document.activeElement.textContent.includes('Include in query')"),true,'named grant row missing');
  await choose();await evaluate("document.querySelector('.wall-editor-dialog button[value=reassign]').click()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('[data-wall-frame=assignment-display]').textContent.includes('Sharing Alpha')&&document.querySelector('button[data-sharing-focus=\\\"custom:browser\\\"]')",'explicit reassign failed or removed old grant');
  await evaluate("document.querySelector('button[data-sharing-focus=\\\"agent:shared-browser\\\"]').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog [data-sharing-row=\\\"agent:shared-browser\\\"] input[name=ack_assignment][required]')",'assigned exact grant removal warning missing');
  await evaluate("(()=>{const row=document.querySelector('.wall-editor-dialog [data-sharing-row=\\\"agent:shared-browser\\\"]');row.querySelector('input[name=ack_assignment]').checked=true;row.querySelector('button[value=remove]').click();return true})()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&!document.querySelector('button[data-sharing-focus=\\\"agent:shared-browser\\\"]')&&document.querySelector('[data-wall-frame=assignment-display]').textContent.includes('unavailable')",'removal silently changed assignment or failed');
  await evaluate("document.querySelector('.card-actions-menu').open=true;document.querySelector('[data-card-edit]>summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-sharing-trigger]')",'full Edit sharing launcher absent');
  await evaluate("(()=>{const btn=document.querySelector('.wall-editor-dialog [data-sharing-trigger]');btn.closest('details').open=true;btn.click();return true})()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-sharing-choice]')&&!document.querySelector('.wall-editor-dialog form[data-card-basic-edit]')",'full Edit did not launch same Access dialog');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('.wall-editor-dialog')",'sharing dialog did not close');
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent('Shared browser fixture')});
  await waitDOM("document.querySelector('.queue button[data-sharing-focus=\\\"custom:browser\\\"]')",'queue access pill missing');
  await evaluate("document.querySelector('.queue button[data-sharing-focus=\\\"custom:browser\\\"]').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-sharing-row=\\\"custom:browser\\\"]')&&location.pathname==='/'&&document.activeElement.dataset.sharingRow==='custom:browser'",'queue pill did not launch same scoped sharing editor');
  assert.ok(await evaluate("document.activeElement.textContent.includes('Unassociated exact tag')"),'custom grant advanced evidence missing');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('.wall-editor-dialog')",'queue sharing cancel failed');
  console.log('Native shared access dialog, named connection autocomplete, shared grant preview, explicit reassignment/removal, card/queue pill focus and full Edit launcher passed');
}

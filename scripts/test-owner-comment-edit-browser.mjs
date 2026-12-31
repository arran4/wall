import assert from 'node:assert/strict';

export async function testOwnerCommentEditBrowser({base,send,evaluate,waitDOM,submit,mcpCall}) {
  const card=await mcpCall('wall_upsert_card',{title:'Native owner comment correction',namespace:'pilot:browser',external_id:'owner-comment-edit-native',tags:['pilot:browser'],next_actor:'owner',initial_post:'Agent fixture',initial_kind:'information'});
  const path='/cards/'+card.id;
  await send('Page.navigate',{url:base+path});
  await waitDOM("document.readyState==='complete'&&document.querySelector('#reply form')",'owner comment fixture unavailable');
  await submit(path+'/posts',{body:'Original owner text',post_kind:'action',reply_disposition:'unchanged'});
  await waitDOM("document.querySelector('[data-comment-edit]')",'new owner comment edit missing');
  await evaluate("(()=>{const f=document.querySelector('[data-comment-edit]'),p=f.closest('.post').closest('[id^=post-]');if(p.matches('details'))p.open=true;f.closest('[data-comment-menu]').querySelector('summary').click();f.closest('[data-comment-body-editor]').querySelector('summary').click();f.elements.body.value='Corrected before reading';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));window.commentEditMarker={};f.requestSubmit();return true})()");
  await waitDOM("document.querySelector('.post-body')&&document.body.textContent.includes('Corrected before reading')&&!document.querySelector('[data-comment-menu][open]')",'owner edit not saved');
  assert.ok(await evaluate("Boolean(window.commentEditMarker)"),'edit caused full page refresh');
  await evaluate("(()=>{const f=document.querySelector('[data-comment-edit]'),p=f.closest('.post').closest('[id^=post-]');if(p.matches('details'))p.open=true;f.closest('[data-comment-menu]').querySelector('summary').click();f.closest('[data-comment-body-editor]').querySelector('summary').click();f.elements.body.value='Draft after agent read';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));return true})()");
  const observed=await mcpCall('wall_get_card',{id:card.id});
  const target=observed.posts.find(p=>p.body==='Corrected before reading');assert.ok(target);
  await evaluate("document.querySelector('[data-comment-edit]').requestSubmit()");
  await waitDOM("document.querySelector('[data-comment-edit] [data-comment-error]:not([hidden])')?.textContent.includes('already seen')&&!document.querySelector('[data-comment-edit] [data-comment-correction]').hidden",'agent read did not reject obsolete editor');
  assert.equal(await evaluate("document.querySelector('[data-comment-edit]').elements.body.value"),'Draft after agent read');
  await evaluate("document.querySelector('[data-comment-correction]').click()");
  await waitDOM("document.querySelector('#reply textarea')?.value.includes('Draft after agent read')",'correction text was lost');
  assert.ok(await evaluate("document.querySelector('#reply textarea').value.includes('Correction to comment #"+target.id+"')"),'correction lacks original post identity');
  const after=await mcpCall('wall_get_card',{id:card.id});
  assert.equal(after.posts.length,observed.posts.length);
  assert.equal(after.posts.find(p=>p.id===target.id).body,'Corrected before reading');
  // Leave this synthetic unsent draft, not a new committed comment.
  await send('Page.navigate',{url:base+path});
  await waitDOM("document.body.textContent.includes('Agent seen')&&!document.querySelector('[data-comment-edit]')",'seen comment remained editable after reload');
  console.log('Native owner comment edit, actual MCP exposure, preserved conflict draft and correction composer passed');
}

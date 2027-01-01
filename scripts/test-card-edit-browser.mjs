import assert from 'node:assert/strict';

export async function testCardEditBrowser({base,send,evaluate,waitDOM,submit}) {
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('form[action=\\\"/cards\\\"] .chip-editor')",'card editor fixture capture missing');
  await evaluate("document.querySelector('form[action=\\\"/cards\\\"]').closest('details').open=true");
  await submit('/cards',{title:'Edit sections browser fixture',tags:'pilot:editor',body:'Fixture comment'});
  await waitDOM("location.pathname.startsWith('/cards/')&&document.querySelector('h1').textContent==='Edit sections browser fixture'",'fixture create failed');
  const path=await evaluate('location.pathname');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Description').click()");
  await waitDOM("location.search.includes('tab=reference')&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('[data-wall-frame=card-reference]:not(.long-card-description-preview) details[data-dialog-editor]')",'full Description tab absent');
  await evaluate("document.querySelector('[data-wall-frame=card-reference]:not(.long-card-description-preview) details[data-dialog-editor] summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal')",'reference modal missing');
  await submit(path+'/reference',{description:'Original description',body:'Shared note must survive basic edit'});
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&location.search.includes('tab=reference')&&document.querySelector('[data-wall-frame=card-reference]:not(.long-card-description-preview) [data-card-reference-body]')?.textContent.includes('Shared note must survive basic edit')",'shared note not saved');
  const openEdit=async()=>{
    await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.card-actions-menu [data-card-edit]>summary')",'full edit controls not initialized');
    await evaluate("document.querySelector('.card-actions-menu').open=true;document.querySelector('.card-actions-menu [data-card-edit]>summary').click()");
    await waitDOM("document.querySelector('.wall-editor-dialog:modal form[data-card-basic-edit]')",'full edit popup missing');
  };
  await openEdit();
  assert.equal(await evaluate("document.querySelector('.wall-editor-dialog form[data-card-basic-edit] input[name=description]').value"),'Original description');
  assert.equal(await evaluate("[...document.querySelectorAll('.wall-editor-dialog .card-edit-section')].every(el=>!el.open)"),true,'optional sections start collapsed');
  await evaluate("(()=>{const form=document.querySelector('.wall-editor-dialog form[data-card-basic-edit]');form.elements.title.value='Retained invalid draft';form.elements.description.value='Draft description';form.elements.reference_revision.value='99999';form.requestSubmit();return true})()");
  await waitDOM("document.querySelector('.wall-editor-dialog [data-card-edit-error]:not([hidden])')",'revision conflict not displayed beside basic edit');
  assert.deepEqual(await evaluate("({title:document.querySelector('.wall-editor-dialog input[name=title]').value,description:document.querySelector('.wall-editor-dialog input[name=description]').value,heading:document.querySelector('h1').textContent})"),{title:'Retained invalid draft',description:'Draft description',heading:'Edit sections browser fixture'},'conflict discarded draft or partially changed card');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('.wall-editor-dialog')",'edit cancellation failed');
  // Hidden input value mutation simulates an old revision, so reload the server form before retrying.
  await send('Page.navigate',{url:base+path});
  await waitDOM("document.readyState==='complete'&&document.querySelector('[data-card-edit]')",'fresh revision missing');
  await openEdit();
  await evaluate("(()=>{const form=document.querySelector('.wall-editor-dialog form[data-card-basic-edit]');form.elements.title.value='Updated basic details';form.elements.description.value='Updated short description';form.requestSubmit();return true})()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('h1').textContent==='Updated basic details'&&document.querySelector('.card-description').textContent==='Updated short description'",'basic atomic save not reflected');
  await openEdit();
  await evaluate("Array.from(document.querySelectorAll('.wall-editor-dialog .card-edit-section>summary')).find(s=>s.textContent.startsWith('External references')).click()");
  await evaluate("Array.from(document.querySelectorAll('.wall-editor-dialog details summary')).find(s=>s.textContent==='Add reference').click()");
  await evaluate("(()=>{const f=document.querySelector('.wall-editor-dialog form[action$=\\\"/links\\\"]');f.elements.relationship.value='issue';f.elements.url.value='https://example.invalid/card-edit-issue';f.elements.label.value='Edit issue';f.elements.featured.checked=true;f.requestSubmit();return true})()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('[data-wall-frame=references]').textContent.includes('Edit issue')&&document.querySelector('[data-wall-frame=featured-references]').textContent.includes('Edit issue')",'typed featured reference save failed');
  await openEdit();
  await evaluate("Array.from(document.querySelectorAll('.wall-editor-dialog .card-edit-section>summary')).find(s=>s.textContent.startsWith('External references')).click()");
  await evaluate("Array.from(document.querySelectorAll('.wall-editor-dialog details summary')).find(s=>s.textContent==='Add reference').click()");
  await evaluate("(()=>{const f=document.querySelector('.wall-editor-dialog form[action$=\\\"/links\\\"]');f.elements.relationship.value='source';f.elements.url.value='https://example.invalid/card-edit-source';f.elements.label.value='Edit source';f.elements.featured.checked=true;f.requestSubmit();return true})()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('[data-wall-frame=featured-references]').textContent.includes('Edit issue')&&document.querySelector('[data-wall-frame=featured-references]').textContent.includes('Edit source')",'second featured reference replaced first');
  await openEdit();
  await evaluate("Array.from(document.querySelectorAll('.wall-editor-dialog .card-edit-section>summary')).find(s=>s.textContent.startsWith('Workflow labels')).click()");
  await evaluate("(()=>{const section=[...document.querySelectorAll('.wall-editor-dialog .card-edit-section')].find(s=>s.querySelector('input[name=labels]'));const input=section.querySelector('.chip-entry input');input.value='review';input.dispatchEvent(new Event('input',{bubbles:true}));section.querySelector('.chip-entry button').click();section.querySelector('form').requestSubmit();return true})()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&Array.from(document.querySelectorAll('.card-header .workflow-label-group [data-wall-frame^=pill-workflow-] > summary')).some(e=>e.textContent.trim()==='review')&&document.querySelector('.card-header .access-group').textContent.includes('pilot:editor')",'workflow label changed access or did not save');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Description').click()");
  await waitDOM("location.search.includes('tab=reference')&&document.querySelector('[data-wall-frame=card-reference]:not(.long-card-description-preview) [data-card-reference-body]')?.textContent.includes('Shared note must survive basic edit')&&document.querySelector('.card-description').textContent==='Updated short description'",'shared note lost during independent edits');
  console.log('Native compact card editor atomic details, stale draft retention, multiple featured links and independent labels/access passed');
}

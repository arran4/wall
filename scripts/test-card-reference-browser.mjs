import assert from 'node:assert/strict';

// Exercise the real Reference tab, modal edit, stale revision conflict and
// independent current description using the same native browser driver.
export async function testCardReferenceBrowser({path,evaluate,waitDOM,submit}) {
  await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')",'reference initial controls not ready');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Notes').click()");
  await waitDOM("location.search.includes('tab=reference') && document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('[data-wall-frame=card-reference]')",'reference tab missing');
  const form=path+'/reference';
  const open=async()=>{
    await evaluate("document.querySelector('[data-wall-frame=card-reference] details[data-dialog-editor] summary').click()");
    await waitDOM("document.querySelector('.wall-editor-dialog:modal')",'reference editor not modal');
  };
  await open();
  await submit(form,{description:'Synthetic reference short description',body:'# Shared reference browser proof\n\n![remote](https://example.invalid/tracker.png)'});
  await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('[data-wall-frame=description]').textContent.includes('Synthetic reference short description') && document.querySelector('[data-wall-frame=card-reference] .post-body h1')?.textContent==='Shared reference browser proof'",'reference save did not render current description and Markdown');
  assert.equal(await evaluate("document.querySelector('[data-wall-frame=card-reference] img[src^=\\\"https://example.invalid\\\"]')===null"),true);
  await open();
  await evaluate(`(()=>{const f=document.querySelector('.wall-editor-dialog form[data-note-attachments]'),b=f.elements.body,transfer=new DataTransfer();const raw=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aVTsAAAAASUVORK5CYII='),c=>c.charCodeAt(0));transfer.items.add(new File([raw],'notes-proof.png',{type:'image/png'}));b.dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,bubbles:true,cancelable:true}));return true})()`);
  await waitDOM("document.querySelector('.wall-editor-dialog textarea').value.includes('new-attachment:notes-proof.png')&&document.querySelector('.wall-editor-dialog input[type=file]').files.length===1",'note paste did not create pending inline attachment');
  await evaluate("document.querySelector('.wall-editor-dialog form[data-note-attachments]').requestSubmit()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('[data-card-reference-body] img[src^=\"/attachments/\"]')",'atomic note image did not render');
  await open();
  await submit(form,{description:'Synthetic reference short description',body:'## Changed shared reference'});
  await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('[data-wall-frame=card-reference] .post-body h2')?.textContent==='Changed shared reference' && document.getElementById('reference-revision-1')",'reference history not retained');
  await open();
  await submit(form,{expected_revision:'1',body:'Stale replacement must not apply'});
  await waitDOM("document.querySelector('.wall-editor-dialog:modal') && document.body.textContent.includes('Notes revision changed')",'stale reference did not preserve editor and report conflict');
  await evaluate("document.querySelector('.wall-editor-dialog [data-close-card-menu]').click()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')",'reference close failed');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("!location.search.includes('tab=reference') && document.querySelector('#reply') && document.querySelector('[data-wall-frame=description]').textContent.includes('Synthetic reference short description')",'reference description not visible from discussion');
  console.log('Native shared card reference and revision conflict passed');
}

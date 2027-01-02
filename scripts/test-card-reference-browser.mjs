import assert from 'node:assert/strict';

// Exercise the real Reference tab, modal edit, stale revision conflict and
// independent current description using the same native browser driver.
export async function testCardReferenceBrowser({path,evaluate,waitDOM,submit}) {
  await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')",'reference initial controls not ready');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("document.querySelector('[data-wall-frame=card-reference].long-card-description-preview h2')?.textContent==='Long Card Description'&&document.querySelector('[data-wall-frame=card-reference] summary')?.textContent==='Add long description'&&document.querySelector('[data-wall-frame=thread]')",'empty long description is not discoverable on Comments');
  assert.equal(await evaluate("document.querySelectorAll('[data-wall-frame=card-reference]').length===1&&!document.querySelector('.card-header [data-wall-frame=card-reference]')"),true,'description should not duplicate or grow the sticky header');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Description').click()");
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
  await evaluate(`(()=>{const f=document.querySelector('.wall-editor-dialog form[data-note-attachments]'),area=f.querySelector('[data-attachment-drop]'),hint=area.querySelector('.attachment-hint'),picker=f.elements.attachment,style=getComputedStyle(hint);
    if(!area.contains(picker)||style.fontStyle!=='italic'||Number(style.fontWeight)>=600||area.getBoundingClientRect().height<=0)throw Error('long description attachment hint is not a visible picker');
    const drop=new DataTransfer();drop.items.add(new File(['long description dropped proof'],'description-dropped.txt',{type:'text/plain'}));
    if(hint.dispatchEvent(new DragEvent('dragover',{dataTransfer:drop,bubbles:true,cancelable:true})))throw Error('long description hint dragover not handled');
    if(hint.dispatchEvent(new DragEvent('drop',{dataTransfer:drop,bubbles:true,cancelable:true})))throw Error('long description hint drop not handled');
    const paste=new DataTransfer();paste.items.add(new File(['long description pasted proof'],'description-pasted.txt',{type:'text/plain'}));picker.focus();
    if(picker.dispatchEvent(new ClipboardEvent('paste',{clipboardData:paste,bubbles:true,cancelable:true})))throw Error('long description picker paste not handled');
    return true;
  })()`);
  await waitDOM("document.querySelector('.wall-editor-dialog input[type=file]').files.length===3&&document.querySelector('.wall-editor-dialog textarea').value.includes('new-attachment:description-dropped.txt')&&document.querySelector('.wall-editor-dialog textarea').value.includes('new-attachment:description-pasted.txt')",'long description picker did not stage dropped and pasted files');

  await evaluate("document.querySelector('.wall-editor-dialog form[data-note-attachments]').requestSubmit()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('[data-card-reference-body] img[src^=\"/attachments/\"]')",'atomic note image did not render');
  assert.equal(await evaluate("Array.from(document.querySelectorAll('[data-card-reference-body] a')).filter(a=>a.href.includes('/attachments/')&&['description-dropped.txt','description-pasted.txt'].includes(a.textContent)).length"),2,'long description picker files did not render after save');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("!location.search.includes('tab=reference')&&document.querySelector('[data-card-reference-body] img[src^=\\\"/attachments/\\\"]')&&document.querySelector('[data-wall-frame=thread]')",'shared inline image missing from Comments description');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Description').click()");
  await waitDOM("location.search.includes('tab=reference')&&document.querySelector('[data-card-reference-body] img')",'full description did not retain image');
  await open();
  await submit(form,{description:'Synthetic reference short description',body:'## Changed shared reference'});
  await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('[data-wall-frame=card-reference] .post-body h2')?.textContent==='Changed shared reference' && document.getElementById('reference-revision-1')",'reference history not retained');
  await open();
  await submit(form,{expected_revision:'1',body:'Stale replacement must not apply'});
  await waitDOM("document.querySelector('.wall-editor-dialog:modal') && document.body.textContent.includes('Long Card Description revision changed')",'stale reference did not preserve editor and report conflict');
  await evaluate("document.querySelector('.wall-editor-dialog [data-close-card-menu]').click()");
  await waitDOM("!document.querySelector('.wall-editor-dialog')",'reference close failed');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("!location.search.includes('tab=reference') && document.querySelector('#reply') && document.querySelector('[data-wall-frame=description]').textContent.includes('Synthetic reference short description')",'reference description not visible from discussion');
  await waitDOM("document.querySelector('[data-card-reference-body] h2')?.textContent==='Changed shared reference'&&document.querySelector('[data-wall-frame=card-reference] summary')?.textContent==='Edit long description'",'current long description was not visible alongside Comments');
  await open();
  await submit(form,{body:'## Edited from Comments'});
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&!location.search.includes('tab=reference')&&document.querySelector('[data-wall-frame=thread]')&&document.querySelector('[data-card-reference-body] h2')?.textContent==='Edited from Comments'",'editing Long Card Description from Comments did not preserve view');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Description').click()");
  await waitDOM("location.search.includes('tab=reference')&&document.querySelector('[data-card-reference-body] h2')?.textContent==='Edited from Comments'&&document.getElementById('reference-revision-1')",'full description did not reflect shared edit/history');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("!location.search.includes('tab=reference')&&document.querySelector('#reply')&&document.querySelector('[data-card-reference-body] h2')?.textContent==='Edited from Comments'",'return to Comments failed');
  console.log('Native long card description, shared edit/history and revision conflict passed');
}

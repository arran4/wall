import assert from 'node:assert/strict';

export async function testCardEvidenceBrowser({path,send,evaluate,waitDOM,submit}) {
  const posts=await evaluate("document.querySelectorAll('[data-wall-frame=thread] .post').length");
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Evidence').click()");
  await waitDOM("location.search.includes('tab=evidence') && document.querySelector('[data-card-evidence]')",'evidence tab missing');
  await evaluate("document.querySelector('[data-card-evidence] details[data-dialog-editor] summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal form[data-evidence-upload]')",'direct upload modal missing');
  const fileCount=await evaluate(`(()=>{const form=document.querySelector('form[data-evidence-upload]'),transfer=new DataTransfer();const bytes=Uint8Array.from(atob('iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAIAAACQd1PeAAAADElEQVR4nGP4z8AAAAMBAQDJ/pLvAAAAAElFTkSuQmCC'),c=>c.charCodeAt(0));transfer.items.add(new File([bytes],'evidence-preview.png',{type:'image/png'}));transfer.items.add(new File(['native card evidence bytes'],'evidence.log',{type:'text/plain'}));for(let i=0;i<11;i++)transfer.items.add(new File(['file '+i],'extra-'+i+'.txt',{type:'text/plain'}));form.elements.attachment.files=transfer.files;form.elements.attachment.dispatchEvent(new Event('change',{bubbles:true}));return form.elements.attachment.files.length})()`);
  assert.equal(fileCount,13,"default editor must not reject the thirteenth file");
  await waitDOM("document.querySelector('form[data-evidence-upload] [data-staged-files]').textContent.includes('evidence.log')",'direct file selection did not stage');
  await submit(path+'/evidence',{});
  await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('.evidence-list').textContent.includes('evidence.log') && document.querySelector('.evidence-list').textContent.includes('Direct card evidence') && document.querySelector('.evidence-list').textContent.includes('extra-10.txt')",'direct upload not saved');
  const logURL=await evaluate("Array.from(document.querySelectorAll('.evidence-list a')).find(a=>a.textContent==='evidence.log').href");
  const downloaded=await send('Runtime.evaluate',{expression:`fetch(${JSON.stringify(logURL)}).then(r=>r.text())`,awaitPromise:true,returnByValue:true});assert.equal(downloaded.result.value,'native card evidence bytes');
  await waitDOM("document.querySelector('.evidence-list [data-wall-view-image]')",'evidence image viewer not equipped');
  await evaluate("document.querySelector('.evidence-list [data-wall-view-image]').click()");
  await waitDOM("document.querySelector('#wall-image-viewer:modal')",'evidence image viewer did not open');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('#wall-image-viewer:modal')",'evidence viewer did not close');
  await evaluate("document.querySelector('input[name=evidence_q]').value='evidence.log';document.querySelector('input[name=evidence_q]').form.requestSubmit()");
  await waitDOM("location.search.includes('evidence_q=evidence.log') && document.querySelector('.evidence-list').textContent.includes('evidence.log') && !document.querySelector('.evidence-list').textContent.includes('evidence-preview.png')",'evidence name search failed');
  await evaluate("Array.from(document.querySelectorAll('[data-card-evidence] details[data-dialog-editor] summary')).find(e=>e.textContent==='Add evidence link').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal form[action$=\"/links\"]')",'typed evidence link modal missing');
  await submit(path+'/links',{relationship:'source',url:'https://example.invalid/evidence-reference',label:'Synthetic evidence link'});
  await waitDOM("!document.querySelector('.wall-editor-dialog') && location.search.includes('tab=evidence') && document.querySelector('[data-card-evidence]').textContent.includes('Synthetic evidence link')",'typed evidence link did not return to evidence index');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Reference').click()");
  await waitDOM("document.querySelector('[data-wall-frame=card-reference] details[data-dialog-editor]')",'reference after evidence missing');
  await evaluate("document.querySelector('[data-wall-frame=card-reference] details[data-dialog-editor] summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal')",'reference edit modal missing');
  await submit(path+'/reference',{body:'## Evidence note\n![Screenshot](attachment:evidence-preview.png)\n[log](attachment:evidence.log)'});
  await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('[data-card-reference-body] img[src^=\\\"/attachments/\\\"]') && document.querySelector('[data-card-reference-body] a[href$=\\\"?download=1\\\"]')",'existing direct evidence did not resolve in reference Markdown');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("document.querySelector('#reply')",'discussion missing after evidence');
  assert.equal(await evaluate("document.querySelectorAll('[data-wall-frame=thread] .post').length"),posts,'direct evidence must not create a dummy comment');
  console.log('Native card evidence upload, preview, search, reference and discussion preservation passed');
}

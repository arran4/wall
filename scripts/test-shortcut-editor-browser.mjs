import assert from 'node:assert/strict';

export async function testShortcutEditorBrowser({base,send,evaluate,waitDOM}){
 await send('Page.navigate',{url:base+'/settings/queue'});
 await waitDOM("document.readyState==='complete' && document.querySelectorAll('form[data-shortcut-row]').length>3",'filter editor not rendered');
 await evaluate(`(()=>{
  const forms=document.querySelectorAll('form[data-shortcut-row]');
  window.filterDraft=forms[0];window.filterOriginal=filterDraft.elements.query.value;
  filterDraft.elements.query.value='=Tag(pilot:browser)';filterDraft.elements.query.dispatchEvent(new Event('input',{bubbles:true}));
  const row=forms[1];row.elements.name.value='Agent queues test';row.elements.name.dispatchEvent(new Event('input',{bubbles:true}));row.querySelector('button[value=save-one]').click()
 })()`);
 await waitDOM("document.querySelectorAll('form[data-shortcut-row]')[1].querySelector('legend').textContent==='Agent queues test' && document.querySelectorAll('form[data-shortcut-row]')[1].querySelector('[data-shortcut-status]').textContent==='Saved.'",'individual save failed');
 assert.equal(await evaluate("filterDraft===document.querySelector('form[data-shortcut-row]') && filterDraft.elements.query.value==='=Tag(pilot:browser)'"),true);
 await waitDOM("filterDraft.querySelector('[data-inline-preview-cards]').textContent.includes('Synthetic browser discussion')",'typed draft did not update inline preview');
 await evaluate("filterDraft.elements.query.value='=Unknown(';filterDraft.elements.query.dispatchEvent(new Event('input',{bubbles:true}))");
 await waitDOM("filterDraft.querySelector('[data-inline-preview-message]').textContent.includes('Previous valid preview retained')",'invalid draft did not preserve inline preview');
 assert.ok(await evaluate("filterDraft.querySelector('[data-inline-preview-cards]').textContent.includes('Synthetic browser discussion')"),'invalid formula lost previous valid result');
 await evaluate("filterDraft.elements.query.value='=Tag(pilot:browser)';filterDraft.elements.query.dispatchEvent(new Event('input',{bubbles:true}))");
 await waitDOM("filterDraft.querySelector('[data-inline-preview-message]').textContent.includes('matching cards')",'inline preview did not recover');
 await evaluate("filterDraft.querySelector('[data-shortcut-preview]').click()");
 await waitDOM("document.querySelector('#shortcut-preview-dialog').open && document.querySelector('[data-preview-cards]').textContent.includes('Synthetic browser discussion')",'unsaved formula preview missing');
 await evaluate("document.querySelector('[data-preview-close]').click()");
 await waitDOM("document.activeElement===filterDraft.querySelector('[data-shortcut-preview]')",'preview focus not restored');
 // Close then reopen the real modal. Hold the real read-only preview response
 // and deliver a stale queued close while the second session is already open.
 await evaluate(`(()=>{const original=window.fetch;window.releaseShortcutPreview=null;window.fetch=(url,options)=>{const result=original.call(window,url,options);if(String(url).endsWith('/settings/queue/preview'))return new Promise(resolve=>{window.releaseShortcutPreview=()=>{window.fetch=original;resolve(result)}});return result};filterDraft.querySelector('[data-shortcut-preview]').click();return true})()`);
 await waitDOM("document.querySelector('#shortcut-preview-dialog').open&&typeof window.releaseShortcutPreview==='function'","second modal preview not delayed");
 await evaluate("document.querySelector('#shortcut-preview-dialog').dispatchEvent(new Event('close'));window.releaseShortcutPreview()");
 await waitDOM("document.querySelector('#shortcut-preview-dialog').open&&document.querySelector('[data-preview-cards]').textContent.includes('Synthetic browser discussion')",'stale preview close discarded the reopened search');
 await evaluate("document.querySelector('[data-preview-close]').click()");
 await waitDOM("document.activeElement===filterDraft.querySelector('[data-shortcut-preview]')",'reopened preview focus not restored');

 await evaluate("filterDraft.elements.query.value=filterOriginal;filterDraft.elements.query.dispatchEvent(new Event('input',{bubbles:true}));filterDraft.querySelector('button[value=save-one]').click()");
 await waitDOM("document.querySelector('form[data-shortcut-row] [data-shortcut-status]').textContent==='Saved.'",'draft restoration failed');
 await evaluate("const second=document.querySelectorAll('form[data-shortcut-row]')[1];second.elements.name.value='Agent queues';second.elements.name.dispatchEvent(new Event('input',{bubbles:true}));second.querySelector('button[value=save-one]').click()");
 await waitDOM("document.querySelectorAll('form[data-shortcut-row]')[1].querySelector('legend').textContent==='Agent queues'",'second shortcut restoration failed');
 await send('Page.navigate',{url:base+'/settings/groups'});
 await waitDOM("document.readyState==='complete' && document.querySelector('form[data-shortcut-load]')",'group preset editor missing');
 await evaluate(`(()=>{const form=document.querySelector('[data-shortcut-load]'); form.elements.pack.value='minimal';form.elements.mode.value='replace';form.querySelector('button[type=submit]').click()})()`);
 await waitDOM("document.querySelector('#shortcut-load-dialog').open && !document.querySelector('[data-load-confirm]').disabled && document.querySelectorAll('[data-load-rows] li').length===3",'minimal preview failed');
 // Real close and immediate reopen, without allowing the queued close
 // event to run first. Explicitly replay an old close after the next plan is
 // enabled to deterministically reproduce the otherwise timing-dependent race.
 assert.equal(await evaluate("(()=>{document.querySelector('[data-load-close]').click();const closed=!document.querySelector('#shortcut-load-dialog').open;document.querySelector('[data-shortcut-load] button[type=submit]').click();return closed})()"),true,'pack cancel failed');
 await waitDOM("document.querySelector('#shortcut-load-dialog').open && !document.querySelector('[data-load-confirm]').disabled && document.querySelectorAll('[data-load-rows] li').length===3",'repeat pack preview failed');
 await evaluate("document.querySelector('#shortcut-load-dialog').dispatchEvent(new Event('close'));document.querySelector('[data-load-confirm]').click()");
 await waitDOM("!document.querySelector('#shortcut-load-dialog').open && document.querySelectorAll('form[data-shortcut-row]:not([data-shortcut-new])').length===3 && document.querySelector('[data-shortcut-page-status]').textContent==='Filter pack applied.'",'minimal replace failed after stale close');
 await evaluate(`(()=>{const form=document.querySelector('[data-shortcut-load]');form.elements.source.value='csv';form.elements.mode.value='append';form.elements.csv.value='name,position,query\\nCSV group proof,1,=Status(blocked)';form.querySelector('button[type=submit]').click()})()`);
 await waitDOM("!document.querySelector('[data-load-confirm]').disabled && document.querySelector('[data-load-rows]').textContent.includes('CSV group proof')",'CSV append preview failed');
 await evaluate("document.querySelector('[data-load-confirm]').click()");
 await waitDOM("!document.querySelector('#shortcut-load-dialog').open && [...document.querySelectorAll('form[data-shortcut-row] legend')].some(x=>x.textContent==='CSV group proof')",'CSV append failed');
 await send('Page.navigate',{url:base+'/settings/queue'});
 await waitDOM("document.body.textContent.includes('Browser pilot filter') && !document.body.textContent.includes('CSV group proof')",'group settings leaked into queue');
 console.log('Native independent shortcut edits, unsaved search preview, preset confirmation and scoped CSV append passed');
}

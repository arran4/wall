import assert from 'node:assert/strict';

export async function testStatusPopout({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'status fixture capture missing');
 await submit('/cards',{title:'Status popup fixture',body:'A required action',post_kind:'action'});
 await waitDOM("document.querySelector('h1')?.textContent==='Status popup fixture'&&document.querySelector('[data-status-editor]')",'status fixture missing');
 await evaluate("(()=>{const f=document.querySelector('#reply form');window.statusDraft=f;window.statusRev=f.elements.reply_revision.value;((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));f.elements.body.value='Keep unsent status draft';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));document.querySelector('[data-status-editor]>summary').click();return true})()");
 await waitDOM("document.querySelector('[data-status-editor][open] select[name=status]')&&!document.querySelector('.wall-editor-dialog:modal')",'status did not open locally');
 assert.ok(await evaluate("document.querySelector('[data-status-form] [data-status-change]').disabled&&document.querySelector('[data-status-reason]').hidden"),'initial status or reason not compact');
 const choose=async(value)=>evaluate(`(()=>{const f=document.querySelector('[data-status-editor][open] form');f.elements.status.value=${JSON.stringify(value)};f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));return true})()`);
 await choose('done');
 await evaluate("document.querySelector('[data-status-editor][open] form').requestSubmit()");
 await waitDOM("document.querySelector('[data-close-review-dialog]:modal [data-close-review-form]')",'guarded close review did not open');
 assert.ok(await evaluate("document.querySelector('[data-close-review-form] select').value===''&&document.querySelector('[data-close-review-form] textarea').value===''"));
 await evaluate("document.querySelector('[data-close-review-dialog] [data-close-review-cancel]').click()");
 await waitDOM("!document.querySelector('[data-close-review-dialog]:modal')",'review cancel failed');
 assert.ok(await evaluate("document.querySelector('.state-pill.inbox')&&window.statusDraft===document.querySelector('#reply form')&&window.statusDraft.elements.body.value==='Keep unsent status draft'&&document.querySelector('[data-status-form] select').value==='done'"),'rejected close changed state, dropped draft or selection');
 await evaluate("if(!document.querySelector('[data-status-editor]').open)document.querySelector('[data-status-editor]>summary').click()");
 await choose('failed');
 assert.ok(await evaluate("!document.querySelector('[data-status-reason]').hidden&&document.querySelector('[data-status-form] input[name=status_reason]').required&&document.querySelector('[data-status-error]').hidden"));
 await evaluate("document.querySelector('[data-status-editor][open] form').requestSubmit()");
 await waitDOM("document.querySelector('[data-status-error]')?.textContent.includes('Enter a reason')&&document.querySelector('input[name=status_reason]').getAttribute('aria-invalid')==='true'",'required reason not highlighted');
 await evaluate("(()=>{const f=document.querySelector('[data-status-editor][open] form');f.elements.status_reason.value='Owner decided not to continue test';f.elements.status_reason.dispatchEvent(new Event('input',{bubbles:true}));f.requestSubmit();return true})()");
 await waitDOM("document.querySelector('.state-pill.failed')&&!document.querySelector('[data-status-editor][open]')",'explicit status did not commit');
 assert.ok(await evaluate("window.statusDraft===document.querySelector('#reply form')&&window.statusDraft.elements.reply_revision.value===window.statusRev&&window.statusDraft.elements.body.value==='Keep unsent status draft'"),'status success discarded/rebased reply');
 await evaluate("document.querySelector('[data-status-editor]>summary').click()");
 await choose('inbox');
 await waitDOM("document.querySelector('[data-status-reason]').hidden&&document.querySelector('input[name=status_reason]').disabled",'reason incorrectly required on reopen');
 await evaluate("document.querySelector('[data-status-editor][open] form').requestSubmit()");
 await waitDOM("document.querySelector('.state-pill.inbox')&&!document.querySelector('[data-status-editor][open]')",'explicit reopen failed');
 await evaluate("document.querySelector('[data-status-editor]>summary').click();document.querySelector('[data-status-form] select').focus()");
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await waitDOM("!document.querySelector('[data-status-editor][open]')&&document.activeElement.matches('[data-status-editor]>summary')",'Escape/focus failed');
 // The same top entry point now records verified outcomes and closes.
 await evaluate("document.querySelector('[data-status-editor]>summary').click();document.querySelector('[data-status-editor][open] [data-open-close-review]').click()");
 await waitDOM("document.querySelector('[data-close-review-dialog]:modal [data-close-review-form]')",'explicit close review link failed');
 await evaluate(`(()=>{const f=document.querySelector('[data-close-review-form]'); const select=f.querySelector('select[name^=outcome_]');select.value='completed';f.querySelector('textarea[name^=evidence_]').value='Verified synthetic action';f.elements.reason.value='Verified synthetic objective';return true})()`);
 // A draft is still open. The standalone branch must not discard it on error;
 // the combined rapid footer preserves it on successful navigation.
 await evaluate("window.confirm=()=>true;document.querySelector('[data-close-review-form]').requestSubmit()");
 await waitDOM("document.querySelector('.state-pill.done')&&!document.querySelector('[data-close-review-dialog]:modal')",'review did not close card');
 assert.ok(await evaluate("document.querySelector('#reply form').elements.body.value==='Keep unsent status draft'"),'review closure discarded unsent reply draft');
 await evaluate(`(()=>{const saved=window.confirm;window.confirm=()=>true;const a=document.createElement("a");a.href=${JSON.stringify(path)};a.dataset.nav="";document.body.append(a);a.click();a.remove();window.confirm=saved;return true})()`);
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.querySelector('#reply')",'status fixture return failed');
 console.log('Native compact status dropdown, explicit review/cancel/close, required reason, guarded reopen, and exact reply draft passed');
}

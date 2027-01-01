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
 await waitDOM("document.querySelector('[data-status-editor][open] [data-status-error]')?.textContent.includes('Resolve the remaining actionable comments')&&document.querySelector('[data-status-form] select').getAttribute('aria-invalid')==='true'",'guard error not inline');
 assert.ok(await evaluate("document.querySelector('.state-pill.inbox')&&window.statusDraft===document.querySelector('#reply form')&&window.statusDraft.elements.body.value==='Keep unsent status draft'&&document.querySelector('[data-status-form] select').value==='done'"),'rejected close changed state, dropped draft or selection');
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
 await evaluate(`(()=>{const saved=window.confirm;window.confirm=()=>true;const a=document.createElement("a");a.href=${JSON.stringify(path)};a.dataset.nav="";document.body.append(a);a.click();a.remove();window.confirm=saved;return true})()`);
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.querySelector('#reply')",'status fixture return failed');
 console.log('Native compact status dropdown, inline rejected close/required reason, guarded reopen, focus and exact reply draft passed');
}

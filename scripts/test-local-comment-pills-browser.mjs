import assert from 'node:assert/strict';

export async function testLocalCommentPills({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'local pill capture missing');
 await submit('/cards',{title:'Local pill fixture',body:'Initial informational comment',post_kind:'information'});
 await waitDOM("document.querySelector('h1')?.textContent==='Local pill fixture'&&document.querySelector('[data-comment-role-editor]')",'local pill card missing');
 await evaluate("(()=>{const summary=document.querySelector('[data-comment-role-editor]>summary'),post=summary.closest('.post').closest('[id^=post-]');if(post.matches('details'))post.open=true;summary.focus();return true})()");
 await waitDOM("document.activeElement.matches('[data-comment-role-editor]>summary')",'role trigger not focusable');
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
 await waitDOM("document.querySelector('[data-comment-role-editor][open] button[value=action]')&&!document.querySelector('.wall-editor-dialog:modal')",'role did not open anchored');
 await evaluate("document.querySelector('[data-comment-role-editor][open] button[value=action]').click()");
 await waitDOM("document.querySelector('[data-comment-role-editor] input[name=expected_kind]')?.value==='action'&&!document.querySelector('[data-comment-role-editor][open]')",'role change not committed');
 await evaluate("(()=>{const f=document.querySelector('#reply form');window.pillDraft=f;window.pillRev=f.elements.reply_revision.value;window.pillEvent=f.elements.reply_event.value;((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));f.elements.body.value='Keep this unsent reply';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));document.querySelector('[data-comment-label-editor]>summary').click();return true})()");
 await waitDOM("document.querySelector('[data-comment-label-editor][open] .chip-entry input')&&!document.querySelector('.wall-editor-dialog')",'local label chips unavailable');
 await evaluate("(()=>{const menu=document.querySelector('[data-comment-label-editor][open]'),entry=menu.querySelector('.chip-entry input'),add=menu.querySelector('.chip-entry button');for(const v of ['review','merge']){entry.value=v;entry.dispatchEvent(new Event('input',{bubbles:true}));add.click()}menu.querySelector('form').requestSubmit();return true})()");
 await waitDOM("['review','merge'].every(v=>[...document.querySelectorAll('[data-comment-label-editor]>summary .workflow-pill')].some(p=>p.textContent===v))&&!document.querySelector('[data-comment-label-editor][open]')",'label save failed');
 assert.ok(await evaluate("window.pillDraft===document.querySelector('#reply form')&&window.pillDraft.elements.body.value==='Keep this unsent reply'&&window.pillDraft.elements.reply_revision.value===window.pillRev&&window.pillDraft.elements.reply_event.value===window.pillEvent"),'local save destroyed or silently rebased unsent reply');
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:780,deviceScaleFactor:1,mobile:false});
 await evaluate("document.querySelector('[data-comment-label-editor]>summary .workflow-pill').click()");
 await waitDOM("document.querySelector('[data-comment-label-editor][open] .chip-list button[aria-label=\"Remove review\"]')",'click label did not open local editor');
 assert.ok(await evaluate("(()=>{const r=document.querySelector('[data-comment-label-editor][open] .card-popover').getBoundingClientRect();return r.width<=innerWidth&&r.left>=0&&r.right<=innerWidth+1})()"),'popover overflows narrow screen');
 await evaluate("document.querySelector('[data-comment-label-editor][open] .chip-list button[aria-label=\"Remove review\"]').click();document.querySelector('h1').click()");
 assert.ok(await evaluate("!document.querySelector('[data-comment-label-editor][open]')"),'outside click did not close local popover');
 await evaluate("document.querySelector('[data-comment-label-editor]>summary').click()");
 assert.ok(await evaluate("!document.querySelector('[data-comment-label-editor][open] .chip-list button[aria-label=\"Remove review\"]')"),'unsaved local edit reset on outside click');
 await evaluate("(()=>{const reply=window.pillDraft;void fetch(reply.action,{method:'POST',body:new URLSearchParams({csrf:reply.elements.csrf.value,body:'Live while local menu open',post_kind:'information'})});return true})()");
 // The local label save above intentionally retained the original reply
 // revision. A subsequent full frame would rebase that stale draft, so the
 // scoped guard is still required here (not merely because a menu is open).
 const storedRevision=await send('Runtime.evaluate',{expression:"fetch(location.pathname).then(r=>r.text()).then(h=>new DOMParser().parseFromString(h,'text/html').querySelector('#reply form').elements.reply_revision.value)",awaitPromise:true,returnByValue:true});
 assert.notEqual(storedRevision.result.value,await evaluate('window.pillRev'),'fixture must have an actually stale protected reply guard');
 await waitDOM("document.getElementById('updates').textContent.includes('Apply update')&&document.querySelector('[data-comment-label-editor][open]')&&window.pillDraft===document.querySelector('#reply form')&&window.pillDraft.elements.reply_revision.value===window.pillRev",'live update displaced local menu or rebased stale reply guard');
 await evaluate("document.querySelector('[data-comment-label-editor][open] .chip-entry input').focus()");
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
 await waitDOM("!document.querySelector('[data-comment-label-editor][open]')&&document.activeElement.matches('[data-comment-label-editor]>summary')",'Escape did not restore local trigger');
 assert.ok(await evaluate("window.pillDraft.elements.body.value==='Keep this unsent reply'&&document.querySelector('[data-comment-label-editor] .chip-list button[aria-label=\"Remove review\"]')"),'cancel lost reply or committed label removal');
 await send('Emulation.clearDeviceMetricsOverride');
 await evaluate(`(()=>{const saved=window.confirm;window.confirm=()=>true;const a=document.createElement("a");a.href=${JSON.stringify(path)};a.dataset.nav="";document.body.append(a);a.click();a.remove();window.confirm=saved;return true})()`);
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'&&document.querySelector('#reply')",'local pill test return failed');
 console.log('Native local role and label chips, preserved reply guard, WSS, outside click, narrow layout and keyboard focus passed');
}

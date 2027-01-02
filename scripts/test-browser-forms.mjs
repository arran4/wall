// Exercise native browser form navigation, not an HTTP client supplying Origin.
import assert from 'node:assert/strict';
import {nativeDOMCondition} from './native-browser-readiness.mjs';
import {testSharingBrowser} from './test-sharing-browser.mjs';
import {testCardEditBrowser} from './test-card-edit-browser.mjs';
import {testCardLayout} from './test-card-layout-browser.mjs';
import {testReplySizingBrowser} from './test-reply-sizing-browser.mjs';
import {testVersionReloadBrowser} from './test-version-reload-browser.mjs';
import {testReplyRecoveryBrowser} from './test-reply-recovery-browser.mjs';
import {testClosedCardBrowser} from './test-closed-card-browser.mjs';
import {testNavigationContextBrowser} from './test-navigation-context-browser.mjs';

import {testLiveReconnectBrowser} from './test-live-reconnect-browser.mjs';
import {testRelationshipCount} from './test-relationship-count-browser.mjs';
import {testLocalCommentPills} from './test-local-comment-pills-browser.mjs';
import {testAtomicSupersede} from './test-atomic-supersede-browser.mjs';
import {testIntegrityBrowser} from './test-integrity-browser.mjs';
import {testEffectiveGuidanceCopy} from './test-guidance-copy-browser.mjs';
import {testStatusPopout} from './test-status-popout-browser.mjs';
import {testWaitingKindBrowser} from './test-waiting-kind-browser.mjs';
import {testCrossTabReadPush} from './test-cross-tab-read-push-browser.mjs';
import {testSameCardReplyPush} from './test-same-card-reply-push-browser.mjs';
import {testCardTitleCounter} from './test-card-title-counter-browser.mjs';
import {testStickyRecipients} from './test-sticky-recipients-browser.mjs';
import {testAfterReplyNavigation} from './test-after-reply-navigation-browser.mjs';
import {testHeaderOptions} from './test-header-options-browser.mjs';
import {testKeyboardShortcutsBrowser} from './test-keyboard-shortcuts-browser.mjs';
import {testQueryActionLinks} from './test-query-action-links-browser.mjs';
import {testTimedBrowser} from './test-timed-browser.mjs';
import {testResourceCheckBrowser} from './test-resource-check-browser.mjs';
import {testCardDispositionBrowser} from './test-card-disposition-browser.mjs';
import {testSkippedBrowser} from './test-skipped-browser.mjs';
import {testGroupBrowser} from './test-group-browser.mjs';
import {testQueryTrayBrowser} from './test-query-tray-browser.mjs';
import {testShortcutEditorBrowser} from './test-shortcut-editor-browser.mjs';
import {testBulkReadBrowser} from "./test-bulk-read-browser.mjs";
import {testRapidFooter} from "./test-rapid-footer-browser.mjs";
import {testQueueRowActions} from './test-queue-row-actions-browser.mjs';
import {testActivityLeaseBrowser} from './test-activity-lease-browser.mjs';

import {testAccountMenuLayer} from './test-account-menu-layer-browser.mjs';
import {testCardReferenceBrowser} from './test-card-reference-browser.mjs';
import {testMarkdownTable} from './test-markdown-table-browser.mjs';
import {testHumanAuthorBrowser} from './test-human-author-browser.mjs';
import {testOwnerCommentEditBrowser} from './test-owner-comment-edit-browser.mjs';
import {testCardEvidenceBrowser} from './test-card-evidence-browser.mjs';
import {testStagedAttachmentsBrowser} from './test-staged-attachments-browser.mjs';
import {testRuleEditorBrowser} from './test-rule-editor-browser.mjs';
import {testActionWebhookBrowser} from './test-action-webhook-browser.mjs';
import {createHash,createHmac} from 'node:crypto';
import {createServer} from 'node:http';
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, rm} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';

const base = process.argv[2];
assert.ok(['localhost','127.0.0.1'].includes(new URL(base).hostname), 'synthetic loopback instance only');
const profile = await mkdtemp(join(tmpdir(), 'wall-chrome-'));
const browser = spawn(process.env.CHROME_PATH || 'google-chrome', [
  '--headless', '--no-sandbox', '--disable-dev-shm-usage', '--no-first-run',
  '--disable-background-networking', '--remote-debugging-port=0', '--user-data-dir='+profile,
  'about:blank',
], {stdio: 'ignore'});
let launchError;
browser.on('error', error => { launchError = error; });
let socket;
let callback;
const pending = new Map();
let seq = 0, delayedPostBlockRequests = 0, delayedNavigationModuleRequests = 0;
let timezoneResponse, expectedReloadWarning=false, heldNavigationModule=null;
const observedFrames=[];
async function waitFor(read, message) {
  const deadline = Date.now() + 20000;
  while (Date.now() < deadline) {
    if (launchError) throw launchError;
    try {
      const result = await read();
      if (result) return result;
    } catch (error) {
      if (launchError) throw launchError;
    }
    await delay(100);
  }
  throw Error(message);
}
function send(method, params = {}) {
  const id = ++seq;
  return new Promise((resolve, reject) => {
    const timer = setTimeout(() => {pending.delete(id);reject(Error(method+' timed out'));}, 10000);
    pending.set(id, {resolve, reject, timer});
    socket.send(JSON.stringify({id, method, params}));
  });
}
async function evaluate(expression) {
  const answer = await send('Runtime.evaluate', {expression, returnByValue: true});
  if (answer.exceptionDetails) throw Error(answer.exceptionDetails.exception?.description ?? answer.exceptionDetails.text);
  return answer.result?.value;
}
async function waitDOM(expression, description, options) {
  try {
    return await waitFor(() => evaluate(nativeDOMCondition(expression, options)), description);
  } catch (error) {
    // Capture synthetic fixture state on timeout instead of guessing whether
    // the next failure was an absent selector, deferred script, dialog or focus.
    const diagnostic = await evaluate(`JSON.stringify({
      pathname:location.pathname,ready:document.readyState,
      controls:document.documentElement.classList.contains("has-post-block-controls"),
      sockets:window.historyProofSockets?.map(s=>s.readyState),
      update:document.getElementById("updates")?.textContent,
      dialogs:[...document.querySelectorAll("dialog")].map(d=>({class:d.className,open:d.open})),
      active:document.activeElement?.outerHTML.slice(0,200)
    })`).catch(()=>"(document unavailable)");
    throw Error(error.message+": "+diagnostic,{cause:error});
  }
}
async function submit(path, fields) {
  const selector = 'form[action="'+path+'"]';
  await waitDOM('Boolean(document.querySelector('+JSON.stringify(selector)+'))', 'form missing: '+path);
  await evaluate(`(() => {
    const forms=[...document.querySelectorAll(${JSON.stringify(selector)})];const form=forms.find(f=>f.closest("dialog:modal"))||forms.find(f=>f.getClientRects().length>0)||forms.find(f=>!f.closest("[data-card-edit]"))||forms[0];if(form.matches("[data-reply]"))((t)=>{if(t&&!t.checked)t.click()})(document.querySelector("[data-with-reply]"));
    let submitter;
    for (const [name,value] of Object.entries(${JSON.stringify(fields)})) {
      const button=[...form.querySelectorAll('button[name]')].find(b=>b.name===name&&b.value===value);if(button){submitter=button;continue;}
      const input=form.elements.namedItem(name);
      if (!input) throw Error('missing field '+name);
      input.value=value;
    }
    form.requestSubmit(submitter);
    return true;
  })()`).catch(error => {
    // A native navigation can destroy the old JavaScript execution context.
    if (!String(error).includes('context') && !String(error).includes('target')) throw error;
  });
}
try {
  const port = await waitFor(async () => (await readFile(join(profile, 'DevToolsActivePort'), 'utf8')).split('\n')[0], 'Chrome did not start');
  const target = await fetch('http://127.0.0.1:'+port+'/json/new?about:blank', {method:'PUT'}).then(r=>r.json());
  assert.ok(target.webSocketDebuggerUrl);
  socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve,reject) => { socket.addEventListener('open',resolve,{once:true});socket.addEventListener('error',reject,{once:true}); });
  socket.addEventListener('message', event => {
    const msg=JSON.parse(event.data);
    if(msg.method==="Page.javascriptDialogOpening"){if(expectedReloadWarning&&msg.params.type==="beforeunload"){expectedReloadWarning=false;send("Page.handleJavaScriptDialog",{accept:true}).catch(()=>{})}else console.error("Unexpected native dialog:",msg.params.type,msg.params.message);}
    if(msg.method==="Network.webSocketFrameReceived"){try{const f=JSON.parse(msg.params.response.payloadData);if(f.type==="fragment")observedFrames.push(f)}catch{}}
    if(msg.method==="Fetch.requestPaused"){
      if(msg.params.request.url.endsWith("/settings/timezone/auto")){timezoneResponse=msg.params;return;}
      if(msg.params.request.url.endsWith("/assets/post-blocks.mjs"))delayedPostBlockRequests++;
      if(msg.params.request.url.endsWith("/assets/wall.js")){
        delayedNavigationModuleRequests++;
        if(heldNavigationModule){heldNavigationModule.requestId=msg.params.requestId;return;}
      }
      setTimeout(()=>send("Fetch.continueRequest",{requestId:msg.params.requestId}).catch(()=>{}),750);
      return;
    }
    const item=pending.get(msg.id);
    if (!item) return;
    pending.delete(msg.id);clearTimeout(item.timer);
    if(msg.error) item.reject(Error(msg.error.message)); else item.resolve(msg.result);
  });
  await send('Page.enable');
  await send('Network.enable');
  await send('Page.addScriptToEvaluateOnNewDocument',{source:`{ const NativeSocket=window.WebSocket; window.historyProofSockets=[]; window.WebSocket=class extends NativeSocket { constructor(...args){super(...args);window.historyProofSockets.push(this)} }; }`});
  await send('Emulation.setTimezoneOverride',{timezoneId:'Asia/Tokyo'});
  await send('Fetch.enable',{patterns:[{urlPattern:'*/settings/timezone/auto',requestStage:'Response'}]});
  await send('Page.navigate',{url:base+'/login'});
  const password='synthetic-browser-password-123';
  await submit('/bootstrap',{token:'synthetic-ci-only-bootstrap-token',username:'initial-fixture',password,confirm:password});
  await waitDOM("Boolean(document.querySelector('form[action=\"/logout\"]'))", 'native bootstrap rejected');
  console.log('Native bootstrap passed');
  // A late preference response must not reload the authenticated document.
  // Let the normal scoped WSS snapshot render the saved zone while the HTTP
  // response is paused, then open capture and release the response.
  await waitFor(()=>timezoneResponse,'automatic time zone request missing');
  assert.equal(timezoneResponse.responseStatusCode,204);
  await waitDOM("Boolean(document.querySelector('form[action=\"/cards\"] .chip-editor')) && document.querySelector('form[action=\"/cards\"]').textContent.includes('Asia/Tokyo')",'saved time zone not rendered through WSS');
  await evaluate("window.__wallTimezoneDocumentProbe=true;document.querySelector('form[action=\"/cards\"]').closest('details').open=true;true");
  await send('Fetch.continueResponse',{requestId:timezoneResponse.requestId});
  await send('Fetch.disable');
  await delay(1000);
  assert.equal(await evaluate("window.__wallTimezoneDocumentProbe===true && document.querySelector('form[action=\"/cards\"]')?.closest('details')?.open"),true,'late timezone detection replaced the document or capture');
  console.log('Native timezone detection preserved the authenticated capture');
  await submit('/logout',{});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"]'))", 'native logout rejected');
  await delay(1100); // existing auth attempt rate limit
  await submit('/login',{username:'initial-fixture',password});
  await waitDOM("Boolean(document.querySelector('form[action=\"/logout\"]'))", 'native login rejected');
  console.log('Native logout and login passed');
  // New discussion shares the attachment editor and exact-tag chips.
  await waitDOM("document.querySelector('form[action=\"/cards\"] .chip-editor')",'capture chips missing');
  await evaluate(`(() => {
    const form=document.querySelector('form[action="/cards"]');
    form.closest('details').open=true;
    const label=form.elements.labels.closest('label'), editor=label.nextElementSibling;
    const input=editor.querySelector('input');
    input.value='needs-triage';input.dispatchEvent(new Event('input',{bubbles:true}));
    editor.querySelector('.chip-entry button').click();
    input.value='extra';input.dispatchEvent(new Event('input',{bubbles:true}));
    editor.querySelector('.chip-entry button').click();
    form.querySelector('[data-capture-chips="workflow"] [aria-label="Remove extra"]').click();
    if(form.elements.labels.value!=='needs-triage'||!form.querySelector('[data-capture-chips="workflow"] .workflow-pill'))throw Error('chip submission or header pill mismatch');
    const textarea=form.elements.body;
    textarea.value='Initial capture file';textarea.setSelectionRange(textarea.value.length,textarea.value.length);
    const transfer=new DataTransfer();transfer.items.add(new File(['capture contents'],'capture.log',{type:'text/plain'}));
    textarea.dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,bubbles:true,cancelable:true}));
    form.requestSubmit();
    return true;
  })()`);
  await waitDOM("location.pathname.startsWith('/cards/') && document.querySelector('h1').textContent==='Initial capture file' && document.querySelector('.markdown-body a[href^=\"/attachments/\"]') && Array.from(document.querySelectorAll('.workflow-pill')).some(e=>e.textContent==='needs-triage')",'capture attachment or label missing');
  assert.ok(await evaluate("(()=>{const g=document.querySelector('.card-pills .workflow-label-group');return g?.getAttribute('role')==='group'&&g.getAttribute('aria-label')==='Workflow labels'&&g.querySelector('[data-wall-frame=labels-editor]>summary')?.textContent==='Labels +'&&g.querySelector('[data-wall-frame=pill-workflow-needs-triage]>summary')?.textContent==='needs-triage'&&!g.querySelector('.access-pill,.state-pill,.unread-pill,[data-wall-frame=next-actor-display]')})()"),'card workflow labels not grouped independently');
  const capturePath=await evaluate("location.pathname");
  // The chip editor moves into the existing modal and resets on cancel.
  await waitDOM("document.querySelector('.card-header input[data-chip-editor] ~ *') || document.querySelector('.card-header .chip-editor')",'card chip editor missing');
  await evaluate("Array.from(document.querySelectorAll('.card-menu summary')).find(e=>e.textContent==='Labels +').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal .chip-editor')",'label editor not modal');
  await evaluate(`(() => {
    const dialog=document.querySelector('.wall-editor-dialog'),input=dialog.querySelector('.chip-entry input');
    input.value='project:temporary';input.dispatchEvent(new Event('input',{bubbles:true}));
    dialog.querySelector('.chip-entry button').click();
    if(!dialog.querySelector('.chip-list .category-0'))throw Error('chip category mismatch');
    dialog.querySelector('[data-close-card-menu]').click();
    return true;
  })()`);
  await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('.card-header input[name=labels]').value==='needs-triage'",'cancel did not restore labels');
  await evaluate("Array.from(document.querySelectorAll('.card-menu summary')).find(e=>e.textContent==='Labels +').click()");
  await evaluate(`(() => {
    const dialog=document.querySelector('.wall-editor-dialog'),input=dialog.querySelector('.chip-entry input');
    input.value='project:retained';input.dispatchEvent(new Event('input',{bubbles:true}));
    dialog.querySelector('.chip-entry button').click();dialog.querySelector('form').requestSubmit();return true;
  })()`);
  await waitDOM("!document.querySelector('.wall-editor-dialog') && Array.from(document.querySelectorAll('.workflow-pill')).some(e=>e.textContent==='project:retained'&&e.classList.contains('category-0'))",'modal chip did not persist');
  const captureFile=await send('Runtime.evaluate',{expression:`fetch(document.querySelector('.markdown-body a[href^="/attachments/"]').href).then(r=>r.text())`,awaitPromise:true,returnByValue:true});
  assert.equal(captureFile.result.value,'capture contents');
  await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('.account-options a[data-queue-return-link]').click()");
  await waitDOM("location.pathname==='/' && document.querySelector('form[action=\"/cards\"] .chip-editor')",'return to queue failed');
  // Edit labels from the queue without navigating into the card.
  await evaluate("document.querySelector('.queue-label-editor summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal .chip-editor')",'queue label editor not modal');
  await evaluate(`(() => {
    const dialog=document.querySelector('.wall-editor-dialog'),input=dialog.querySelector('.chip-entry input');
    dialog.querySelector('[aria-label="Remove needs-triage"]').click();
    input.value='outcome:passed';input.dispatchEvent(new Event('input',{bubbles:true}));
    dialog.querySelector('.chip-entry button').click();dialog.querySelector('form').requestSubmit();return true;
  })()`);
  await waitDOM("location.pathname==='/' && !document.querySelector('.wall-editor-dialog') && Array.from(document.querySelectorAll('.workflow-pill')).some(e=>e.textContent==='outcome:passed') && !Array.from(document.querySelectorAll('.workflow-pill')).some(e=>e.textContent==='needs-triage')",'queue label edits did not persist');
  await evaluate("Array.from(document.querySelectorAll('.queue-pills summary')).find(e=>e.textContent==='outcome:passed').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal input[name=value]')",'individual pill editor not modal');
  await evaluate("document.querySelector('.wall-editor-dialog input[name=value]').value='outcome:verified';document.querySelector('.wall-editor-dialog button[value=change]').click()");
  await waitDOM("location.pathname==='/' && !document.querySelector('.wall-editor-dialog') && Array.from(document.querySelectorAll('.queue-pills summary')).some(e=>e.textContent==='outcome:verified')",'individual label change did not persist');
  await evaluate("Array.from(document.querySelectorAll('.queue-pills summary')).find(e=>e.textContent==='outcome:verified').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal')",'individual label reopen failed');
  await evaluate("document.querySelector('.wall-editor-dialog button[value=remove]').click()");
  await waitDOM("location.pathname==='/' && !document.querySelector('.wall-editor-dialog') && !Array.from(document.querySelectorAll('.queue-pills summary')).some(e=>e.textContent==='outcome:verified')",'individual label removal failed');
  await evaluate("Array.from(document.querySelectorAll('.queue-pills summary')).find(e=>e.textContent==='project:retained').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal a[data-nav]')",'pill filter actions missing');
  await evaluate("document.querySelector('.wall-editor-dialog a[data-nav]').click()");
  await waitDOM("location.pathname==='/' && !document.querySelector('.wall-editor-dialog') && document.querySelector('input[name=q]').value.includes('project:retained')",'pill filter failed to close modal and navigate');
  await evaluate("Array.from(document.querySelectorAll('.queue-nav a')).find(e=>e.dataset.filterName==='Inbox').click()");
  await waitDOM("document.querySelector('.queue-nav [aria-current=page]').dataset.filterName==='Inbox'",'could not return from pill filter');
  console.log('Native capture chips and initial attachment passed');
  await evaluate("document.querySelector('form[action=\"/cards\"]').closest('details').open=true");
  await submit('/cards',{title:'Synthetic browser discussion',tags:'pilot:browser',body:'```copy\necho synthetic\n```'});
  await waitDOM("location.pathname.startsWith('/cards/') && document.body.textContent.includes('Synthetic browser discussion') && document.body.textContent.includes('echo synthetic')", 'native card creation and formatted post rejected');
  const path=await evaluate('location.pathname');
  assert.ok(await evaluate("!document.querySelector('.card-heading [data-wall-frame=edit]')&&document.querySelectorAll('.card-actions-menu [data-wall-frame=edit]').length===1"),'Edit is not uniquely in Actions');
  assert.ok(await evaluate("document.querySelectorAll('.card-header [data-status-editor]').length===1&&document.querySelectorAll('.card-header [data-route-schedule] form[data-schedule-preview]').length===1&&document.querySelectorAll('.card-header form[data-routing-preference]').length>=1&&!document.querySelector('.card-actions-menu [data-wall-frame=next-actor],.card-actions-menu [data-wall-frame=schedule],.card-actions-menu [data-wall-frame=assignment]')"),'routing should use one contextual header editor, not duplicate dialogs');
  assert.equal(await evaluate("document.querySelector('.card-actions-menu form button[value=assigned_agent]')===null"),true,'unassigned card offered direct agent handoff');
  await evaluate("document.querySelector('.card-actions-menu>summary').click()");
  await waitDOM("document.querySelector('.card-actions-menu').open",'Actions menu did not open');
  assert.ok(await evaluate("(()=>{const menu=document.querySelector('.card-actions-menu>div'),r=menu.getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1&&Array.from(menu.querySelectorAll(':scope > details > summary')).every(s=>{const text=document.createRange();text.selectNodeContents(s);return new Set(Array.from(text.getClientRects(),x=>Math.round(x.top))).size<=1})})()"),'ordinary Actions labels wrap or popout exceeds desktop viewport');
  await send('Emulation.setDeviceMetricsOverride',{width:360,height:800,deviceScaleFactor:1,mobile:false});
  assert.ok(await evaluate("(()=>{const r=document.querySelector('.card-actions-menu>div').getBoundingClientRect();return r.left>=0&&r.right<=innerWidth+1})()"),'Actions popout overflows narrow viewport');
  await send('Emulation.clearDeviceMetricsOverride');

  await evaluate("document.querySelector('.card-actions-menu [data-wall-frame=edit]>summary').focus()");
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await waitDOM("document.querySelector('.wall-editor-dialog:modal input[name=title]')",'Edit from Actions did not open modal');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.activeElement.matches('.card-actions-menu [data-wall-frame=edit]>summary')",'Edit cancellation did not restore menu focus');
  await evaluate("document.activeElement.click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal input[name=title]')",'Edit modal reopen failed');
  await evaluate("(()=>{const f=document.querySelector('.wall-editor-dialog form');f.elements.title.value='Temporary Edit verification';f.requestSubmit();return true})()");
  await waitDOM("document.querySelector('h1').textContent==='Temporary Edit verification'&&!document.querySelector('.wall-editor-dialog')",'Edit action did not save through existing form');
  await evaluate("document.querySelector('.card-actions-menu>summary').click();document.querySelector('.card-actions-menu [data-wall-frame=edit]>summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal input[name=title]')",'Edit restore modal unavailable');
  await evaluate("(()=>{const f=document.querySelector('.wall-editor-dialog form');f.elements.title.value='Synthetic browser discussion';f.requestSubmit();return true})()");
  await waitDOM("document.querySelector('h1').textContent==='Synthetic browser discussion'&&!document.querySelector('.wall-editor-dialog')",'Edit fixture restore failed');
  console.log('Native card edit in Actions, keyboard modal, focus and save passed');
  await testReplySizingBrowser({base,path,send,evaluate,waitDOM,submit});
  await testResourceCheckBrowser({base,path,send,evaluate,waitDOM,submit});
  await testTimedBrowser({base,path,send,evaluate,waitDOM,submit});
  // Force a cold navigation module on the handoff queue. Its clean anchors
  // intentionally lose the origin if clicked before the SPA handler exists.
  // Ensure the test exercises the advertised enhanced navigation, rather than
  // an accidental native navigation to the default Inbox.
  const withDelayedNavigationModule=async action=>{
    const before=delayedNavigationModuleRequests;
    await send('Network.setCacheDisabled',{cacheDisabled:true});
    await send('Fetch.enable',{patterns:[{urlPattern:'*/assets/wall.js',requestStage:'Request'}]});
    try{await action();assert.ok(delayedNavigationModuleRequests>before,'the navigation module was not actually delayed')}
    finally{await send('Fetch.disable');await send('Network.setCacheDisabled',{cacheDisabled:false})}
  };
  await testClosedCardBrowser({base,path,send,evaluate,waitDOM,submit,withDelayedNavigationModule});
  await testNavigationContextBrowser({base,send,evaluate,waitDOM,submit});

  await testLiveReconnectBrowser({base,path,send,evaluate,waitDOM,submit});
  await testRelationshipCount({base,path,send,evaluate,waitDOM,submit});
  await testLocalCommentPills({base,path,send,evaluate,waitDOM,submit});
  await testAtomicSupersede({base,path,send,evaluate,waitDOM,submit});
  await testStatusPopout({base,path,send,evaluate,waitDOM,submit});
  await testWaitingKindBrowser({base,send,evaluate,waitDOM,submit,returnPath:path});
  await testAfterReplyNavigation({base,path,send,evaluate,waitDOM,submit});
  await testStickyRecipients({base,path,send,evaluate,waitDOM,submit});
   await testHeaderOptions({base,path,send,evaluate,waitDOM,submit});
  await testKeyboardShortcutsBrowser({base,path,send,evaluate,waitDOM,submit});
  await testQueryActionLinks({base,path,send,evaluate,waitDOM,submit});
  await testAccountMenuLayer({base,path,send,evaluate,waitDOM,submit});
  await testCardReferenceBrowser({path,evaluate,waitDOM,submit});
  await testCardEvidenceBrowser({path,send,evaluate,waitDOM,submit});
  await evaluate("document.querySelector('.card-pills .state-pill').click()");
  await waitDOM("document.querySelector('[data-status-editor][open] select[name=status]')&&!document.querySelector('.wall-editor-dialog:modal')", 'status editor not local');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('[data-status-editor][open]') && document.activeElement.matches('.state-pill')", 'Escape did not restore status pill focus');
  await evaluate("document.querySelector('.card-pills .state-pill').click();(()=>{const f=document.querySelector('[data-status-editor][open] form');f.elements.status.value='blocked';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));f.requestSubmit()})()");
  await waitDOM("document.querySelector('.state-pill').classList.contains('blocked') && document.querySelector('h1').textContent==='Synthetic browser discussion'",'contextual status change failed');
  await evaluate("document.querySelector('.card-pills .state-pill').parentElement.open=true;(()=>{const f=document.querySelector('[data-status-editor][open] form');f.elements.status.value='inbox';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));f.requestSubmit()})()");
  await waitDOM("document.querySelector('.state-pill').classList.contains('inbox')",'contextual status restore failed');
  await evaluate("document.querySelector('.card-pills form[action$=\"/read\"]').closest('details').open=true;document.querySelector('.card-pills form[action$=\"/read\"] button').click()");
  await waitDOM("document.querySelector('.card-pills .unread-pill')",'contextual mark unread failed');
  await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('.account-options a[data-queue-return-link]').click()");
  await waitDOM("location.pathname==='/' && document.querySelector('.queue-pills .unread-pill')",'unread queue pill missing');
  await evaluate("Array.from(document.querySelectorAll('.queue td:first-child a[data-nav]')).find(a=>a.textContent==='Synthetic browser discussion').click()");
  await waitDOM("location.pathname.startsWith('/cards/') && !document.querySelector('.card-pills .unread-pill')",'visible card opening did not dismiss unread');
  await evaluate("document.querySelector('.card-pills form[action$=\"/read\"]').closest('details').open=true;document.querySelector('.card-pills form[action$=\"/read\"] button').click()");
  await waitDOM("document.querySelector('.card-pills .unread-pill')",'explicit unread was cleared on the same page');

  assert.equal(await evaluate("Boolean(document.querySelector('.card-pills form[action$=\"/read\"]'))"),false,'opening is the only automatic read in discussion; no redundant Mark read form');
  await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('.account-options a[data-queue-return-link]').click()");
  await waitDOM("document.querySelector('.queue-pills .unread-pill')",'New menu missing');
  const menuQueries=await evaluate(`Array.from(document.querySelector('.queue-pills .unread-pill').parentElement.querySelectorAll('a')).map(a=>new URL(a.href).searchParams.get('q'))`);
  assert.ok(menuQueries[0].includes('readstate("unread")') && menuQueries[0].includes('actionfor("owner")'));
  assert.ok(menuQueries[1].includes('NOT(readstate("unread"))') && menuQueries[1].includes('actionfor("owner")'));
  assert.equal(menuQueries[2],'=readstate("unread")');
  const currentQueueQuery=await evaluate("document.querySelector('input[name=q]').value");
  await evaluate("document.querySelector('.queue-pills .unread-pill').parentElement.open=true;document.querySelector('.queue-pills .unread-pill').parentElement.querySelector('button').click()");
  await waitDOM("!document.querySelector('.queue-pills .unread-pill')",'explicit queue New dismissal failed');
  assert.equal(await evaluate("document.querySelector('input[name=q]').value"),currentQueueQuery);
  await evaluate("Array.from(document.querySelectorAll('.queue td:first-child a[data-nav]')).find(a=>a.textContent==='Synthetic browser discussion').click()");
  await waitDOM("location.pathname==="+JSON.stringify(path)+" && document.querySelector('#reply')",'discussion return from queue New test failed');

  console.log('Native card state pills and partial mutations passed');

  await submit(path+'/posts',{body:'Synthetic browser reply'});
  await waitDOM("document.body.textContent.includes('Synthetic browser reply')", 'native thread reply rejected');
  console.log('Native card and thread forms passed');
  // A real rejected CSRF request, misleading 2xx/login-shaped response,
  // and lost acknowledgement after a real committed POST must not discard
  // the editor or duplicate a reply when its stable event is retried.
  await evaluate(`(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));
    window.replyProofForm=f;window.replyProofCSRF=f.elements.csrf.value;
    window.replyProofEvent=f.elements.reply_event.value;
    f.elements.body.value='Reply receipt recovery proof';
    f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));
    f.elements.reply_disposition.value='unchanged';
    f.elements.csrf.value='synthetic-invalid';f.requestSubmit();return true;
  })()`);
  await waitDOM("document.querySelector('[data-reply-error]')?.textContent.includes('security token')",'real rejected reply error absent');
  assert.ok(await evaluate("window.replyProofForm===document.querySelector('#reply form')&&window.replyProofForm.elements.body.value==='Reply receipt recovery proof'&&window.replyProofForm.elements.reply_disposition.value==='unchanged'&&window.replyProofForm.elements.reply_event.value===window.replyProofEvent"));
  const ownerCookie=(await send('Network.getCookies',{urls:[base]})).cookies.find(c=>c.name==='wall_session');
  assert.ok(ownerCookie,'synthetic owner cookie missing');
  await send('Network.deleteCookies',{name:ownerCookie.name,domain:ownerCookie.domain,path:ownerCookie.path});
  await evaluate("window.replyProofForm.elements.csrf.value=window.replyProofCSRF;window.replyProofForm.requestSubmit();true");
  await waitDOM("document.querySelector('[data-reply-error]')?.textContent.includes('Sign in again')",'expired synthetic session failed to preserve reply');
  assert.ok(await evaluate("window.replyProofForm===document.querySelector('#reply form')&&window.replyProofForm.elements.body.value==='Reply receipt recovery proof'&&window.replyProofForm.elements.reply_event.value===window.replyProofEvent"));
  await send('Network.setCookie',{name:ownerCookie.name,value:ownerCookie.value,url:base,path:ownerCookie.path,httpOnly:ownerCookie.httpOnly,secure:ownerCookie.secure,sameSite:ownerCookie.sameSite});
  await evaluate(`(()=>{const f=window.replyProofForm;f.elements.csrf.value=window.replyProofCSRF;
    window.replyNativeFetch=window.fetch;
    window.fetch=async (...args)=>{if(args[1]?.headers?.['X-Wall-Reply']==='1'){window.fetch=window.replyNativeFetch;return new Response('<main>Login page, not a receipt</main>',{status:200})}return window.replyNativeFetch(...args)};
    f.requestSubmit();return true;
  })()`);
  await waitDOM("document.querySelector('[data-reply-error]')?.textContent.includes('No save receipt')",'ambiguous response cleared or ignored failed reply');
  assert.ok(await evaluate("window.replyProofForm===document.querySelector('#reply form')&&window.replyProofForm.elements.body.value==='Reply receipt recovery proof'&&window.replyProofForm.elements.reply_event.value===window.replyProofEvent"));
  await evaluate(`(()=>{const f=window.replyProofForm;
    window.fetch=async (...args)=>{if(args[1]?.headers?.['X-Wall-Reply']==='1'){window.fetch=window.replyNativeFetch;const r=await window.replyNativeFetch(...args);if(r.status!==204)throw Error('fixture failed to save');throw Error('Synthetic lost receipt after commit')}return window.replyNativeFetch(...args)};
    f.requestSubmit();return true;
  })()`);
  await waitDOM("document.querySelector('[data-reply-error]')?.textContent.includes('Synthetic lost receipt after commit')",'committed lost-receipt failure not visible');
  assert.ok(await evaluate("window.replyProofForm===document.querySelector('#reply form')&&window.replyProofForm.elements.body.value==='Reply receipt recovery proof'&&window.replyProofForm.elements.reply_event.value===window.replyProofEvent"));
  await evaluate("document.querySelector('.card-tabs a[href*=reference]').click()");
  await waitDOM("location.search.includes('tab=reference') && document.querySelector('#reply form')",'saved attempted reply did not navigate without discard prompt');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("document.querySelector('[data-wall-frame=thread]') && document.querySelector('#reply form')?.elements.body.value==='Reply receipt recovery proof' && document.querySelector('#reply form').elements.reply_event.value===window.replyProofEvent",'attempted receipt draft not restored on return');
  await evaluate("window.replyProofForm=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));window.replyProofForm.requestSubmit();true");
  await waitDOM("document.querySelector('#reply form')!==window.replyProofForm&&[...document.querySelectorAll('.thread > [id^=post-]')].filter(p=>p.textContent.includes('Reply receipt recovery proof')).length===1",'exact retry duplicated reply or failed to replace saved editor');
  console.log('Native reply draft survives rejection/ambiguous response/lost receipt; exact retry saves once');
  const completionFixture=await send('Runtime.evaluate',{expression:`(async()=>{
    const f=document.querySelector('#reply form');
    const r=await fetch('/cards',{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,title:'Reply explicit completion fixture',body:'Context only',post_kind:'information'})});
    if(!r.ok)throw Error('completion fixture create failed');return new URL(r.url).pathname;
  })()`,awaitPromise:true,returnByValue:true});
  const completionPath=completionFixture.result.value;
  await send('Page.navigate',{url:base+completionPath});
  await waitDOM("document.querySelector('#reply form')?.elements.reply_disposition.querySelector('[value=complete]')?.disabled===false",'explicit completion fixture unavailable');
  await submit(completionPath+'/posts',{body:'Verified objective complete',reply_disposition:'complete',post_kind:'information'});
  await waitDOM("document.querySelector('.state-pill.done')&&document.body.textContent.includes('Verified objective complete')",'explicit complete reply did not commit card transition');

  const scheduleFixture=await send('Runtime.evaluate',{expression:`(async()=>{
    const f=document.querySelector('#reply form');
    const r=await fetch('/cards',{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,title:'Atomic reply scheduling fixture',body:'Starting context',post_kind:'information'})});
    if(!r.ok)throw Error('schedule fixture create failed');return new URL(r.url).pathname;
  })()`,awaitPromise:true,returnByValue:true});
  const schedulePath=scheduleFixture.result.value;
  await send('Page.navigate',{url:base+schedulePath});
  await waitDOM("document.querySelector('[data-reply-schedule-option]')?.disabled===false",'reply schedule option did not enhance');
  await evaluate(`(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));
    window.scheduleForm=f;window.scheduleEvent=f.elements.reply_event.value;
    f.elements.body.value='Check status at the confirmed wake time';
    f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));
    f.elements.reply_disposition.value='schedule';
    f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));
    f.elements.due_preset.value='2';f.elements.due_preset.dispatchEvent(new Event('change',{bubbles:true}));if(!f.querySelector('[data-custom-wake]').hidden||!f.elements.due_local.disabled)throw Error('reply preset exposes custom time');f.requestSubmit();return true;
  })()`);
  await waitDOM("document.querySelector('[data-reply-schedule-time]')?.textContent.includes('Absolute time:')&&document.querySelector('[data-reply-submit]')?.textContent==='Post reply and schedule'",'exact reply wake preview absent');
  assert.ok(await evaluate("window.scheduleForm===document.querySelector('#reply form')&&window.scheduleForm.elements.body.value==='Check status at the confirmed wake time'&&window.scheduleForm.elements.reply_event.value===window.scheduleEvent&&document.querySelector('.state-pill.inbox')&&document.querySelectorAll('.thread > [id^=post-]').length===1"),'preview mutated card or lost draft');
  await evaluate(`(()=>{window.scheduleReceiptFetch=window.fetch;window.fetch=async(...args)=>{if(args[1]?.headers?.['X-Wall-Reply']==='1'){window.fetch=window.scheduleReceiptFetch;const r=await window.scheduleReceiptFetch(...args);if(r.status!==204||!r.headers.get('X-Wall-Reply-Timer'))throw Error('schedule save failed');throw Error('Synthetic reply schedule lost receipt')}return window.scheduleReceiptFetch(...args)};window.scheduleToken=window.scheduleForm.elements.reply_schedule_token.value;window.scheduleForm.requestSubmit();return true})()`);
  await waitDOM("document.querySelector('[data-reply-error]')?.textContent.includes('Synthetic reply schedule lost receipt')",'lost scheduled reply receipt not shown');
  assert.ok(await evaluate("window.scheduleForm.elements.reply_schedule_token.value===window.scheduleToken&&window.scheduleForm.elements.reply_event.value===window.scheduleEvent"),'scheduled reply retry changed frozen token');
  await evaluate("window.scheduleForm.requestSubmit();true");
  await waitDOM("document.querySelector('.state-pill.scheduled')&&document.querySelector('#reply form')!==window.scheduleForm&&[...document.querySelectorAll('.thread > [id^=post-]')].filter(p=>p.textContent.includes('Check status at the confirmed wake time')).length===1",'atomic reply schedule retry did not persist once');
  await submit(schedulePath+'/posts',{body:'Ordinary reply retains the pending schedule',reply_disposition:'unchanged'});
  await waitDOM("document.querySelector('.state-pill.scheduled')&&document.body.textContent.includes('Ordinary reply retains the pending schedule')",'ordinary reply changed the schedule');
  console.log('Native exact reply schedule preview, lost receipt retry and ordinary reply preserve schedule passed');
  const supersedeFixture=await send('Runtime.evaluate',{expression:`(async()=>{const f=document.querySelector('#reply form');const r=await fetch('/cards',{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,title:'Readable replacement fixture',body:'Old actionable command',post_kind:'action'})});if(!r.ok)throw Error('replacement fixture create failed');return new URL(r.url).pathname})()`,awaitPromise:true,returnByValue:true});
  const replacePath=supersedeFixture.result.value;
  await send('Page.navigate',{url:base+replacePath});
  await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.thread [data-comment-menu]')",'replacement fixture unavailable');
  const oldPostID=await evaluate("document.querySelector('.thread > [id^=post-]').id");
  const openReplacement=async()=>{
    await evaluate(`(()=>{const post=document.getElementById(${JSON.stringify(oldPostID)});if(post.matches('details'))post.open=true;post.querySelector('[data-comment-menu]>summary').click();return true})()`);
    await waitDOM("document.querySelector('[data-comment-menu][open] [data-supersede-picker]')",'replacement action not in popup');
    await evaluate("document.querySelector('[data-comment-menu][open] [data-supersede-picker]>summary').click()");
    await waitDOM("document.querySelector('[data-comment-menu][open] [data-replacement-content]')",'replacement choices missing');
  };
  await openReplacement();
  assert.ok(await evaluate("document.querySelector('[data-comment-menu][open] [data-replacement-content]').textContent.includes('No newer open actionable comments')&&!document.querySelector('[data-comment-menu][open] input[name=follow_up_post_id]')"),'empty replacement allowed raw ID');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('[data-comment-menu][open]')",'replacement close failed');
  await submit(replacePath+'/posts',{body:'An informational note, not a replacement',reply_disposition:'unchanged',post_kind:'information'});
  await waitDOM("document.body.textContent.includes('An informational note, not a replacement')",'information fixture missing');
  await submit(replacePath+'/posts',{body:'Corrected actionable command, use this one',reply_disposition:'unchanged',post_kind:'action'});
  await waitDOM("document.body.textContent.includes('Corrected actionable command, use this one')",'newer replacement action missing');
  await openReplacement();
  assert.ok(await evaluate("(()=>{const options=[...document.querySelector('[data-comment-menu][open] select[name=follow_up_post_id]').options];return options.length===2&&options[1].textContent.includes('Corrected actionable command')&&!options[1].textContent.includes('informational note')})()"),'replacement picker includes non-action or unreadable IDs');
  await evaluate("(()=>{const f=document.querySelector('[data-comment-menu][open] [data-replacement-form]');f.elements.follow_up_post_id.selectedIndex=1;f.elements.follow_up_post_id.dispatchEvent(new Event('change',{bubbles:true}));f.elements.resolution_evidence.value='Corrected command explicitly replaces the unsuccessful attempt';f.requestSubmit();return true})()");
  await waitDOM(`!document.querySelector('[data-comment-menu][open]')&&document.getElementById(${JSON.stringify(oldPostID)})?.textContent.includes('Superseded')&&document.querySelector('.state-pill.inbox')`,'supersede failed or closed card despite replacement');
  const replacementPostID=await evaluate("Array.from(document.querySelectorAll('.thread > [id^=post-]')).find(p=>p.textContent.includes('Corrected actionable command, use this one')).id");
  await evaluate(`document.getElementById(${JSON.stringify(replacementPostID)}).querySelector('aside [data-comment-label-editor]>summary').click()`);
  await waitDOM("document.querySelector('[data-comment-label-editor][open] .chip-entry input')&&!document.querySelector('.wall-editor-dialog:modal')",'side label local chip editor missing');
  await evaluate(`(()=>{const dialog=document.querySelector('[data-comment-label-editor][open]'),entry=dialog.querySelector('.chip-entry input'),add=dialog.querySelector('.chip-entry button');for(const label of ['review','merge']){entry.value=label;entry.dispatchEvent(new Event('input',{bubbles:true}));add.click()}dialog.querySelector('form').requestSubmit();return true})()`);
  await waitDOM(`!document.querySelector('.wall-editor-dialog')&&['review','merge'].every(v=>[...document.getElementById(${JSON.stringify(replacementPostID)}).querySelectorAll('aside .comment-labels .workflow-pill')].some(p=>p.textContent===v))&&document.getElementById(${JSON.stringify(replacementPostID)}).querySelector('input[name=expected_kind]').value==='action'`,'multi-label editor did not preserve semantic role or show both labels in side metadata');
  console.log('Native side metadata multi-label chip editor saves both independently of action role');
  console.log('Native readable replacement picker, empty protection, and preserved open replacement passed');
  await send('Page.navigate',{url:base+completionPath});
  await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.state-pill.done')&&document.querySelector('#reply form')",'return from reply schedule fixture failed');

  await evaluate(`(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));window.longReplyForm=f;window.longReplyEvent=f.elements.reply_event.value;
    f.elements.body.value='漢'.repeat(40000);f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));
    f.elements.post_labels.value='question, review';f.elements.reply_disposition.value='unchanged';f.requestSubmit();return true;})()`);
  await waitDOM("document.querySelector('[data-reply-error]')?.textContent.includes('UTF-8 bytes')",'long Unicode rejection missing byte-specific feedback');
  assert.ok(await evaluate("window.longReplyForm===document.querySelector('#reply form')&&window.longReplyForm.elements.body.value.length===40000&&window.longReplyForm.elements.post_labels.value==='question, review'&&window.longReplyForm.elements.reply_event.value===window.longReplyEvent"),'long rejected draft was lost');
  await evaluate(`(()=>{const f=window.longReplyForm;f.elements.body.value=${JSON.stringify("Native long comment proof\n\n")}+'漢'.repeat(30000)+${JSON.stringify("\n\n```copy\necho native-long-proof\n```")};f.requestSubmit();return true;})()`);
  await waitDOM("[...document.querySelectorAll('.post-body')].some(p=>p.textContent.includes('Native long comment proof')&&p.textContent.includes('漢'.repeat(30000))&&p.textContent.includes('echo native-long-proof'))",'long Unicode markdown comment did not render completely');
  const labeledPost=await evaluate("[...document.querySelectorAll('.thread > [id^=post-]')].find(p=>p.textContent.includes('Native long comment proof')).id");
  assert.ok(await evaluate(`document.getElementById(${JSON.stringify(labeledPost)}).textContent.includes('question')&&document.getElementById(${JSON.stringify(labeledPost)}).textContent.includes('review')`),'mixed comment labels not rendered');
  await submit(completionPath+'/posts/'+labeledPost.slice(5)+'/labels',{post_labels:'question, report'});
  await waitDOM(`document.getElementById(${JSON.stringify(labeledPost)})?.querySelector('input[name=expected_post_labels]')?.value.includes('report')`,'owner comment labels edit not persisted');
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent('Post.Labels("question AND report")')});
  await waitDOM("document.querySelector('.queue')?.textContent.includes('Reply explicit completion fixture')",'same-comment label query failed in native queue');
  console.log('Native long Unicode Markdown, rejected draft retention, comment labels and same-post filter passed');
  await send('Page.navigate',{url:base+path});
  await waitDOM("document.querySelector('#reply form')&&location.pathname==="+JSON.stringify(path),'return from completion fixture failed');
  const historyOriginReady="document.readyState==='complete' && Boolean(history.state?.wallOrigin) && history.state.wallOrigin===document.querySelector('main[data-wall]')?.dataset.origin";
  await waitDOM(historyOriginReady,'history fixture origin initialization failed');
  const expectedHistoryOrigin=await evaluate("history.state.wallOrigin");

  console.log('Native explicit completed-card disposition preserves closing report');



  // Resolving a comment returns to the actual displayed page, not the
  // comment's deliberately forward-paginated permalink. A reply on an
  // explicitly paginated page also retains that page's cursor.
  for (const body of ['History proof third','History proof new reply']) {
    await submit(path+'/posts',{body,post_kind:'legacy'});
    await waitDOM('document.body.textContent.includes('+JSON.stringify(body)+')','history fixture reply missing');
    await waitDOM(historyOriginReady,'history fixture origin missing after reply');
    assert.equal(await evaluate("history.state.wallOrigin"),expectedHistoryOrigin,'reply lost originating context');

  }
  const visiblePosts=()=>evaluate("[...document.querySelectorAll('.thread > [id^=\\\"post-\\\"]')].map(x=>Number(x.id.slice(5)))");
  const priorPosts=await visiblePosts();
  assert.ok(priorPosts.length>=4,'history fixture needs at least three prior posts');
  const lastHistoryPost=priorPosts.at(-1), firstHistoryPost=priorPosts[0];
  const originBeforeHistory=await evaluate("history.state.wallOrigin");
  await submit(path+'/posts/'+lastHistoryPost+'/done',{});
  const historyPost=`document.getElementById('post-${lastHistoryPost}')`;
  // Resolution is a durable state, not an instruction to hide the comment.
  // This new reply must remain visible during its first view even if resolved.
  await waitDOM(`${historyPost}?.querySelector('form[action$="/done"] input[name=done][value="0"]') && document.readyState==="complete"`,'history resolution did not apply');
  assert.ok(await evaluate(`${historyPost}.matches('article, details[open]')`),'resolving a comment hid its first presentation');
  assert.deepEqual(await visiblePosts(),priorPosts,'resolving a comment truncated earlier history');
  assert.equal(await evaluate("new URL(location.href).searchParams.get('after')"),null);
  await waitDOM(historyOriginReady,'history origin not initialized after resolution');
  assert.equal(await evaluate("history.state.wallOrigin"),originBeforeHistory,'resolution lost origin');
  // Scroll the actual body into view and wait for the independently persisted
  // presentation receipt, not an artificial read API call or arbitrary sleep.
  await evaluate(`${historyPost}.querySelector('.post-body').scrollIntoView({block:'center'});true`);
  await waitFor(async()=>{
    const r=await send('Runtime.evaluate',{expression:`(async()=>{const res=await fetch(location.pathname+location.search);if(!res.ok)return false;const d=new DOMParser().parseFromString(await res.text(),'text/html');return !!d.querySelector('details#post-${lastHistoryPost}.resolved-post:not([open])')})()`,awaitPromise:true,returnByValue:true});
    return r.result.value===true;
  },'seen resolved history comment did not become eligible to fold in a fresh render');
  assert.ok(await evaluate(`${historyPost}.matches('article, details[open]')`),'presentation receipt hid the current view');
  await submit(path+'/posts/'+lastHistoryPost+'/done',{});
  await waitDOM(`${historyPost}?.matches('article') && ${historyPost}.querySelector('form[action$="/done"] input[name=done][value="1"]') && document.readyState==="complete"`,'history reopen did not apply');
  assert.deepEqual(await visiblePosts(),priorPosts,'reopening a comment truncated earlier history');
  await waitDOM('window.historyProofSockets?.some(s=>s.readyState===1)','history live subscription not ready');
  await evaluate('window.historyProofSocketCount=window.historyProofSockets.length;window.historyProofSockets.find(s=>s.readyState===1).close()');
  await waitDOM('window.historyProofSockets.length>window.historyProofSocketCount && window.historyProofSockets.at(-1).readyState===1','history live reconnect did not occur');
  assert.deepEqual(await visiblePosts(),priorPosts,'reconnect truncated history');
  await send('Page.navigate',{url:base+path+'?after='+firstHistoryPost});
  await waitDOM('document.querySelector("#post-'+lastHistoryPost+'") && !document.querySelector("#post-'+firstHistoryPost+'")','explicit discussion pagination lost its cursor');
  assert.deepEqual(await visiblePosts(),priorPosts.slice(1));
  await submit(path+'/posts',{body:'History proof paged reply'});
  await waitDOM("document.body.textContent.includes('History proof paged reply')",'paged history reply missing');
  const pagedPosts=await visiblePosts();
  assert.deepEqual(pagedPosts.slice(0,-1),priorPosts.slice(1),'paged reply reset the current cursor');
  assert.equal(await evaluate("new URL(location.href).searchParams.get('after')"),String(firstHistoryPost));
  await submit(path+'/posts/'+lastHistoryPost+'/kind',{kind:'information'});
  // submit() changes the select immediately; wait for the server-rendered
  // selection and revision guard in a complete document, not the old input.
  await waitDOM('document.readyState==="complete" && document.querySelector("#post-'+lastHistoryPost+' input[name=expected_kind]")?.value==="information"','classification did not apply');
  assert.deepEqual(await visiblePosts(),pagedPosts,'classifying a comment truncated earlier history');
  // Keep deliberate per-post links working, then reload the full discussion.
  await send('Page.navigate',{url:base+path+'?after='+(lastHistoryPost-1)+'#post-'+lastHistoryPost});
  await waitDOM('document.querySelector("#post-'+lastHistoryPost+'") && !document.querySelector("#post-'+firstHistoryPost+'")','canonical post permalink lost forward cursor');
  await send('Page.navigate',{url:base+path});
  await waitDOM('document.querySelector("#post-'+firstHistoryPost+'") && document.body.textContent.includes("History proof paged reply")','full reload lost durable posts');
  assert.deepEqual(await visiblePosts(),[...priorPosts,pagedPosts.at(-1)],'full reload changed durable post IDs');
  console.log('Native resolution, reopen, reconnect, paged reply and permalink retain discussion history');

  const longCommand=Array.from({length:100},(_,i)=>'echo synthetic line '+i+(i===50?' '+ 'x'.repeat(2400):'')).join('\n')+'\n';
  await submit(path+'/posts',{body:'```copy\n'+longCommand+'```'});
  await waitDOM("Array.from(document.querySelectorAll('[data-post-block]')).some(b=>b.querySelector('[data-post-text]')?.textContent.includes('echo synthetic line 99') && b.querySelector('[data-post-expand]')?.getClientRects().length)",'long code block or visible expand control missing');
  await evaluate(`(() => {
    const block=Array.from(document.querySelectorAll('[data-post-block]')).find(b=>b.querySelector('[data-post-text]')?.textContent.includes('echo synthetic line 99'));
    const source=block.querySelector('[data-post-text]');
    const scroll=source.closest('.post-block-scroll');
    if(!scroll||scroll.scrollHeight<=scroll.clientHeight)throw Error('long code block is not height bounded');
    window.fullTextTrigger=block.querySelector('[data-post-expand]');
    Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async text=>{window.expandedCopied=text}}});
    window.fullTextTrigger.click();
  })()`);
  await waitDOM("document.querySelector('.post-block-dialog').open && document.activeElement.hasAttribute('data-post-dialog-close')",'full code dialog or initial focus missing');
  // Match the user's wide desktop, an ultrawide display and a narrow phone.
  // Keep the page and dialog horizontally bounded; only the unwrapped pre
  // scrolls horizontally, and the sticky close remains visible on long text.
  const fullTextLayout=()=>evaluate(`(()=>{
    const d=document.querySelector('.post-block-dialog'),r=d.getBoundingClientRect(),code=d.querySelector('.post-block-scroll'),heading=d.querySelector('.post-block-dialog-heading').getBoundingClientRect();
    return {width:r.width,left:r.left,right:r.right,top:r.top,bottom:r.bottom,client:document.documentElement.clientWidth,page:document.documentElement.scrollWidth,win:innerWidth,height:innerHeight,
      dialogClient:d.clientWidth,dialogScroll:d.scrollWidth,dialogTop:d.scrollTop,dialogHeight:d.clientHeight,dialogScrollHeight:d.scrollHeight,
      codeClient:code.clientWidth,codeScroll:code.scrollWidth,codeLeft:code.scrollLeft,headingTop:heading.top,headingBottom:heading.bottom,pressed:d.querySelector('[data-post-wrap]').getAttribute('aria-pressed')};
  })()`);
  const fullTextViewport={height:1024,deviceScaleFactor:1,mobile:false};
  const fullTextSizes=[];
  try {
    for(const width of [1972,3840,375]){
      await send('Emulation.setDeviceMetricsOverride',{...fullTextViewport,width,height:width===375?780:1024});
      await waitDOM('innerWidth==='+width+' && document.querySelector(".post-block-dialog:modal")','full text viewport not applied');
      const size=await fullTextLayout();
      fullTextSizes.push({viewport:width,dialogWidth:size.width,left:size.left,right:size.right});
      assert.ok(size.width>=width-80&&size.width<=width-14&&size.left>=7&&size.right<=size.win-7,JSON.stringify(size));
      assert.ok(size.top>=0&&size.bottom<=size.height+1&&size.page<=size.client+1&&size.dialogScroll<=size.dialogClient+1,JSON.stringify(size));
      assert.ok(size.codeScroll>size.codeClient&&size.pressed==='false',JSON.stringify(size));
      await evaluate("(()=>{const code=document.querySelector('.post-block-dialog .post-block-scroll');code.focus();code.scrollLeft=code.scrollWidth;return true})()");
      const unwrapped=await fullTextLayout();
      assert.ok(unwrapped.codeLeft>0&&await evaluate("document.activeElement===document.querySelector('.post-block-dialog .post-block-scroll')"),'unwrapped code must support keyboard focus and local horizontal scrolling');
      await evaluate("document.querySelector('.post-block-dialog [data-post-wrap]').click()");
      await waitDOM("(()=>{const d=document.querySelector('.post-block-dialog'),code=d.querySelector('.post-block-scroll');return d.querySelector('[data-post-wrap]').getAttribute('aria-pressed')==='true'&&code.scrollWidth<=code.clientWidth+1})()",'wrapped code still overflows');
      assert.equal(await evaluate("document.querySelector('.post-block-dialog [data-post-text]').textContent"),longCommand,'wrapping changed source bytes');
      const wrapped=await fullTextLayout();
      assert.ok(wrapped.dialogScroll<=wrapped.dialogClient+1&&wrapped.page<=wrapped.client+1,JSON.stringify(wrapped));
      await evaluate("(()=>{const d=document.querySelector('.post-block-dialog');d.scrollTop=d.scrollHeight;return true})()");
      const scrolled=await fullTextLayout();
      assert.ok(scrolled.dialogScrollHeight>scrolled.dialogHeight&&scrolled.dialogTop>0&&scrolled.headingTop>=scrolled.top&&scrolled.headingBottom<scrolled.bottom,JSON.stringify(scrolled));
      await evaluate("(()=>{const d=document.querySelector('.post-block-dialog');d.scrollTop=0;d.querySelector('[data-post-wrap]').click();return true})()");
      await waitDOM("(()=>{const d=document.querySelector('.post-block-dialog'),code=d.querySelector('.post-block-scroll');return d.querySelector('[data-post-wrap]').getAttribute('aria-pressed')==='false'&&code.scrollWidth>code.clientWidth})()",'unwrapping did not restore local horizontal scrolling');
    }
    assert.ok(fullTextSizes[1].dialogWidth>fullTextSizes[0].dialogWidth+1000,JSON.stringify(fullTextSizes));
    console.log('Native responsive full text dialog widths:',JSON.stringify(fullTextSizes));
  } finally {
    await send('Emulation.clearDeviceMetricsOverride');
  }
  assert.equal(await evaluate("document.querySelector('.post-block-dialog').getAttribute('aria-label')"),'Full text block');
  assert.ok(await evaluate("window.fullTextTrigger.closest('[data-post-block]').querySelector('[data-post-wrap]').getAttribute('aria-pressed')==='false'"),'dialog wrapping changed the original post');
  await evaluate("document.querySelector('.post-block-dialog [data-post-copy]').click()");
  await waitDOM("window.expandedCopied?.includes('echo synthetic line 99')",'dialog copy omitted full text');
  assert.equal(await evaluate('window.expandedCopied'),longCommand);
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('.post-block-dialog') && document.activeElement===window.fullTextTrigger",'Escape did not close dialog and restore focus');
  console.log('Native long code pop-out, full copy and keyboard focus passed');

  // Paste and drop arbitrary files, then resolve the two unique references.
  await evaluate(`(() => {
    const textarea=document.querySelector('#reply textarea');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));
    textarea.value='Synthetic staged draft';textarea.focus();textarea.setSelectionRange(textarea.value.length,textarea.value.length);
    const transfer=new DataTransfer();transfer.items.add(new File(['first'],'report.txt',{type:'text/plain'}));
    textarea.dispatchEvent(new ClipboardEvent('paste',{clipboardData:transfer,bubbles:true,cancelable:true}));
    const second=new DataTransfer();second.items.add(new File(['second'],'report.txt',{type:'text/plain'}));
    textarea.dispatchEvent(new DragEvent('drop',{dataTransfer:second,bubbles:true,cancelable:true}));
    return true;
  })()`);
  await waitDOM("document.querySelector('#reply input[name=attachment]').files.length===2 && document.querySelector('#reply textarea').value.includes('attachment:report%20%282%29.txt')",'editor did not stage duplicate files uniquely');
  assert.equal(await evaluate("document.querySelector('#reply input[name=attachment]').files[1].name"),'report (2).txt');
  assert.ok(await evaluate("document.querySelector('#reply form [data-attachment-status]').textContent.includes('not uploaded')"));
  await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('#reply form').requestSubmit()");
  await waitDOM("document.querySelectorAll('.markdown-body a[href^=\"/attachments/\"]').length>=2 && document.body.textContent.includes('Synthetic staged draft')",'staged files did not become authorized attachment links');
  const downloaded=await send('Runtime.evaluate',{expression:`Promise.all(Array.from(document.querySelectorAll('.markdown-body a[href^="/attachments/"]')).map(a=>fetch(a.href).then(r=>r.text())))`,awaitPromise:true,returnByValue:true});
  assert.deepEqual(downloaded.result.value.sort(),['first','second']);
  console.log('Native paste/drop, unique staged references and attachment upload passed');

  await evaluate(`(() => {
    const canvas=document.createElement('canvas');canvas.width=662;canvas.height=936;
    const ctx=canvas.getContext('2d');ctx.fillStyle='#fff';ctx.fillRect(0,0,662,936);ctx.fillStyle='#123456';ctx.fillRect(30,30,602,876);
    const bytes=Uint8Array.from(atob(canvas.toDataURL('image/png').split(',')[1]),c=>c.charCodeAt(0));
    const form=document.querySelector('#reply form'),transfer=new DataTransfer();
    transfer.items.add(new File([bytes],'preview.png',{type:'image/png'}));
    ((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));form.elements.attachment.files=transfer.files;form.elements.attachment.dispatchEvent(new Event('change',{bubbles:true}));form.elements.body.value='Synthetic image preview';form.requestSubmit();
  })()`);
  await waitDOM("document.querySelector('.post [data-wall-view-image]')", 'authorized attachment not equipped for viewer');
  await send('Page.addScriptToEvaluateOnNewDocument',{source:`{
    const NativeSocket=window.WebSocket;
    window.WebSocket=class extends NativeSocket {
      constructor(...args){super(...args);if(new URL(args[0],location.href).pathname==='/ws')window.viewerAtSocket=document.querySelector('.post [data-wall-view-image]')}
    };
  }`});
  const priorViewerFrames=observedFrames.length;
  await send('Page.navigate',{url:base+path});
  await waitDOM("window.viewerAtSocket && document.querySelector('.post [data-wall-view-image]')",'viewer not installed before live socket');
  await waitFor(()=>observedFrames.length>priorViewerFrames,'initial card snapshot did not arrive');
  assert.ok(await evaluate("window.viewerAtSocket===document.querySelector('.post [data-wall-view-image]')"),'initial identical frame replaced image trigger');

  await evaluate("window.viewerTrigger=document.querySelector('.post [data-wall-view-image]');window.viewerTrigger.click()");
  await waitDOM("document.querySelector('#wall-image-viewer:modal') && document.querySelector('#wall-image-viewer img').naturalWidth>0", 'image viewer did not open');
  assert.ok(await evaluate("new URL(document.querySelector('[data-image-download]').href).search==='?download=1'"));
  // Real viewport and pointer input, including leaving the stage over the title.
  await send('Emulation.setDeviceMetricsOverride',{width:2048,height:1608,deviceScaleFactor:1,mobile:false});
  await waitDOM(`(()=>{const d=document.querySelector('#wall-image-viewer'),s=d.querySelector('.image-stage'),i=s.querySelector('img'),r=i.getBoundingClientRect();return d.getBoundingClientRect().width>1900&&d.getBoundingClientRect().height>1500&&r.height>1300&&Math.abs(r.height-s.clientHeight)<2&&Math.abs(r.width/r.height-662/936)<.005})()`,'large portrait did not fit/upscale to the stage');
  const drag=await evaluate(`(()=>{const d=document.querySelector('#wall-image-viewer'),s=d.querySelector('.image-stage').getBoundingClientRect(),t=d.querySelector('strong').getBoundingClientRect();getSelection().removeAllRanges();return {x:s.x+s.width/2,y:s.y+s.height/2,tx:t.x+20,ty:t.y+t.height/2}})()`);
  await send('Input.dispatchMouseEvent',{type:'mousePressed',button:'left',buttons:1,clickCount:1,x:drag.x,y:drag.y});
  await send('Input.dispatchMouseEvent',{type:'mouseMoved',button:'left',buttons:1,x:drag.tx,y:drag.ty});
  await send('Input.dispatchMouseEvent',{type:'mouseReleased',button:'left',buttons:0,clickCount:1,x:drag.tx,y:drag.ty});
  assert.ok(await evaluate("getSelection().toString()==='' && document.activeElement===document.querySelector('.image-stage') && !document.querySelector('.image-stage img').style.transform.startsWith('translate(0px,0px)')"),'panning selected text, failed to move, or lost keyboard focus');
  const manualTransform=await evaluate("document.querySelector('.image-stage img').style.transform");
  await send('Emulation.setDeviceMetricsOverride',{width:390,height:780,deviceScaleFactor:1,mobile:false});
  await waitDOM("document.querySelector('#wall-image-viewer').getBoundingClientRect().width<390",'mobile viewer exceeded viewport');
  assert.equal(await evaluate("document.querySelector('.image-stage img').style.transform"),manualTransform,'resize reset manual pan');
  await evaluate("document.querySelector('[data-image-action=fit]').click()");
  await waitDOM(`(()=>{const d=document.querySelector('#wall-image-viewer'),s=d.querySelector('.image-stage'),r=s.querySelector('img').getBoundingClientRect();return r.width<=s.clientWidth+1&&r.height<=s.clientHeight+1&&Math.abs(r.width/r.height-662/936)<.005&&Math.min(Math.abs(r.width-s.clientWidth),Math.abs(r.height-s.clientHeight))<2})()`,'mobile image did not fit responsively');
  await send('Emulation.clearDeviceMetricsOverride');

  await evaluate("document.querySelector('[data-image-action=actual]').click();document.querySelector('[data-image-action=in]').click()");
  await waitDOM("document.querySelector('[data-image-status]').textContent.includes('125%')",'viewer zoom failed');
  await evaluate("document.querySelector('[data-image-action=rotate-right]').click()");
  await waitDOM("document.querySelector('#wall-image-viewer img').style.transform.includes('rotate(90deg)')",'rotate clockwise failed');
  const viewerFrameCount=observedFrames.length;
  const unrelatedViewerUpdate=await send("Runtime.evaluate",{expression:`(async()=>{
    const target=${JSON.stringify(capturePath)},response=await fetch(target),doc=new DOMParser().parseFromString(await response.text(),'text/html');
    const revision=doc.querySelector('input[name=expected_revision]').value,csrf=doc.querySelector('input[name=csrf]').value;
    return (await fetch(target+'/update',{method:'POST',body:new URLSearchParams({csrf,expected_revision:revision,title:'Viewer unrelated card'})})).ok;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(unrelatedViewerUpdate.result.value,true);
  await waitFor(()=>observedFrames.length>viewerFrameCount,'unrelated viewer update did not produce frame');
  assert.ok(await evaluate("window.viewerTrigger===document.querySelector('.post [data-wall-view-image]')&&document.querySelector('#wall-image-viewer').open&&document.querySelector('#wall-image-viewer img').style.transform.includes('rotate(90deg)')"),'live unrelated frame disturbed viewer rotation or trigger');

  await evaluate("document.querySelector('[data-image-action=fit]').click()");
  assert.ok(await evaluate("document.querySelector('#wall-image-viewer img').style.transform.includes('rotate(90deg)')"),'fit discarded image rotation');
  await evaluate("document.querySelector('[data-image-action=rotate-left]').click()");
  await waitDOM("document.querySelector('#wall-image-viewer img').style.transform.includes('rotate(0deg)')",'rotate counterclockwise failed');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('#wall-image-viewer').open && document.activeElement===window.viewerTrigger",'viewer Escape did not restore focus');
  console.log('Native image viewer, zoom, original/download and focus passed');

  // One local shared menu beside author, and a bottom trigger for long posts.
  const actionPost=await evaluate("Array.from(document.querySelectorAll('.thread .post')).find(p=>p.textContent.includes('Synthetic browser reply')).closest('[id^=post-]').id");
  const actionMenu='[id="'+actionPost+'"] [data-comment-menu]';
  await evaluate(`(()=>{const post=document.getElementById(${JSON.stringify(actionPost)});if(post.matches("details"))post.open=true;post.querySelector(".post-body").style.minHeight="550px";return true})()`);
  await waitDOM(`document.querySelector(${JSON.stringify('[id="'+actionPost+'"] [data-comment-menu-bottom]')})?.hidden===false`,'long comment bottom trigger unavailable');
  assert.ok(await evaluate(`(()=>{const menus=document.querySelectorAll(${JSON.stringify(actionMenu)});return menus.length===1&&!menus[0].open&&menus[0].closest('aside')&&menus[0].querySelector('[data-comment-copy]')&&menus[0].querySelector('[data-comment-menu-editor=label]')})()`),'comment menu must be a single metadata inventory');
  await send('Emulation.setDeviceMetricsOverride',{width:390,height:780,deviceScaleFactor:1,mobile:false});
  await evaluate(`(()=>{const menu=document.querySelector(${JSON.stringify(actionMenu)});const parent=menu.closest('.post');window.commentActionTrigger=parent.querySelector("[data-comment-menu-bottom]");window.commentActionTrigger.scrollIntoView({block:'center'});window.commentActionTrigger.focus();return true})()`);
  await waitDOM('document.activeElement===window.commentActionTrigger','bottom comment trigger not focused');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await waitDOM("document.querySelector('[data-comment-menu][open] .comment-action-options')&&!document.querySelector('.wall-editor-dialog:modal')",'bottom action keyboard popup missing');
  assert.ok(await evaluate("(()=>{const r=document.querySelector('[data-comment-menu][open] .comment-action-options').getBoundingClientRect();return r.left>=0&&r.right<=document.documentElement.clientWidth+1&&r.top>=0&&r.bottom<=document.documentElement.clientHeight+1})()"),'popup outside narrow viewport');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('[data-comment-menu][open]')&&document.activeElement===window.commentActionTrigger",'comment popup Escape did not restore bottom trigger');
  await send('Emulation.clearDeviceMetricsOverride');
  assert.ok(await evaluate("(()=>{const ids=[...document.querySelectorAll('[id]')].map(n=>n.id);return ids.length===new Set(ids).size})()"),'duplicate DOM IDs in shared comment controls');
  await evaluate(`(()=>{window.commentTopTrigger=document.querySelector(${JSON.stringify(actionMenu)}).querySelector('summary');window.commentTopTrigger.click();return true})()`);
  await waitDOM("document.querySelector('[data-comment-menu][open] .comment-action-options')&&!document.querySelector('.wall-editor-dialog:modal')&&document.activeElement===document.querySelector('[data-comment-menu][open] .comment-action-options a')",'top comment actions popup missing or focus not synchronously placed');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('[data-comment-menu][open]')&&document.activeElement===window.commentTopTrigger",'comment popup Escape did not restore top trigger');
  await evaluate(`(()=>{const post=document.getElementById(${JSON.stringify(actionPost)});window.labelSideTrigger=post.querySelector('aside [data-comment-label-editor]>summary');window.labelSideTrigger.click();return true})()`);
  await waitDOM("document.querySelector('[data-comment-label-editor][open] input[name=post_labels]')",'side metadata label editor missing');
  await evaluate(`(()=>{const dialog=document.querySelector('[data-comment-label-editor][open]');const input=dialog.querySelector('input[name=post_labels]');input.value='action-menu-draft';input.dispatchEvent(new Event('input',{bubbles:true}));const reply=document.querySelector('#reply form');void fetch(reply.action,{method:'POST',body:new URLSearchParams({csrf:reply.elements.csrf.value,body:'Synthetic live comment during action menu'})});return true})()`);
  await waitDOM("document.querySelector('.thread').textContent.includes('Synthetic live comment during action menu')&&document.querySelector('[data-comment-label-editor][open] input[name=post_labels]')?.value==='action-menu-draft'&&!document.getElementById('updates').textContent.includes('Apply update')",'unrelated WSS post deferred or disturbed open comment action draft');
  const affectedLabelUpdate=await send('Runtime.evaluate',{expression:`(async()=>{const f=document.querySelector('[data-comment-label-editor][open] form'),fields=new URLSearchParams({csrf:f.elements.csrf.value,expected_post_labels:f.elements.expected_post_labels.value,post_labels:'externally-changed-label'});return (await fetch(f.action,{method:'POST',body:fields})).ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(affectedLabelUpdate.result.value,true);
  await waitDOM("document.getElementById('updates').textContent.includes('Apply update')&&document.querySelector('[data-comment-label-editor][open] input[name=post_labels]')?.value==='action-menu-draft'",'affected WSS comment edit did not protect draft');

  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('[data-comment-label-editor][open]')&&document.querySelector('.thread').textContent.includes('externally-changed-label')&&!document.getElementById('updates').textContent.includes('Apply update')",'closing affected label editor did not automatically apply latest WSS update');
  console.log('Native top and bottom comment actions, side label editor, narrow viewport, keyboard focus and WSS draft protection passed');

  // The comment fork uses a single dialog, including after live fragments.
  const commentID = await evaluate("Array.from(document.querySelectorAll('.thread .post')).find(p=>p.textContent.includes('Synthetic browser reply')).querySelector('a[data-fork-trigger][data-post-id]').dataset.postId");
  const commentFork = 'a[data-fork-trigger][data-post-id="'+commentID+'"]';
  const openCommentFork=async()=>{await evaluate("(()=>{const trigger=document.querySelector('"+commentFork+"');const post=trigger.closest('.post').closest('[id^=post-]');if(post.matches('details'))post.open=true;window.forkMenuTrigger=trigger.closest('[data-comment-menu]').querySelector('summary');window.forkMenuTrigger.click();return true})()");await waitDOM("document.querySelector('[data-comment-menu][open] a[data-fork-trigger]')",'comment actions popup missing');await evaluate("document.querySelector('[data-comment-menu][open] a[data-fork-trigger]').click()")};
  await openCommentFork();
  await waitDOM("document.querySelector('#fork-dialog').matches(':modal') && document.activeElement.name==='title'", 'fork dialog not modal or focused');
  assert.equal(await evaluate("document.querySelector('#fork-dialog form').elements.post_id.value"), commentID);
  assert.equal(await evaluate("document.querySelectorAll('form[data-fork-form]').length"),1);
  await evaluate("document.querySelector('[data-fork-cancel]').click()");
  await waitDOM("!document.querySelector('#fork-dialog').open && document.activeElement===window.forkMenuTrigger", 'cancel did not restore comment focus');
  await openCommentFork();
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('#fork-dialog').open && document.activeElement===window.forkMenuTrigger", 'Escape did not restore comment focus');
  await openCommentFork();
  await evaluate(`(() => {
    const form=document.querySelector('#fork-dialog form');form.elements.title.value='   ';form.requestSubmit();
    return true;
  })()`);
  await waitDOM("document.querySelector('#fork-dialog').open && !document.querySelector('[data-fork-error]').hidden && document.querySelector('[data-fork-error]').textContent.includes('title')",'fork validation did not stay in dialog');
  await evaluate(`(() => {
    const form=document.querySelector('#fork-dialog form');form.elements.title.value='Synthetic fork title';
    const reply=document.querySelector('#reply form');
    void fetch(reply.action,{method:'POST',body:new URLSearchParams({csrf:reply.elements.csrf.value,body:'Synthetic post while fork open'})});
    return true;
  })()`);
  await waitDOM("document.querySelector('.thread').textContent.includes('Synthetic post while fork open')&&!document.getElementById('updates').textContent.includes('Apply update')&&document.querySelector('#fork-dialog').open",'unrelated live activity deferred or replaced the open fork modal');
  assert.equal(await evaluate("document.querySelector('#fork-dialog input[name=title]').value"),'Synthetic fork title');
  await evaluate("document.querySelector('#fork-dialog form').requestSubmit()");
  await waitDOM("location.pathname!=="+JSON.stringify(path)+" && document.querySelector('h1').textContent==='Synthetic fork title' && document.body.textContent.includes('Forked from')",'fork submission did not create child');
  assert.ok((await evaluate("document.querySelector('.fork-links a').href")).endsWith('#post-'+commentID),'fork backlink missing source comment');
  const childPath=await evaluate('location.pathname');
  await waitDOM("document.querySelector('#reply textarea') && document.querySelector('a[data-parent-context]') && window.historyProofSockets?.some(s=>s.readyState===1)",'child context trigger/live socket not ready');
  await evaluate(`(() => {
    const input=document.querySelector('#reply textarea');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));input.value='Child draft during parent preview';input.dispatchEvent(new Event('input',{bubbles:true}));
    window.parentContextTrigger=document.querySelector('a[data-parent-context]');window.parentContextTrigger.click();
  })()`);
  await waitDOM("document.querySelector('#parent-context-dialog')?.matches(':modal') && document.querySelector('[data-context-post=\""+commentID+"\"]')",'read-only parent modal not rendered');
  assert.ok(await evaluate("document.querySelectorAll('#parent-context-dialog [data-context-post]').length>=2"),'earlier parent context missing');
  assert.ok(await evaluate("!document.querySelector('#parent-context-dialog form') && document.querySelector('#parent-context-dialog').textContent.includes('Source comment') && !document.querySelector('#parent-context-dialog').textContent.includes('Synthetic post while fork open')"),'parent actions or later history leaked');
  await evaluate(`(() => {
    window.parentContextNode=document.querySelector('#parent-context-dialog');
    const reply=document.querySelector('#reply form');
    void fetch(reply.action,{method:'POST',body:new URLSearchParams({csrf:reply.elements.csrf.value,body:'Child live activity during parent preview',post_kind:'information'})});
  })()`);
  await waitDOM("document.querySelector('.thread').textContent.includes('Child live activity during parent preview')&&!document.getElementById('updates').textContent.includes('Apply update')&&document.querySelector('#parent-context-dialog')===window.parentContextNode",'unrelated child update deferred or replaced parent context dialog');
  assert.equal(await evaluate("document.querySelector('#reply textarea').value"),'Child draft during parent preview');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('#parent-context-dialog') && document.activeElement===window.parentContextTrigger",'parent context close did not restore focus');
  assert.equal(await evaluate("document.querySelector('#reply textarea').value"),'Child draft during parent preview');
  await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('#reply form').requestSubmit()");
  await waitDOM("document.querySelector('.thread').textContent.includes('Child draft during parent preview') && document.querySelector('#reply textarea').value===''",'child reply after preview was lost');
  await send('Page.navigate',{url:base+childPath+'/parent-context'});
  await waitDOM("document.querySelector('main[data-wall]')?.id==='wall-parent-context' && document.querySelector('[data-context-post=\""+commentID+"\"]')",'standalone parent context fallback missing');
  assert.ok(await evaluate("document.querySelector('main[data-wall]').dataset.card==='' && !document.querySelector('#reply') && !document.querySelector('main[data-wall] form')"),'standalone context triggered card behavior');
  console.log('Native parent context, bounded source history, modal focus, live child draft and fallback passed');
  await send('Page.navigate',{url:base+path+'/fork?post_id='+commentID});
  await waitDOM("document.querySelector('form[data-fork-form]') && !document.querySelector('#fork-dialog')",'native fallback fork form missing');
  await submit(path+'/fork',{title:'Synthetic fallback fork'});
  await waitDOM("document.querySelector('h1').textContent==='Synthetic fallback fork' && document.body.textContent.includes('Forked from')",'native fallback fork failed');
  // A separately loaded post-block module may lag behind SPA navigation.
  // Hold that exact module request, and observe readiness at WSS construction.
  await send('Page.addScriptToEvaluateOnNewDocument',{source:`{
    const NativeSocket=window.WebSocket;
    window.wallFragments=[];window.wallSubscriptions=[];
    window.WebSocket=class extends NativeSocket {
      constructor(...args){
        super(...args);
        if(new URL(args[0],location.href).pathname==='/ws'){
          window.wallControlsAtSocket=document.documentElement.classList.contains('has-post-block-controls');
          window.wallSocket=this;
          this.addEventListener('message',e=>{
            try {const v=JSON.parse(e.data);if(v.type==='fragment')window.wallFragments.push(v)}catch{}
          });
        }
      }
      send(data){try{const v=JSON.parse(data);if(v.type==='subscribe')window.wallSubscriptions.push(v)}catch{}return super.send(data)}
    };
  }`});
  await send('Fetch.enable',{patterns:[{urlPattern:'*/assets/post-blocks.mjs',requestStage:'Request'}]});
  await send('Page.navigate',{url:base+path+'?tab=links'});
  await waitDOM("location.pathname==="+JSON.stringify(path)+" && document.querySelector('[data-wall-frame=references]') && !document.body.textContent.includes('Synthetic fallback fork')",'ordinary references mixed with internal forks');
  await waitDOM("window.wallControlsAtSocket!==undefined && document.documentElement.classList.contains('has-post-block-controls')", 'Wall and post controls did not initialize');
  assert.ok(delayedPostBlockRequests>0,'the post-block module was not actually delayed');
  assert.equal(await evaluate('window.wallControlsAtSocket'),true,'Wall connected before post controls were installed');
  await send('Fetch.disable');
  // Reference type uses stable known keys and an explicit custom choice.
  await evaluate("Array.from(document.querySelectorAll('[data-wall-frame=references] summary')).find(e=>e.textContent==='Add reference').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal select[name=relationship]')",'reference type picker missing');
  await evaluate(`(()=>{const f=document.querySelector('.wall-editor-dialog:modal form');f.elements.relationship.value='repository';f.elements.url.value='https://example.test/synthetic/repo';f.elements.label.value='Synthetic repository reference';f.elements.featured.checked=true;if(f.elements.custom_relationship.offsetParent!==null)throw Error('custom input visible for known type');f.requestSubmit();return true})()`);
  await waitDOM("document.querySelector('[data-wall-frame=references] a[href=\"https://example.test/synthetic/repo\"]') && !document.querySelector('.wall-editor-dialog:modal')",'known typed reference not saved');
  await evaluate("Array.from(document.querySelectorAll('[data-wall-frame=references] summary')).find(e=>e.textContent==='Add reference').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal select[name=relationship]')",'custom type picker missing');
  await evaluate(`(()=>{const f=document.querySelector('.wall-editor-dialog:modal form');f.elements.relationship.value='__custom';if(f.elements.custom_relationship.offsetParent===null)throw Error('custom input not shown');f.elements.custom_relationship.value='invoice-custom';f.elements.url.value='https://example.test/synthetic/invoice';f.elements.featured.checked=true;f.requestSubmit();return true})()`);
  await waitDOM("Array.from(document.querySelectorAll('[data-wall-frame=references] a.tag')).some(a=>a.textContent==='invoice-custom')",'custom typed reference not saved');
  assert.ok(await evaluate("Array.from(document.querySelectorAll('[data-wall-frame=references] a.tag')).some(a=>a.textContent==='Repository'&&decodeURIComponent(a.href).includes('link.type'))"),'reference type not search-linked');
  await waitDOM("document.querySelector('[data-wall-frame=featured-references] a[href=\"https://example.test/synthetic/repo\"]')&&document.querySelector('[data-wall-frame=featured-references] a[href=\"https://example.test/synthetic/invoice\"]')",'multiple featured links not in header');
  await send('Emulation.setDeviceMetricsOverride',{width:360,height:900,deviceScaleFactor:1,mobile:false});
  assert.ok(await evaluate("(()=>{const x=document.querySelector('[data-wall-frame=featured-references]');return x.scrollWidth<=x.clientWidth+2})()"),'featured header overflows narrow screen');
  await send('Emulation.clearDeviceMetricsOverride');
  await evaluate("Array.from(document.querySelectorAll('[data-wall-frame=references] div')).find(d=>d.querySelector(':scope > p a[href=\"https://example.test/synthetic/invoice\"]'))?.querySelector('summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal input[name=featured]')?.checked",'featured edit omitted current flag');
  await evaluate("const f=document.querySelector('.wall-editor-dialog:modal form');f.elements.featured.checked=false;f.requestSubmit()");
  await waitDOM("!document.querySelector('.wall-editor-dialog:modal')&&!document.querySelector('[data-wall-frame=featured-references] a[href=\"https://example.test/synthetic/invoice\"]')&&document.querySelector('[data-wall-frame=references] a[href=\"https://example.test/synthetic/invoice\"]')",'demoting featured link removed or retained wrong data');
  await evaluate("document.querySelector('.card-tabs a[href*=\"tab=relationships\"]').click()");
  await waitDOM("document.querySelector('[data-wall-frame=relationships]') && document.body.textContent.includes('Synthetic fallback fork') && !document.querySelector('[data-wall-frame=thread]') && !document.querySelector('#reply[data-footer-mode=reply] [data-footer-reply-panel]').hidden",'relationships tab did not show visible fork without discussion clutter');

  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("document.querySelector('[data-wall-frame=thread]') && document.querySelector('#reply')",'return to parent discussion failed');
  console.log('Native fork dialog, focus, error, live update, backlink and fallback passed');

  await waitDOM("document.querySelector('.card-tabs [aria-current=page]').textContent==='Comments' && !document.querySelector('[data-wall-frame=rules]') && !document.querySelector('[data-wall-frame=external]')",'secondary panels crowd discussion');
  await evaluate("document.querySelector('.card-tabs a[href*=\"tab=rules\"]').click()");
  await waitDOM("new URL(location.href).searchParams.get('tab')==='rules' && document.querySelector('[data-wall-frame=rules]') && !document.querySelector('[data-wall-frame=thread]') && !document.querySelector('#reply[data-footer-mode=reply] [data-footer-reply-panel]').hidden",'rules tab did not replace discussion view');
  await waitDOM("window.wallFragments.some(v=>v.path.includes('tab=rules'))",'previous rules subscription frame did not arrive');
  await evaluate("document.querySelector('.card-tabs a[href*=\"tab=external\"]').click()");
  await waitDOM("new URL(location.href).searchParams.get('tab')==='external' && document.querySelector('[data-wall-frame=external]')",'external tab did not render');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("document.querySelector('#reply') && document.querySelector('[data-post-wrap]')",'return to discussion failed');
  await evaluate(`(() => {
    window.keptPost=document.querySelector('.thread>article,.thread>details');
    window.keptWrap=window.keptPost.querySelector('[data-post-wrap]');
    window.keptWrap.click();
    window.keptCopy=window.keptPost.querySelector('[data-post-copy]');
    Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async()=>{}}});
    window.keptCopy.click();
    window.keptWrap.focus();
  })()`);
  await waitDOM("window.keptCopy.textContent==='Copied'",'post Copy action did not establish feedback');
  const keptState=()=>evaluate(`({
    same:window.keptPost===document.querySelector('.thread>article,.thread>details'),
    wrapped:window.keptWrap.getAttribute('aria-pressed')==='true',
    focused:document.activeElement===window.keptWrap,
    copied:window.keptCopy.textContent==='Copied'
  })`);
  const expectedLocal={same:true,wrapped:true,focused:true,copied:true};
  assert.deepEqual(await keptState(),expectedLocal,'post interaction state not established before push');
  // An independent mutation must arrive as server HTML over WSS, not a
  // browser invalidation followed by another fragment GET.
  await evaluate(`(() => {
    window.fragmentGets=0;const original=window.fetch;
    window.fetch=(url,options)=>{if(new Headers(options?.headers).has('X-Wall-Fragment'))window.fragmentGets++;return original(url,options)};
    const form=document.querySelector('form[action="'+location.pathname+'/posts"]');
    void original(form.action,{method:'POST',body:new URLSearchParams({csrf:form.elements.csrf.value,body:'Synthetic pushed post'})});
    return true;
  })()`);
  await waitDOM("document.body.textContent.includes('Synthetic pushed post')", 'direct HTML push did not arrive');
  assert.equal(await evaluate('window.fragmentGets'),0,'live update performed a fragment GET');
  assert.deepEqual(await keptState(),expectedLocal,'live append replaced unchanged post or lost local state');
  // Repeat the accepted server frame and replay a superseded subscription
  // frame. Only the current path/generation may update the discussion.
  await evaluate(`(() => {
    const newest=window.wallFragments.at(-1);
    const old=window.wallFragments.find(v=>v.path.includes('tab=rules'));
    if(!newest||!old||newest.path!==location.pathname+location.search)throw Error('missing captured WSS frames');
    for(const frame of [newest,old,newest])window.wallSocket.dispatchEvent(new MessageEvent('message',{data:JSON.stringify(frame)}));
  })()`);
  assert.deepEqual(await keptState(),expectedLocal,'repeated or previous-subscription frame lost interaction state');
  assert.ok(await evaluate("document.body.textContent.includes('Synthetic pushed post') && document.querySelector('#reply')"),'old subscription frame replaced discussion');
  await evaluate(`(()=>{
   const title=document.querySelector('.card-heading h1'),range=document.createRange();
   range.setStart(title.firstChild,0);range.setEnd(title.firstChild,title.firstChild.length);getSelection().removeAllRanges();getSelection().addRange(range);
   window.selectedHeading=title;const form=document.querySelector('form[action="'+location.pathname+'/posts"]');
   void fetch(form.action,{method:'POST',body:new URLSearchParams({csrf:form.elements.csrf.value,body:'Header selection proof'})});
   return true;
  })()`);
  await waitDOM("document.body.textContent.includes('Header selection proof')",'second real append did not arrive');
  assert.ok(await evaluate("window.selectedHeading===document.querySelector('.card-heading h1')&&getSelection().anchorNode===window.selectedHeading.firstChild&&getSelection().toString()==='Synthetic browser discussion'"),'relevant post append replaced unchanged title selection');



  // The reader can open or close a resolved comment. Both choices survive
  // repeated frames, an unrelated card mutation, and new content in that
  // same folded comment (owner reclassification preserves resolution).
  const folded = await send('Runtime.evaluate',{expression:`(async()=>{
    const f=document.querySelector('#reply form');
    for(const body of ['Folded closed proof','Folded open proof']){
      const r=await fetch(f.action,{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,body,post_kind:'legacy',post_done:'1'})});
      if(!r.ok)throw Error('create folded post');
    }
    return true;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(folded.result.value,true);
  const proofNames=['Folded closed proof','Folded open proof'];
  const proofPosts=names=>`[...document.querySelectorAll('[data-wall-frame=thread]>[id^=post-]')].filter(p=>${JSON.stringify(names)}.includes(p.querySelector('.post-body')?.textContent.trim()))`;
  const presentProofPosts=async(names)=>{
    for(const name of names){
      const expr=proofPosts([name]);
      await waitDOM(`${expr}.length===1`,'presentation fixture missing');
      await evaluate(`${expr}[0].querySelector('.post-body').scrollIntoView({block:'center'});true`);
      const id=await evaluate(`${expr}[0].id`);
      await waitFor(async()=>{
        const r=await send('Runtime.evaluate',{expression:`(async()=>{const d=new DOMParser().parseFromString(await (await fetch(location.pathname+location.search)).text(),'text/html');const p=d.getElementById(${JSON.stringify(id)});return !!p&&!p.matches('[data-unseen-post]')})()`,awaitPromise:true,returnByValue:true});
        return r.result.value===true;
      },'visible comment presentation receipt missing');
    }
  };
  await waitDOM(`${proofPosts(proofNames)}.length===2 && ${proofPosts(proofNames)}.every(p=>p.tagName==='ARTICLE')`,'automatically resolved posts must be visible on first presentation');
  await presentProofPosts(proofNames);
  // A fresh view may fold them; the first presentation must never hide itself.
  assert.ok(await evaluate(`${proofPosts(proofNames)}.every(p=>p.tagName==='ARTICLE'||p.open)`),'first presentation hid its own comment');
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent('=Tag(pilot:browser)')});
  const foldOriginLink="Array.from(document.querySelectorAll('.queue td:first-child a[data-nav]')).find(a=>a.textContent==='Synthetic browser discussion')";
  await waitDOM(`document.readyState==='complete'&&window.wallSubscriptions?.some(s=>s.path===location.pathname+location.search)&&Boolean(${foldOriginLink})`,'fold proof origin queue not initialized');
  await evaluate(foldOriginLink+".click()");
  await waitDOM(`${proofPosts(proofNames)}.length===2 && ${proofPosts(proofNames)}.every(p=>p.matches('details.resolved-post:not([open])')) && history.state?.wallOrigin===document.querySelector('main[data-wall]').dataset.origin && !!history.state?.wallOrigin`,'seen resolved comments did not fold on reopening from a queue');
  // Reload a clean card URL with a real remembered queue origin. Open one
  // disclosure as soon as the server DOM is parsed, before Wall's origin
  // hydration/module initialization, and verify that hydration preserves it.
  const foldOrigin=await evaluate('history.state.wallOrigin');
  const earlyFoldID=await evaluate(`${proofPosts(['Folded open proof'])}[0].id`);
  const probe=await send('Page.addScriptToEvaluateOnNewDocument',{source:`if(location.pathname===${JSON.stringify(path)}){
    const early=new MutationObserver(()=>{const p=document.getElementById(${JSON.stringify(earlyFoldID)});if(!p?.matches('details.resolved-post'))return;window.earlyFoldWasClosed=!p.open;p.open=true;early.disconnect()});early.observe(document,{childList:true,subtree:true})
  }`});
  await send('Page.reload');
  await waitDOM("document.readyState==='complete'&&window.earlyFoldWasClosed===true",'native early disclosure was not initially closed before hydration');
  await send('Page.removeScriptToEvaluateOnNewDocument',{identifier:probe.identifier});
  // A parsed initial page is not yet a live view. Wait for origin hydration,
  // initialized controls and an actual frame for this exact subscription.
  await waitDOM(`(()=>{const sub=window.wallSubscriptions?.at(-1);if(!sub||sub.path!==location.pathname+location.search||sub.origin!==(document.querySelector('main[data-wall]').dataset.origin||'')||document.readyState!=='complete'||!document.documentElement.classList.contains('has-post-block-controls'))return false;
    const frame=window.wallFragments?.findLast(f=>f.generation===sub.generation&&f.path===sub.path);if(!frame)return false;
    const parsed=new DOMParser().parseFromString(frame.html,'text/html');return ${proofPosts(proofNames)}.every(p=>parsed.getElementById(p.id)?.matches('details.resolved-post:not([open])'))
  })()`,'folded view live subscription/origin not initialized');
  assert.equal(await evaluate("history.state.wallOrigin"),foldOrigin,'hydration lost the remembered queue origin');
  assert.ok(await evaluate(`document.getElementById(${JSON.stringify(earlyFoldID)})?.open`),'origin hydration discarded an early manual disclosure');
  // This clean reload created a new document. Install the actual network
  // monitor again after hydration, before replay and independent mutations.
  await evaluate(`(() => {
    const original=window.fetch;window.fragmentGets=0;
    window.fetch=(url,options)=>{if(new Headers(options?.headers).has('X-Wall-Fragment'))window.fragmentGets++;return original(url,options)};
  })()`);
  await evaluate(`(()=>{
    const find=body=>[...document.querySelectorAll('details.resolved-post')].find(d=>d.textContent.includes(body));
    window.foldClosed=find('Folded closed proof');window.foldOpen=find('Folded open proof');
    window.foldClosed.open=false;window.foldOpen.open=true;
    window.foldIDs=[window.foldClosed.id,window.foldOpen.id];
    return true;
  })()`);
  const foldState=()=>evaluate(`window.foldIDs.map(id=>document.getElementById(id)?.open)`);
  assert.deepEqual(await foldState(),[false,true]);
  await evaluate(`(()=>{const sub=window.wallSubscriptions.at(-1);const frame=window.wallFragments.findLast(f=>f.path===sub.path&&f.generation===sub.generation);if(!frame)throw Error('current live frame missing');for(let i=0;i<3;i++)window.wallSocket.dispatchEvent(new MessageEvent('message',{data:JSON.stringify(frame)}));return true})()`);
  assert.deepEqual(await foldState(),[false,true],'identical live frame changed disclosure state');
  assert.ok(await evaluate("window.foldClosed===document.getElementById(window.foldIDs[0])&&window.foldOpen===document.getElementById(window.foldIDs[1])"),'identical live frame replaced a reader disclosure node');
  // Real mutation outside this discussion produces an independent server
  // frame; then alter each folded post while preserving its resolution.
  const foldMutation = await send('Runtime.evaluate',{expression:`(async()=>{
    const csrf=document.querySelector('#reply input[name=csrf]').value;
    const unrelated=await fetch('/cards',{method:'POST',body:new URLSearchParams({csrf,title:'Fold unrelated card',body:'Independent mutation'})});
    if(!unrelated.ok)throw Error('unrelated create');
    for(const id of window.foldIDs){
      const form=document.getElementById(id).querySelector('form[action$="/kind"]');
      const r=await fetch(form.action,{method:'POST',body:new URLSearchParams({csrf,expected_kind:'legacy',kind:'action'})});
      if(!r.ok)throw Error('reclassify folded post');
    }
    return true;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(foldMutation.result.value,true);
  await waitDOM(`window.foldIDs.every(id=>document.getElementById(id)?.querySelector('input[name=expected_kind]')?.value==='action')`,'folded post content did not update');
  assert.deepEqual(await foldState(),[false,true],'changed folded posts lost reader disclosure state');
  assert.equal(await evaluate('window.fragmentGets'),0,'folded comment WSS update performed a fragment GET');
  console.log('Native resolved comment open/closed state survives live refresh and changed content');

  await evaluate(`(() => {
    const form=document.querySelector('form[action="'+location.pathname+'/posts"]');
    form.elements.body.value='Unsaved synthetic reply';
    form.elements.body.dispatchEvent(new Event('input',{bubbles:true}));
    void fetch(form.action,{method:'POST',body:new URLSearchParams({csrf:form.elements.csrf.value,body:'Synthetic second pushed post',post_kind:'information'})});
    return true;
  })()`);
  await waitDOM("document.querySelector('.thread').textContent.includes('Synthetic second pushed post')&&!document.getElementById('updates').textContent.includes('Apply update')&&document.querySelector('#reply textarea').value==='Unsaved synthetic reply'", 'unrelated post was deferred or disturbed dirty reply');
  // A card title update actually changes the reply concurrency guard, unlike
  // appending an informational post. The still-unsent composer must NOT rebase.
  const affectedReply=await send('Runtime.evaluate',{expression:`(async()=>{const f=document.querySelector('#reply form'),card=document.querySelector('main[data-wall]').dataset.card;window.protectedReply=f;window.protectedReplyRev=f.elements.reply_revision.value;const html=await fetch('/cards/'+card).then(r=>r.text()),doc=new DOMParser().parseFromString(html,'text/html'),remote=doc.querySelector('.card-actions-menu [data-wall-frame=edit] form'),title=remote.elements.title.value;return (await fetch(remote.getAttribute('action'),{method:'POST',body:new URLSearchParams({csrf:remote.elements.csrf.value,expected_revision:remote.elements.expected_revision.value,title:title+' temporarily changed'})})).ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(affectedReply.result.value,true);
  await waitDOM("document.getElementById('updates').textContent.includes('Apply update')&&window.protectedReply===document.querySelector('#reply form')&&window.protectedReply.elements.reply_revision.value===window.protectedReplyRev&&window.protectedReply.elements.body.value==='Unsaved synthetic reply'",'affected reply concurrency guard was overwritten');
  // Restore the fixture title using the actual new server revision. Preserve
  // the original stale reply token until explicit review/discard.
  const restoreReplyTitle=await send('Runtime.evaluate',{expression:`(async()=>{const card=document.querySelector('main[data-wall]').dataset.card,html=await fetch('/cards/'+card).then(r=>r.text()),doc=new DOMParser().parseFromString(html,'text/html'),f=doc.querySelector('.card-actions-menu [data-wall-frame=edit] form'),title=f.elements.title.value.replace(/ temporarily changed$/,'');return (await fetch(f.getAttribute('action'),{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,expected_revision:f.elements.expected_revision.value,title})})).ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(restoreReplyTitle.result.value,true);
  assert.equal(await evaluate("document.querySelector('#reply textarea').value"),'Unsaved synthetic reply');
  assert.equal(await evaluate('window.fragmentGets'),0);
  console.log('Native WSS HTML push without GET and dirty draft preservation passed');
  await send('Page.navigate',{url:base+'/?view=all&tags='+encodeURIComponent('pilot:browser AND NOT archived')});
  await waitDOM("document.querySelector('input[name=q]').value.includes('Tag(\"pilot:browser\")') && document.body.textContent.includes('Synthetic browser discussion')",'exact access-tag query missing');
  assert.ok(await evaluate("!document.querySelector('.queue-nav [aria-current=page]')"),'custom expression unexpectedly marked as a preset');
  await waitDOM("window.wallFragments?.some(v=>v.path===location.pathname+location.search)",'queue live subscription did not arrive');
  await evaluate(`(() => {
    const main=document.querySelector('main[data-wall]'),link=main.querySelector('.queue td:first-child a[data-nav]');
    window.queueIdentity={main,link,text:link.firstChild,href:link.href,count:0};
    const range=document.createRange();range.setStart(link.firstChild,0);range.setEnd(link.firstChild,link.firstChild.length);getSelection().removeAllRanges();getSelection().addRange(range);
    if(getSelection().anchorNode!==link.firstChild||getSelection().toString()!==link.textContent)throw Error("selection setup failed");
    window.queueObserver=new MutationObserver(records=>window.queueIdentity.count+=records.filter(r=>r.type==='childList').length);
    window.queueObserver.observe(main,{childList:true,subtree:true});
    const frame=window.wallFragments.filter(v=>v.path===location.pathname+location.search).at(-1);
    for(const repeat of [frame,frame])window.wallSocket.dispatchEvent(new MessageEvent('message',{data:JSON.stringify(repeat)}));
    return true;
  })()`);
  await delay(150);
  const queueSelection=()=>evaluate(`({same:document.querySelector('main[data-wall]')===window.queueIdentity.main&&document.querySelector('.queue td:first-child a[data-nav]')===window.queueIdentity.link,selected:getSelection().toString(),anchor:getSelection().anchorNode===window.queueIdentity.text,href:window.queueIdentity.link.href===window.queueIdentity.href,mutations:window.queueIdentity.count})`);
  const selectionExpected={same:true,selected:'Synthetic browser discussion',anchor:true,href:true,mutations:0};
  assert.deepEqual(await queueSelection(),selectionExpected,'identical queue push disrupted selection or replaced DOM');
  await evaluate(`(() => {
    window.oldFrameCount=window.wallFragments.length;
    return true;
  })()`);
  // Fetch the unrelated card's current revision instead of assuming fixture update counts.
  const unrelated=await send("Runtime.evaluate",{expression:`(async()=>{
    const target=${JSON.stringify(capturePath)},response=await fetch(target),doc=new DOMParser().parseFromString(await response.text(),'text/html');
    const revision=doc.querySelector('input[name=expected_revision]').value,csrf=doc.querySelector('input[name=csrf]').value;
    return (await fetch(target+'/update',{method:'POST',body:new URLSearchParams({csrf,expected_revision:revision,title:'Unrelated card updated again'})})).ok;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(unrelated.result.value,true,'unrelated fixture update failed');
  await waitDOM("window.wallFragments.length>window.oldFrameCount",'unrelated card mutation did not emit a frame');
  assert.deepEqual(await queueSelection(),selectionExpected,'unrelated card update replaced unchanged queue or selection');
  await evaluate(`(() => {
    const main=window.queueIdentity.main,input=main.querySelector('input[name=q]');
    input.focus();input.value='draft preserve';input.setSelectionRange(1,6);input.dispatchEvent(new Event('input',{bubbles:true}));
    const frame=window.wallFragments.filter(v=>v.path===location.pathname+location.search).at(-1);
    window.wallSocket.dispatchEvent(new MessageEvent('message',{data:JSON.stringify(frame)}));
    window.draftInput=input;return true;
  })()`);
  assert.ok(await evaluate("document.activeElement===window.draftInput&&window.draftInput.value==='draft preserve'&&window.draftInput.selectionStart===1&&window.draftInput.selectionEnd===6&&!document.getElementById('updates').textContent.includes('Apply update')"),'identical frame disturbed focused draft or emitted false update');
  await evaluate("window.draftInput.form.querySelector('.queue-query-picker').open=true;window.queryDraftPicker=window.draftInput.form.querySelector('.queue-query-picker')");
  const catalogUpdate=await send("Runtime.evaluate",{expression:`(async()=>{
    const target=${JSON.stringify(capturePath)},response=await fetch(target),doc=new DOMParser().parseFromString(await response.text(),'text/html');
    const revision=doc.querySelector('input[name=expected_revision]').value,csrf=doc.querySelector('input[name=csrf]').value;
    return (await fetch(target+'/update',{method:'POST',body:new URLSearchParams({csrf,expected_revision:revision,labels:'needs-triage,wss-query-draft'})})).ok;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(catalogUpdate.result.value,true);
  await waitDOM("document.querySelector('#formula-workflow-labels option[value=wss-query-draft]')",'live suggestions did not refresh');
  assert.ok(await evaluate("document.activeElement===window.draftInput&&window.draftInput.value==='draft preserve'&&window.draftInput.selectionStart===1&&window.draftInput.selectionEnd===6&&window.queryDraftPicker.open&&window.queryDraftPicker.isConnected&&!document.getElementById('updates').textContent.includes('Apply update')"),'changed catalog disturbed search draft or deferred live update');
  console.log('Native identical and changed live queue frames preserve search draft, caret, Add and suggestions');
  await evaluate("window.originalConfirm=window.confirm;window.queryDiscardPrompts=0;window.confirm=()=>{window.queryDiscardPrompts++;return false};Array.from(document.querySelectorAll('.queue-nav a')).find(a=>a.dataset.filterName==='All').click()");

  await waitDOM("document.querySelector('.queue-nav [aria-current=page]').dataset.filterName==='All' && document.body.textContent.includes('Unrelated card updated again')",'all queue missing fixture');
  assert.equal(await evaluate('window.queryDiscardPrompts'),0,'navigating from non-mutating search caused discard warning');
  await evaluate('window.confirm=window.originalConfirm');
  await evaluate(`(()=>{
    const main=document.querySelector('main[data-wall]'),link=Array.from(main.querySelectorAll('.queue td:first-child a[data-nav]')).find(a=>a.textContent==='Synthetic browser discussion'),row=link.closest('tr');
    const range=document.createRange();range.setStart(link.firstChild,0);range.setEnd(link.firstChild,link.firstChild.length);getSelection().removeAllRanges();getSelection().addRange(range);
    window.actualQueue={main,link,row,search:main.querySelector('input[name=q]'),changed:Array.from(main.querySelectorAll('.queue tr')).find(r=>r.textContent.includes('Unrelated card updated again'))};
    return true;
  })()`);
  const actualUpdate=await send("Runtime.evaluate",{expression:`(async()=>{
    const target=${JSON.stringify(capturePath)},response=await fetch(target),doc=new DOMParser().parseFromString(await response.text(),'text/html');
    const revision=doc.querySelector('input[name=expected_revision]').value,csrf=doc.querySelector('input[name=csrf]').value;
    return (await fetch(target+'/update',{method:'POST',body:new URLSearchParams({csrf,expected_revision:revision,title:'Visible row changed'})})).ok;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(actualUpdate.result.value,true);
  await waitDOM("document.body.textContent.includes('Visible row changed')",'actual live queue row update not visible');
  assert.ok(await evaluate("document.querySelector('main[data-wall]')===window.actualQueue.main&&window.actualQueue.row.isConnected&&window.actualQueue.link.isConnected&&window.actualQueue.search===document.querySelector('input[name=q]')&&!window.actualQueue.changed.isConnected&&getSelection().toString()==='Synthetic browser discussion'"),'actual changed row replaced unaffected selection/search/queue');
  const selectedUpdate=await send("Runtime.evaluate",{expression:`(async()=>{const target=new URL(window.actualQueue.link.href).pathname,response=await fetch(target),doc=new DOMParser().parseFromString(await response.text(),'text/html');const revision=doc.querySelector('input[name=expected_revision]').value,csrf=doc.querySelector('input[name=csrf]').value;return (await fetch(target+'/update',{method:'POST',body:new URLSearchParams({csrf,expected_revision:revision,title:'Selected row changed temporarily'})})).ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(selectedUpdate.result.value,true);
  await waitDOM("document.getElementById('updates').textContent.includes('Apply update')&&window.actualQueue.link.isConnected&&getSelection().toString()==='Synthetic browser discussion'",'changed selected row was not protected');
  await evaluate('getSelection().removeAllRanges()');
  await waitDOM("document.body.textContent.includes('Selected row changed temporarily')&&!document.getElementById('updates').textContent.includes('Apply update')",'selection clear did not apply pending row update');
  const selectedRestore=await send("Runtime.evaluate",{expression:`(async()=>{const target=new URL(window.actualQueue.link.href).pathname,response=await fetch(target),doc=new DOMParser().parseFromString(await response.text(),'text/html');const revision=doc.querySelector('input[name=expected_revision]').value,csrf=doc.querySelector('input[name=csrf]').value;return (await fetch(target+'/update',{method:'POST',body:new URLSearchParams({csrf,expected_revision:revision,title:'Synthetic browser discussion'})})).ok})()`,awaitPromise:true,returnByValue:true});
  assert.equal(selectedRestore.result.value,true);
  await waitDOM("document.body.textContent.includes('Synthetic browser discussion')&&!document.getElementById('updates').textContent.includes('Apply update')",'restored row update not visible');
  console.log('Native actual row update retains unaffected row, selection and search passed');
  const fixture=await send("Runtime.evaluate",{expression:`(async()=>{
    const csrf=document.querySelector('form[action="/cards"] input[name=csrf]').value;
    for(const suffix of ['A','B','C']){
      const r=await fetch('/cards',{method:'POST',body:new URLSearchParams({csrf,title:'Origin fixture '+suffix,status:'blocked',body:'Fixture'})});
      if(!r.ok)return false;
    }
    return true;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(fixture.result.value,true,'origin fixtures failed');
  const originQuery='=AND(Status(blocked) Text("Origin fixture")) OrderBy(title,asc)';
  // The clean link's contextual data is consumed by Wall's navigation module.
  // Prove this draft test actually opens the selected sorted query, not the
  // intentional default-Inbox fallback of an early native anchor click.
  const originLink="Array.from(document.querySelectorAll('.queue td:first-child a[data-nav]')).find(a=>a.textContent==='Origin fixture B')";
  await withDelayedNavigationModule(async()=>{
    await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(originQuery)});
    await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&Boolean("+originLink+")",'enhanced origin fixture queue missing');
  });
  const expectedOrigin=JSON.parse(Buffer.from(await evaluate(originLink+".dataset.wallOrigin"),'base64url').toString('utf8'));
  assert.equal(expectedOrigin.q,originQuery,'fixture did not render the selected query');
  await evaluate(originLink+".click()");
  await waitDOM("document.querySelector('h1').textContent==='Origin fixture B' && document.querySelector('[aria-label=\"Originating queue\"]')",'origin card navigation failed');
  await waitDOM("!new URL(location.href).searchParams.has('origin') && history.state?.wallOrigin===document.querySelector('main[data-wall]').dataset.origin",'origin opening timestamp was not captured');
  let captured=await evaluate("history.state.wallOrigin");
  assert.ok(captured,'explicit origin not in per-tab history');
  const actualOrigin=JSON.parse(Buffer.from(captured,'base64url').toString('utf8'));
  for(const field of ['q','p','i','k'])assert.equal(actualOrigin[field],expectedOrigin[field],`draft fixture lost captured origin (${field})`);
  assert.ok(actualOrigin.t>0,'origin opening timestamp not recorded');
  const draftEvent=await evaluate(`(()=>{const f=document.querySelector('#reply form'),t=f.elements.body;((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));t.value='Unsent card B draft';t.dispatchEvent(new Event('input',{bubbles:true}));f.elements.post_labels.value='review, proof';f.elements.post_labels.dispatchEvent(new Event('input',{bubbles:true}));t.setSelectionRange(t.value.length,t.value.length);const d=new DataTransfer();d.items.add(new File(['draft bytes'],'saved-draft.txt',{type:'text/plain'}));t.dispatchEvent(new ClipboardEvent('paste',{clipboardData:d,bubbles:true,cancelable:true}));return f.elements.reply_event.value})()`);
  await evaluate("(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==false)t.click()})(document.querySelector('[data-with-reply]'));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()");
  try{
    await waitDOM("document.querySelector('h1').textContent==='Origin fixture C' && document.querySelector('#reply form').elements.body.value==='' && !new URL(location.href).searchParams.has('origin')",'per-card draft crossed into another card');
  }catch(error){
    console.error('Synthetic draft navigation state',await evaluate(`JSON.stringify({title:document.querySelector('h1')?.textContent,origin:document.querySelector('main[data-wall]')?.dataset.origin,hasDraft:Boolean(document.querySelector('#reply form')?.elements.body.value),queryOriginInURL:new URL(location.href).searchParams.has('origin'),updates:document.querySelector('#updates')?.textContent})`));
    throw error;
  }
  await evaluate("(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==false)t.click()})(document.querySelector('[data-with-reply]'));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='previous';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()");
  await waitDOM("document.querySelector('h1').textContent==='Origin fixture B' && document.querySelector('#reply form').elements.body.value.includes('Unsent card B draft') && document.querySelector('#reply form').elements.attachment.files[0]?.name==='saved-draft.txt' && document.querySelector('#reply form').elements.post_labels.value==='review, proof'",'SPA reply draft/labels/files were lost');
  assert.notEqual(await evaluate("document.querySelector('#reply form').elements.reply_event.value"),draftEvent,'unsent draft reused stale event');
  // File contents must stay in memory, never browser storage. Force a
  // reload only after verifying the beforeunload guard; safely reselect.
  assert.equal(await evaluate("window.dispatchEvent(new Event('beforeunload',{cancelable:true}))"),false,'file draft did not warn before reload');
  expectedReloadWarning=true;
  await send('Page.reload');
  await waitDOM("document.querySelector('#reply form')?.dataset.replyDraftMissing==='true' && document.querySelector('[data-reply-draft-status]')?.textContent.includes('saved-draft.txt') && document.querySelector('#reply form').elements.attachment.files.length===0",'lost file warning not restored');
  expectedReloadWarning=false;
  await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));document.querySelector('#reply form').requestSubmit()");
  await waitDOM("document.querySelector('[data-reply-draft-status]').textContent.includes('Select the same saved files')",'missing-file draft permitted submission');
  await evaluate(`(()=>{const t=document.querySelector('#reply textarea'),d=new DataTransfer();d.items.add(new File(['draft bytes'],'saved-draft.txt',{type:'text/plain'}));t.dispatchEvent(new ClipboardEvent('paste',{clipboardData:d,bubbles:true,cancelable:true}));})()`);
  await waitDOM("document.querySelector('#reply form').elements.attachment.files.length===1 && document.querySelector('#reply textarea').value.split('attachment:saved-draft.txt').length===2 && !document.querySelector('#reply form').dataset.replyDraftMissing",'file reselection duplicated references or remained missing');

  await evaluate("document.querySelector('#reply [data-remove-staged]').click()");
  await waitDOM("document.querySelector('#reply form').elements.attachment.files.length===0",'could not remove staged draft file');
  // A reload cannot retain File objects, but text/labels and this history
  // entry's queue origin survive. Legacy URLs normalize without losing context.
  const oldOrigin=await evaluate("history.state.wallOrigin");
  await evaluate("window.__wallReloadDocumentProbe=true");
  await send('Page.reload');
  await waitDOM("document.readyState==='complete' && window.__wallReloadDocumentProbe!==true && document.querySelector('#reply form')?.elements.body.value.includes('Unsent card B draft') && document.querySelector('#reply form').elements.post_labels.value==='review, proof' && !new URL(location.href).searchParams.has('origin') && history.state?.wallOrigin==="+JSON.stringify(oldOrigin)+" && document.querySelector('main[data-wall]').dataset.origin==="+JSON.stringify(oldOrigin),'reload lost text draft or per-entry origin');
  await evaluate("document.querySelector('#reply form').elements.body.value='Unsent card B draft';document.querySelector('#reply form').elements.body.dispatchEvent(new Event('input',{bubbles:true}))");
  // Explicit discard only; no automatic submit.
  await evaluate("(()=>{const confirm=window.confirm;window.confirm=()=>true;try{document.querySelector('[data-discard-reply-draft]').click()}finally{window.confirm=confirm}})()");
  await waitDOM("document.querySelector('#reply form').elements.body.value==='' && !document.querySelector('[data-reply-draft-status]').textContent",'explicit discard did not clear saved draft');
  assert.equal(await evaluate("document.querySelector('.thread').textContent.includes('Unsent card B draft')"),false,'draft auto-submitted');

  captured=await evaluate("history.state.wallOrigin");
  await evaluate("document.querySelector('.card-pills .state-pill').click();(()=>{const f=document.querySelector('[data-status-editor][open] form');f.elements.status.value='inbox';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));f.requestSubmit()})()");
  await waitDOM("document.querySelector('.state-pill').classList.contains('inbox')",'origin fixture movement failed');
  assert.equal(await evaluate("history.state.wallOrigin"),captured,'status mutation lost stable origin');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("document.querySelector('[aria-label=\"Originating queue\"]') && history.state.wallOrigin==="+JSON.stringify(captured),'tab lost originating context');
  await evaluate("(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==false)t.click()})(document.querySelector('[data-with-reply]'));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()");
  await waitDOM("document.querySelector('h1').textContent==='Origin fixture C'",'next did not follow original sorted query after state move');
  await evaluate("(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==false)t.click()})(document.querySelector('[data-with-reply]'));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='previous';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()");
  await waitDOM("document.querySelector('h1').textContent==='Origin fixture A'",'previous did not skip moved card');
  await evaluate("Array.from(document.querySelectorAll('[aria-label=\"Originating queue\"] a')).find(a=>a.textContent.startsWith('Back to')).click()");
  await waitDOM("location.pathname==='/' && document.querySelector('input[name=q]').value==="+JSON.stringify(originQuery)+" && !document.body.textContent.includes('Origin fixture B')",'back did not return fresh original queue');
  assert.equal(await evaluate('document.title'),'Search · Wall');
  await evaluate("(()=>{const q=document.querySelector('input[name=q]');q.value='Unexecuted search draft';q.dispatchEvent(new Event('input',{bubbles:true}));Array.from(document.querySelectorAll('.queue-card-title a[data-nav]')).find(a=>a.textContent==='Origin fixture A').click()})()");
  await waitDOM("document.querySelector('h1').textContent==='Origin fixture A'",'search draft caused discard prompt');
  await evaluate("Array.from(document.querySelectorAll('[aria-label=\"Originating queue\"] a')).find(a=>a.textContent.startsWith('Back to')).click()");
  await waitDOM("location.pathname==='/' && new URL(location.href).searchParams.get('q')==="+JSON.stringify(originQuery)+" && document.querySelector('input[name=q]').value==='Unexecuted search draft' && document.querySelector('.queue').textContent.includes('Origin fixture A')",'unexecuted search draft lost or executed');
  await evaluate("(()=>{const f=document.querySelector('form[data-search]');f.elements.q.value="+JSON.stringify(originQuery)+";f.requestSubmit()})()");
  await waitDOM("document.querySelector('input[name=q]').value==="+JSON.stringify(originQuery),'explicit search did not clear draft');
  console.log('Native origin context, status move, sorted next/previous and fresh back queue passed');



  await evaluate("Array.from(document.querySelectorAll('.queue-nav a')).find(a=>a.dataset.filterName==='Blocked').click()");
  await waitDOM("new URL(location.href).searchParams.get('q')==='=status(\"blocked\")' && !new URL(location.href).searchParams.has('view') && document.querySelector('.queue-nav [aria-current=page]').dataset.filterName==='Blocked'",'preset did not quick-fill the search formula');
  assert.equal(await evaluate('document.title'),'Blocked · Wall');
  await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('a[data-new-discussion]').click()");
  await waitDOM("document.querySelector('#global-capture-dialog:modal #global-capture-title')?.textContent==='New card' && document.activeElement.name==='body'",'global new discussion did not open focused modal');
  assert.ok(await evaluate("(()=>{const d=document.querySelector('#global-capture-dialog'),f=d.querySelector('form'),buttons=f.querySelector('.capture-actions');return d.querySelectorAll('h2').length===1&&!d.querySelector('[data-wall-frame=capture]>details')&&buttons.querySelector('button').textContent==='Create card'&&buttons.querySelector('[data-capture-cancel]')&&f.querySelector('[data-capture-reason]').hidden&&f.elements.status_reason.disabled})()"),'capture layout duplicated heading or misplaced controls');
  assert.ok(await evaluate("(()=>{const a=[...document.querySelectorAll('#global-capture-dialog .capture-actions button')].map(x=>x.getBoundingClientRect());return a.length===2&&Math.abs(a[0].top-a[1].top)<2})()"),'capture actions not aligned on wide screen');
  assert.ok(await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');return f.elements.body.required&&!f.elements.post_done&&f.querySelector('.capture-header').compareDocumentPosition(f.elements.body)&Node.DOCUMENT_POSITION_FOLLOWING})()"),'capture header/required initial comment regression');
  await evaluate(`(()=>{const f=document.querySelector('#global-capture-dialog form');const src=f.elements.labels,menu=src.closest('details');menu.open=true;const editor=src.closest('label').nextElementSibling,input=editor.querySelector('input');input.value='project:capture-proof';input.dispatchEvent(new Event('input',{bubbles:true}));editor.querySelector('.chip-entry button').click();menu.querySelector('[data-close-card-menu]').click();return true})()`);
  assert.ok(await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');return f.elements.labels.value==='project:capture-proof'&&f.querySelector('[data-capture-chips=workflow] .workflow-pill.category-0')?.textContent.includes('project:capture-proof')&&!f.elements.labels.closest('details').open})()"),'selected label not visible as header pill');
  await evaluate(`(()=>{const f=document.querySelector('#global-capture-dialog form');const src=f.elements.tags,menu=src.closest('details');menu.open=true;const editor=src.closest('label').nextElementSibling,input=editor.querySelector('input');input.value='project:temp-access';input.dispatchEvent(new Event('input',{bubbles:true}));editor.querySelector('.chip-entry button').click();menu.querySelector('[data-close-card-menu]').click();return true})()`);
  assert.ok(await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');return f.querySelector('[data-capture-chips=access] .access-pill')?.textContent.includes('project:temp-access')&&f.elements.tags.value==='project:temp-access'})()"),'access pill not represented separately');
  await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');f.querySelector('[data-capture-chips=access] [aria-label=\"Remove project:temp-access\"]').click();f.elements.tags.closest('details').querySelector('[data-close-card-menu]').click();f.querySelector('[data-capture-chips=workflow] [aria-label=\"Remove project:capture-proof\"]').click();f.elements.labels.closest('details').querySelector('[data-close-card-menu]').click();return true})()");
  assert.ok(await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');return !f.elements.tags.value&&!f.elements.labels.value})()"),'removing local chips left submitted values');

  await send('Emulation.setDeviceMetricsOverride',{width:390,height:780,deviceScaleFactor:1,mobile:false});
  assert.ok(await evaluate("(()=>{const d=document.querySelector('#global-capture-dialog'),a=[...d.querySelectorAll('.capture-actions button')].map(x=>x.getBoundingClientRect());return d.getBoundingClientRect().width<=innerWidth&&a.length===2&&Math.abs(a[0].top-a[1].top)<2})()"),'capture actions overflow or stack unnecessarily on narrow screen');
  await send('Emulation.clearDeviceMetricsOverride');
  await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');f.elements.status.closest('details').open=true;f.elements.status.value='failed';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
  assert.ok(await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');return !f.querySelector('[data-capture-reason]').hidden&&f.elements.status_reason.required&&!f.elements.status_reason.disabled})()"),'failed state did not disclose required reason');
  await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');f.elements.status.value='inbox';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));f.elements.status.closest('details').open=false;return true})()");
  assert.ok(await evaluate("document.querySelector('#global-capture-dialog form').elements.status_reason.disabled"),'normal capture submits hidden reason');

  // Reject invalid metadata on the server without replacing the local draft.
  await evaluate(`(()=>{const f=document.querySelector('#global-capture-dialog form');f.elements.body.value='Keep invalid draft';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.elements.title.value=' ';f.elements.namespace.value='missing-access-tag';f.elements.external.value='invalid';f.requestSubmit();return true})()`);
  await waitDOM("document.querySelector('#global-capture-dialog [data-capture-error]:not([hidden])')?.textContent",'invalid capture did not report a local error');
  assert.equal(await evaluate("document.querySelector('#global-capture-dialog form').elements.body.value"),'Keep invalid draft');
  await evaluate("(()=>{const f=document.querySelector('#global-capture-dialog form');f.elements.namespace.value='';f.elements.external.value='';f.elements.title.value='';return true})()");
  const standaloneURL=await evaluate("document.querySelector('a[data-new-discussion]').href");
  assert.equal(new URL(standaloneURL).pathname,'/new');
  await evaluate(`(()=>{
    const f=document.querySelector('#global-capture-dialog form');window.globalDraft=f;
    f.elements.body.value='Global capture draft';f.elements.body.setSelectionRange(2,8);f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));
    window.globalFrameCount=window.wallFragments.length;return true;
  })()`);
  const globalUnrelated=await send("Runtime.evaluate",{expression:`(async()=>{
    const target=${JSON.stringify(capturePath)},response=await fetch(target),doc=new DOMParser().parseFromString(await response.text(),'text/html');
    const revision=doc.querySelector('input[name=expected_revision]').value,csrf=doc.querySelector('input[name=csrf]').value;
    return (await fetch(target+'/update',{method:'POST',body:new URLSearchParams({csrf,expected_revision:revision,title:'Global capture unrelated update'})})).ok;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(globalUnrelated.result.value,true);
  await waitDOM("window.wallFragments.length>window.globalFrameCount",'global capture unrelated WSS frame missing');
  assert.ok(await evaluate("document.querySelector('#global-capture-dialog form')===window.globalDraft&&window.globalDraft.elements.body.value==='Global capture draft'&&window.globalDraft.elements.body.selectionStart===2&&window.globalDraft.elements.body.selectionEnd===8"),'live update removed global capture draft');
  await evaluate("window.oldConfirm=window.confirm;window.confirm=()=>true;document.querySelector('#global-capture-dialog [data-capture-cancel]').click();window.confirm=window.oldConfirm");
  await waitDOM("!document.querySelector('#global-capture-dialog') && document.activeElement.matches('a[data-new-discussion]') && document.title==='Blocked · Wall'",'capture cancel lost queue or focus');
  await evaluate("document.querySelector('a[data-new-discussion]').click()");
  await waitDOM("document.querySelector('#global-capture-dialog:modal .chip-editor')",'global capture chips missing');
  await evaluate(`(()=>{
    const f=document.querySelector('#global-capture-dialog form');
    f.elements.title.value='Global modal discussion';f.elements.body.value='Modal initial post';
    const transfer=new DataTransfer();transfer.items.add(new File(['modal capture contents'],'modal.txt',{type:'text/plain'}));
    f.elements.attachment.files=transfer.files;f.elements.attachment.dispatchEvent(new Event('change',{bubbles:true}));f.requestSubmit();return true;
  })()`);
  await waitDOM("!document.querySelector('#global-capture-dialog') && document.querySelector('h1').textContent==='Global modal discussion' && document.body.textContent.includes('Modal initial post') && document.querySelector('.markdown-body a[href^=\"/attachments/\"]')",'global modal capture initial file failed');
  await waitDOM("document.querySelector('[aria-label=\"Originating queue\"] a').textContent==='Back to Blocked'",'capture success lost origin queue');
  await evaluate("document.querySelector('[aria-label=\"Originating queue\"] a').click()");
  await waitDOM("document.title==='Blocked · Wall'",'capture return not original queue');
  await send('Page.navigate',{url:standaloneURL});
  await waitDOM("location.pathname==='/new' && document.querySelector('main form[action=\"/cards\"]') && !document.querySelector('#global-capture-dialog')",'standalone real compose link failed');
  assert.equal(await evaluate("document.querySelectorAll('main form[action=\"/cards\"]').length"),1);
  await waitDOM("document.querySelector('main form[action=\"/cards\"] .chip-editor')",'standalone capture chips missing');
  await evaluate(`(()=>{const f=document.querySelector('main form[action="/cards"]');f.elements.body.value='Keep standalone draft';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.elements.namespace.value='missing-access-tag';f.elements.external.value='invalid';f.requestSubmit();return true})()`);
  await waitDOM("document.querySelector('main [data-capture-inline-error]:not([hidden])')?.textContent",'standalone invalid capture lost local error');
  assert.equal(await evaluate("document.querySelector('main form[action=\"/cards\"]').elements.body.value"),'Keep standalone draft');
  await evaluate(`(()=>{const f=document.querySelector('main form[action="/cards"]');f.elements.namespace.value='';f.elements.external.value='';f.elements.body.value='Standalone capture once';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.requestSubmit();f.dispatchEvent(new SubmitEvent('submit',{bubbles:true,cancelable:true}));return true})()`);
  await waitDOM("location.pathname.startsWith('/cards/')&&document.querySelector('h1')?.textContent==='Standalone capture once'",'standalone valid capture failed');
  const oneCapture=await send('Runtime.evaluate',{expression:`fetch('/?q='+encodeURIComponent('Standalone capture once')).then(r=>r.text()).then(t=>[...new DOMParser().parseFromString(t,'text/html').querySelectorAll('tr[data-wall-frame^=row-] td:first-child a')].filter(a=>a.textContent==='Standalone capture once').length)`,awaitPromise:true,returnByValue:true});
  assert.equal(oneCapture.result.value,1,'repeated standalone submit created duplicate cards');
  await evaluate("document.querySelector('[aria-label=\"Originating queue\"] a').click()");
  await waitDOM("document.title==='Blocked · Wall'",'standalone compose back lost queue');
  console.log('Native global modal draft, file capture, focus and real standalone compose link passed');

  // Collection uses the same queue layout and preserves exact label context.
  const collectionFixture=await send('Runtime.evaluate',{expression:`(async()=>{
    const csrf=document.querySelector('form[action="/cards"] input[name=csrf]').value;
    for (const [title,labels] of [['Collection fixture A','project:browser-proof'],['Collection fixture B','project:browser-proof'],['Collection fixture C','project:unrelated']]){
      const r=await fetch('/cards',{method:'POST',body:new URLSearchParams({csrf,title,labels,body:'Fixture'})});if(!r.ok)return false;
    }return true;
  })()`,awaitPromise:true,returnByValue:true});
  assert.equal(collectionFixture.result.value,true);
  const collectionURL='/collections/project:browser-proof';
  const collQuery='=OrderBy(Title,asc)';
  await send('Page.navigate',{url:base+collectionURL+'?q='+encodeURIComponent(collQuery)});
  await waitDOM("document.querySelector('main[data-wall]').id.startsWith('wall-collection:') && document.body.textContent.includes('Collection fixture A') && document.body.textContent.includes('Collection fixture B') && !document.body.textContent.includes('Collection fixture C')",'collection query escaped exact label');
  await waitDOM("document.readyState==='complete' && window.wallFragments?.some(f=>f.path===location.pathname+location.search)",'collection SPA handlers not ready');
  await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('[data-new-discussion]').click()");
  await waitDOM("document.querySelector('#global-capture-dialog:modal form').elements.labels.value==='project:browser-proof'",'collection compose did not offer exact label');
  await evaluate("document.querySelector('#global-capture-dialog [data-capture-cancel]').click()");
  await waitDOM("!document.querySelector('#global-capture-dialog')",'collection compose cancel failed');
  await evaluate("Array.from(document.querySelectorAll('.queue td:first-child a')).find(a=>a.textContent==='Collection fixture A').click()");
  await waitDOM("document.querySelector('h1').textContent==='Collection fixture A' && document.querySelector('[aria-label=\"Originating queue\"]')",'collection origin missing');
  await evaluate("(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==false)t.click()})(document.querySelector('[data-with-reply]'));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()");
  await waitDOM("document.querySelector('h1').textContent==='Collection fixture B'",'collection next did not stay within exact label');
  await evaluate("Array.from(document.querySelectorAll('[aria-label=\"Originating queue\"] a')).find(a=>a.textContent.startsWith('Back to')).click()");
  await waitDOM("location.pathname==="+JSON.stringify(collectionURL)+" && document.querySelector('input[name=q]').value==="+JSON.stringify(collQuery),'collection back lost query');
  await evaluate("document.querySelector('.brand').click()");
  await waitDOM("location.pathname==="+JSON.stringify(collectionURL)+" && document.querySelector('input[name=q]').value==="+JSON.stringify(collQuery),'brand lost collection filter');
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("location.pathname==='/' && document.querySelector('.queue-nav [aria-current=page]')?.dataset.filterName==='Inbox'",'explicit root did not retain default Inbox');
  console.log('Native exact label collection, origin Next/Back and global composer passed');
  // Hold the actual deferred module until the first catalogue input has
  // been edited. The old startup discarded it: no live event listener yet.
  const withHeldNavigationModule=async action=>{
    assert.equal(heldNavigationModule,null);
    const hold={requestId:null};heldNavigationModule=hold;
    const release=async()=>{const requestId=await waitFor(()=>hold.requestId,'navigation module was not actually held');hold.requestId=null;await send('Fetch.continueRequest',{requestId})};
    await send('Network.setCacheDisabled',{cacheDisabled:true});
    await send('Fetch.enable',{patterns:[{urlPattern:'*/assets/wall.js',requestStage:'Request'}]});
    try{await action(release)}
    finally{if(hold.requestId)await release();heldNavigationModule=null;await send('Fetch.disable');await send('Network.setCacheDisabled',{cacheDisabled:false})}
  };
  await testGroupBrowser({base,send,evaluate,waitDOM,withHeldNavigationModule});


  await evaluate("document.querySelector('.account-menu').open=true");
  await waitDOM("document.querySelector('.account-menu').open && document.querySelector('.account-options a[href=\\\"/settings/agents\\\"]') && document.querySelector('.account-options form[action=\\\"/logout\\\"]')",'account menu missing controls');
  await evaluate("document.querySelector('.account-options a[href=\\\"/settings/agents\\\"]').click()");
  await waitDOM("location.pathname==='/settings/agents' && !document.querySelector('.account-menu').open && document.body.textContent.includes('Agent access')",'account navigation failed');
  await submit('/agents',{name:'Browser original',tags:'agent:browser-rename,agent:browser-secondary',permission:'read'});
  await waitDOM("document.body.textContent.includes('Browser original') && document.body.textContent.includes('agent:browser-rename')",'direct agent registration missing');
  await waitDOM("Array.from(document.querySelectorAll('tr')).some(r=>r.textContent.includes('Browser original') && r.textContent.includes('No primary selected'))",'ambiguous primary was inferred');
  const primaryPath=await evaluate("Array.from(document.querySelectorAll('tr')).find(r=>r.textContent.includes('Browser original')).querySelector('form[action$=\"/primary-tag\"]').getAttribute('action')");
  await submit(primaryPath,{primary_tag:'agent:browser-rename'});
  await waitDOM("Array.from(document.querySelectorAll('tr')).some(r=>r.textContent.includes('Browser original') && r.textContent.includes('Primary: agent:browser-rename') && r.textContent.includes('agent:browser-secondary'))",'primary selection changed grants or failed');
  console.log('Native owner primary access tag selection passed');
  const renameAgentPath=await evaluate("Array.from(document.querySelectorAll('tr')).find(r=>r.textContent.includes('Browser original')).querySelector('form[action$=\"/rename\"]').getAttribute('action')");
  await submit(renameAgentPath,{name:'Browser Renamed'});
  await waitDOM("Array.from(document.querySelectorAll('tr')).some(r=>r.textContent.includes('Browser Renamed') && r.textContent.includes('agent:browser-rename') && r.textContent.includes('Read only'))",'display-only rename changed name or grant incorrectly');
  console.log('Native owner display name rename preserved exact tags and read permission');
  await send('Page.navigate',{url:base+'/tags'});
  await submit('/tags/rename/preview',{source:'agent:browser-rename',destination:'agent:browser-renamed-tag'});
  await waitDOM("Boolean(document.querySelector('form[action=\"/tags/rename/confirm\"]')) && document.body.textContent.includes('agent:browser-renamed-tag')",'tag rename preview missing');
  await evaluate("document.querySelector('form[action=\"/tags/rename/confirm\"] input[name=\"confirm\"]').checked=true");
  await submit('/tags/rename/confirm',{});
  await waitDOM("location.pathname==='/settings/tags' && !document.querySelector('form[action=\"/tags/rename/confirm\"]') && Array.from(document.querySelectorAll('td a')).some(a=>a.textContent==='agent:browser-renamed-tag')",'tag rename confirm did not change catalogue');
  await send('Page.navigate',{url:base+'/agents'});
  await waitDOM("Array.from(document.querySelectorAll('tr')).some(r=>r.textContent.includes('Browser Renamed') && r.textContent.includes('Primary: agent:browser-renamed-tag') && r.textContent.includes('agent:browser-secondary') && r.textContent.includes('Read only'))",'tag rename changed display name or permission');
  console.log('Native whole-account tag rename preview and confirm passed');
  await testIntegrityBrowser({base,send,evaluate,waitDOM,submit});
  await send('Page.navigate',{url:base+'/settings'});
  await waitDOM("document.querySelector('h1')?.textContent==='Settings'&&document.querySelector('a[href=\"/settings/integrity\"]')",'settings site map missing audit');
  const menuCatalogue=await evaluate("[...document.querySelectorAll('.settings-menu-shortcuts a')].map(a=>[a.getAttribute('href'),a.textContent.trim()])");
  const hubCatalogue=await evaluate("[...document.querySelectorAll('main .settings-page-list a')].map(a=>[a.getAttribute('href'),a.textContent.trim()])");
  assert.deepEqual(menuCatalogue,hubCatalogue,'menu and Settings hub catalogue drift');
  assert.ok(menuCatalogue.some(([path,label])=>path==='/settings/integrity'&&label==='Integrity & diagnostics')&&['Queue filters','Group filters','Schedule shortcuts','Time zone'].every(name=>menuCatalogue.some(([,label])=>label===name)),'missing preference or canonical diagnostics entry');
  await send('Emulation.setDeviceMetricsOverride',{width:380,height:540,deviceScaleFactor:1,mobile:false});
  await evaluate("document.querySelector('.account-menu>summary').focus()");
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
  await waitDOM("document.querySelector('.account-menu').open&&document.activeElement===document.querySelector('.account-menu>summary')",'keyboard Settings menu did not open');
  assert.ok(await evaluate("(()=>{const r=document.querySelector('.account-options').getBoundingClientRect();return r.left>=0&&r.right<=document.documentElement.clientWidth+1&&r.bottom<=innerHeight+1})()"),'Settings menu outside narrow viewport');
  await evaluate("document.querySelector('.settings-menu-shortcuts a[href=\"/settings/queue\"]').focus()");
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('.account-menu').open&&document.activeElement===document.querySelector('.account-menu>summary')",'keyboard Settings menu did not close or restore focus');
  await send('Emulation.clearDeviceMetricsOverride');
  await evaluate("document.querySelector('main a[href=\"/settings/integrity\"]').click()");
  await waitDOM("location.pathname==='/settings/integrity'&&document.querySelector('[aria-label=\"Settings breadcrumb\"]')&&document.querySelector('h1')?.textContent==='Integrity & diagnostics'&&document.querySelector('[data-integrity-category=\"all\"][aria-current=page]')",'canonical integrity route or breadcrumb missing');
  await evaluate("document.querySelector('[data-integrity-category=\"database\"]').click()");
  await waitDOM("location.search.includes('category=database')&&document.querySelector('[data-integrity-category=\"database\"][aria-current=page]')&&document.body.textContent.includes('SQLite quick check')",'database integrity filter missing');
  await send('Page.navigate',{url:base+'/settings/schedules'});
  await waitDOM("location.pathname==='/settings/schedules'&&document.querySelector('[aria-label=\"Settings breadcrumb\"]')&&document.querySelector('h1')?.textContent==='Schedule integrity'",'schedule audit route or breadcrumb missing');
  await send('Page.navigate',{url:base+'/guidance'});
  await waitDOM("document.querySelector('[aria-label=\"Settings breadcrumb\"]')",'legacy guidance path inaccessible');
  await send('Page.navigate',{url:base+'/settings/guidance'});
  await waitDOM("location.pathname==='/settings/guidance'&&document.querySelector('[aria-label=\"Settings breadcrumb\"]')&&window.wallFragments?.some(f=>f.path===location.pathname+location.search)",'canonical guidance path did not subscribe to live fragments');
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("location.pathname==='/'&&document.querySelector('.queue-nav')",'site map return to queue failed');
  console.log('Native canonical settings, legacy guidance, schedule breadcrumb and live subscription passed');
  console.log('Native queue status filter context and account menu passed');
  // The preceding Group probe intentionally changed this tab's remembered
  // queue. Enter the global Queue explicitly before testing its settings.
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete' && location.pathname==='/' && document.querySelector('.queue-nav [aria-current=page]').dataset.filterName==='Inbox' && new URL(document.querySelector('.account-options a[data-queue-return-link]').href).pathname==='/'",'explicit global Queue navigation failed');
  assert.ok(await evaluate("document.querySelector('.configure-queue')?.textContent.trim()==='Queue filters'&&new URL(document.querySelector('.configure-queue').href).pathname==='/settings/queue'"),'global contextual filter settings link incorrect');
  await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('.account-options a[href=\"/settings\"]').click()");
  await waitDOM("document.readyState==='complete' && location.pathname==='/settings' && document.querySelector('a[href=\"/settings/queue\"]')",'settings navigation failed');
  await evaluate("document.querySelector('main a[href=\"/settings/queue\"]').click()");
  await waitDOM("document.readyState==='complete' && location.pathname==='/settings/queue' && document.querySelector('form.queue-shortcuts')",'dedicated queue settings missing');
  assert.ok(await evaluate("document.querySelector('[aria-label=\"Settings breadcrumb\"] a[href=\"/settings\"]')"),'queue settings breadcrumb missing');

  await evaluate(`(() => {
    const form=document.querySelectorAll('form.queue-shortcuts')[8];
    form.elements.name.value='Browser pilot filter';
    form.elements.query.value='=Tag(pilot:browser)';
    form.querySelector('button[value=save-one]').click();
  })()`).catch(error => { if (!String(error).includes('context') && !String(error).includes('target')) throw error; });
  await waitDOM("document.querySelector('legend') && document.body.textContent.includes('Browser pilot filter')",'settings save failed');
  await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('.account-options a[data-queue-return-link]').click()");
  await waitDOM("Array.from(document.querySelectorAll('.queue-nav a')).some(a=>a.dataset.filterName==='Browser pilot filter')",'saved queue button missing');
  await evaluate("Array.from(document.querySelectorAll('.queue-nav a')).find(a=>a.dataset.filterName==='Browser pilot filter').click()");
  await waitDOM("new URL(location.href).searchParams.get('q')==='=Tag(pilot:browser)' && document.body.textContent.includes('Synthetic browser discussion')",'saved queue filter failed');
  await evaluate("document.querySelector('.queue-nav a[href=\"/settings/tags\"]').click()");
  await waitDOM("location.pathname==='/settings/tags' && document.body.textContent.includes('pilot:browser') && document.body.textContent.includes('Workflow labels')",'tag catalog missing');
  console.log('Native configurable formula quick-fills, tag catalog, and Queue navigation passed');
  await testShortcutEditorBrowser({base,send,evaluate,waitDOM});

  await send('Page.navigate',{url:base+'/?view=all&labels='+encodeURIComponent('pilot:browser')});
  await waitDOM("document.querySelector('input[name=q]').value.includes('Label(\"pilot:browser\")') && document.body.textContent.includes('No cards in this view.')",'label incorrectly matched access tag');
  await send('Page.navigate',{url:base+'/?view=all&tags='+encodeURIComponent('pilot:browser AND')});
  await waitDOM("document.body.textContent.includes('Access tag expression is invalid')",'malformed query feedback missing');
  console.log('Native exact tag/label filter and malformed query feedback passed');
  await send('Page.navigate',{url:base+'/?view=all'});
  await waitDOM("document.readyState==='complete' && document.querySelector('.queue-query-picker') && document.querySelector('[data-wall-frame=queue-search] h1.sr-only')",'unified picker or accessible hidden heading missing');
  await evaluate("window.queryPickerInput=document.querySelector('input[name=q]');window.queryPickerDocument=true");
  await evaluate("document.querySelector('.queue-query-picker').open=true;document.querySelector('.queue-query-picker input[name=value]').value='pilot:browser';document.querySelector('.queue-query-picker button[value=include]').click()");
  await waitDOM("document.querySelector('input[name=q]').value.includes('tag(\"pilot:browser\")') && document.querySelector('input[name=q]')===window.queryPickerInput && window.queryPickerDocument===true",'unified picker navigated instead of editing formula');
  await evaluate("const f=document.querySelector('form[data-query-compose]');f.elements.field.value='created.before';f.elements.field.dispatchEvent(new Event('change',{bubbles:true}));f.querySelector('[data-query-day]').value='2099-12-31';f.querySelector('button[value=include]').click()");
  await waitDOM("document.querySelector('input[name=q]').value.includes('created.before') && document.querySelector('input[name=q]')===window.queryPickerInput && window.queryPickerDocument===true",'date helper did not append locally');
  for(const [field,date] of [['unread.before','2000-01-01'],['unread.after','2099-12-31']]){
    await evaluate(`(()=>{const f=document.querySelector('form[data-query-compose]');f.elements.field.value='${field}';f.elements.field.dispatchEvent(new Event('change',{bubbles:true}));f.querySelector('[data-query-day]').value='${date}';f.querySelector('button[value=exclude]').click()})()`);
    await waitDOM(`document.querySelector('input[name=q]').value.includes('${field}') && document.querySelector('input[name=q]')===window.queryPickerInput`,'Unread date helper did not append locally');
  }
  await evaluate("document.querySelector('form[data-query-compose] button:not([name])').click()");
  await waitDOM("new URL(location.href).searchParams.get('q')?.includes('tag(\"pilot:browser\")') && new URL(location.href).searchParams.get('q')?.includes('created.before') && new URL(location.href).searchParams.get('q')?.includes('unread.before') && new URL(location.href).searchParams.get('q')?.includes('unread.after') && document.body.textContent.includes('Synthetic browser discussion')",'explicit Find did not apply composed filters');
  console.log('Native unified query picker passed');
  await testQueryTrayBrowser({base,send,evaluate,waitDOM});
  // Start authorization from a different loopback origin; verify the browser
  // navigates the real consent form to the registered callback.
  let callbackURL;
  callback=createServer((req,res)=>{
    const observed=new URL(req.url,'http://localhost');
    if(observed.pathname==='/callback')callbackURL=observed;
    if(observed.pathname==='/link'){
      res.writeHead(200,{'Content-Type':'text/html'});res.end('<a id="card-link" href="'+base+path+'">Open card</a>');return;
    }
    res.writeHead(200,{'Content-Type':'text/plain'});res.end('Synthetic callback');
  });
  await new Promise(resolve=>callback.listen(0,'127.0.0.1',resolve));
  // A different site (localhost rather than 127.0.0.1) opens a real
  // top-level link. Lax sends the existing owner cookie on that GET.
  await send('Page.navigate',{url:'http://localhost:'+callback.address().port+'/link'});
  await waitDOM("Boolean(document.querySelector('#card-link'))",'cross-site link missing');
  await evaluate("document.querySelector('#card-link').click()").catch(error=>{if(!String(error).includes('context')&&!String(error).includes('target'))throw error;});
  await waitDOM("location.pathname==="+JSON.stringify(path)+" && Boolean(document.querySelector('form[action=\"/logout\"]'))",'cross-site card link lost session');
  await submit('/logout',{});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"]'))",'logout before deep link rejected');
  await send('Page.navigate',{url:base+path+'?after=0'});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"] input[name=\"next\"]'))",'deep-link login destination missing');
  await delay(1100);
  await evaluate("document.querySelector('input[name=remember]').checked=true");
  await submit('/login',{username:'initial-fixture',password});
  await waitDOM("location.pathname==="+JSON.stringify(path)+" && new URL(location.href).searchParams.get('after')==='0' && !new URL(location.href).searchParams.has('origin') && Boolean(history.state?.wallOrigin) && Boolean(document.querySelector('form[action=\"/logout\"]'))",'remembered sign-in lost the card destination');
  console.log('Native cross-site card navigation and remembered deep-link sign-in passed');
  const redirect='http://127.0.0.1:'+callback.address().port+'/callback';
  const registration=await fetch(base+'/oauth/register',{method:'POST',headers:{'Content-Type':'application/json'},body:JSON.stringify({client_name:'Synthetic browser OAuth',redirect_uris:[redirect],token_endpoint_auth_method:'none'})});
  assert.equal(registration.status,201);
  const {client_id}=await registration.json();
  const verifier='v'.repeat(43);
  const authParams=new URLSearchParams({client_id,redirect_uri:redirect,response_type:'code',code_challenge:createHash('sha256').update(verifier).digest('base64url'),code_challenge_method:'S256',resource:base+'/mcp',scope:'wall:read wall:write',state:'browser-state'});
  await submit('/logout',{});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"]'))",'OAuth preflight logout failed');
  await send('Page.navigate',{url:base+'/oauth/authorize?'+authParams});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"] input[name=\"oauth\"]'))",'OAuth login continuation missing');
  await delay(1100);
  await submit('/login',{username:'initial-fixture',password});
  await waitDOM("Boolean(document.querySelector('form[action=\"/oauth/consent\"]'))", 'OAuth consent missing');
  await evaluate(`(() => {const form=document.querySelector('form[action="/oauth/consent"]');form.querySelector('details').open=true;form.querySelector('input[name="access"][value="existing"]').checked=true;form.querySelector('input[name="tag"][value="pilot:browser"]').checked=true;form.querySelector('input[name="write"]').checked=true;form.requestSubmit(form.querySelector('button[value="authorize"]'));return true;})()`).catch(error=>{if(!String(error).includes('context')&&!String(error).includes('target'))throw error;});
  await waitFor(()=>callbackURL?.searchParams.get('code'),'native OAuth callback missing');
  assert.equal(callbackURL.searchParams.get('state'),'browser-state');
  assert.equal(callbackURL.searchParams.get('iss'),base);
  const exchange=await fetch(base+'/oauth/token',{method:'POST',body:new URLSearchParams({grant_type:'authorization_code',client_id,redirect_uri:redirect,resource:base+'/mcp',code_verifier:verifier,code:callbackURL.searchParams.get('code')})});
  assert.equal(exchange.status,200);
  const exchanged=await exchange.json();assert.equal(exchanged.scope,'wall:read wall:write');
  console.log('Native OAuth owner consent and callback passed');
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("Boolean(document.querySelector('footer')) && location.pathname==='/'",'Wall navigation after consent failed');
  await waitDOM("document.readyState==='complete' && Array.from(document.querySelectorAll('.queue-nav details a')).some(a=>a.dataset.filterName==='Agent Synthetic browser OAuth')",'owner agent queue picker missing registered writer');
  await evaluate("Array.from(document.querySelectorAll('.queue-nav details a')).find(a=>a.dataset.filterName==='Agent Synthetic browser OAuth').click()");
  await waitDOM("document.title==='Agent Synthetic browser OAuth · Wall' && /assignedto/i.test(document.querySelector('input[name=q]').value) && /actionfor/i.test(document.querySelector('input[name=q]').value)",'agent quick fill did not use stable assignment and semantic title');
  console.log('Native owner agent queue picker and semantic title passed');
  // The normal OAuth grant supplies a real agent, not an impersonated owner.
  // Append through the production MCP endpoint and owner form; WSS computes
  // both examples against the currently visible history.
  let rpcID=0;
  const mcpCall=async(name,args)=>{
    const response=await fetch(base+'/mcp',{method:'POST',headers:{Authorization:'Bearer '+exchanged.access_token,'Content-Type':'application/json',Accept:'application/json, text/event-stream','MCP-Protocol-Version':'2025-06-18'},body:JSON.stringify({jsonrpc:'2.0',id:++rpcID,method:'tools/call',params:{name,arguments:args}})});
    assert.equal(response.status,200);const result=await response.json();assert.ok(!result.error&&!result.result?.isError,JSON.stringify(result));return result.result.structuredContent;
  };
  await testCardTitleCounter({base,path,port,send,evaluate,waitDOM,waitFor,observedFrames,mcpCall});
  // Genuine OAuth-assigned work, not tag inference or owner impersonation.
  const replyAgentCard=await mcpCall('wall_upsert_card',{title:'Native reply agent queue',namespace:'pilot:browser',external_id:'native-reply-agent-queue',tags:['pilot:browser'],next_actor:'owner',initial_kind:'action',initial_post:'Owner review first'});
  const replyAgentPath='/cards/'+replyAgentCard.id;
  await send('Page.navigate',{url:base+replyAgentPath});
  await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('#reply select option[value=queue_agent]:not([disabled])')",'assigned reply fixture unavailable');
  await submit(replyAgentPath+'/posts',{body:'Owner reviewed, send back to assigned agent',reply_disposition:'queue_agent',reply_agent:replyAgentCard.assignment.agent_id,post_kind:'information'});
  await waitDOM("document.querySelector('[data-wall-frame=next-actor-display]')?.dataset.nextActor==='assigned_agent'&&document.body.textContent.includes('Owner reviewed, send back to assigned agent')",'explicit reply-and-agent handoff not persisted');
  const replyAgentThread=await mcpCall('wall_get_card',{id:replyAgentCard.id});
  assert.equal(replyAgentThread.card.next_actor,'assigned_agent');
  assert.equal(replyAgentThread.card.open_actions,1);
  const directAgentCard=await mcpCall('wall_upsert_card',{title:'Native direct agent queue',namespace:'pilot:browser',external_id:'native-direct-agent-queue',tags:['pilot:browser'],next_actor:'owner',initial_kind:'action',initial_post:'Review and continue'});
  await send('Page.navigate',{url:base+'/cards/'+directAgentCard.id});
  await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.card-actions-menu button[data-open-routing=route_agent]')",'direct handoff missing for assigned active writer');
  // Trusted pointer input is essential here: .click() inside Runtime.evaluate
  // batches listener microtasks differently from a native pointer event.
  async function clickCardControl(selector){
    const point=await evaluate(`(()=>{const el=document.querySelector(${JSON.stringify(selector)});if(!el)throw Error('Missing '+${JSON.stringify(selector)});el.scrollIntoView({block:'nearest',inline:'nearest'});const r=el.getBoundingClientRect(),x=r.x+r.width/2,y=r.y+r.height/2;if(!el.contains(document.elementFromPoint(x,y)))throw Error('Obscured '+${JSON.stringify(selector)});return {x,y}})()`);
    await send('Input.dispatchMouseEvent',{type:'mousePressed',button:'left',buttons:1,clickCount:1,...point});
    await send('Input.dispatchMouseEvent',{type:'mouseReleased',button:'left',buttons:0,clickCount:1,...point});
  }
  async function openActions(mode){
    await clickCardControl('.card-actions-menu>summary');
    await waitDOM("document.querySelector('.card-actions-menu').open",'Actions popout did not open with a pointer');
    assert.ok(await evaluate("(()=>{const pop=document.querySelector('.card-actions-menu>div'),r=pop.getBoundingClientRect(),b=[...pop.querySelectorAll(':scope > button[data-open-routing]')].map(e=>e.getBoundingClientRect());return r.left>=0&&r.right<=innerWidth+1&&b.every((v,i)=>v.left>=r.left&&v.right<=r.right&&(i===0||v.top>=b[i-1].bottom-1))})()"),'routing buttons must be separate rows within the popout');
    await clickCardControl('.card-actions-menu>div>button[data-open-routing='+mode+']');
  }
  await openActions('preference');
  await waitDOM("document.querySelector('[data-status-editor][open] .routing-preference[open] select[name=preferred_agent]')",'preference picker did not remain open');
  assert.equal((await mcpCall('wall_get_card',{id:directAgentCard.id})).card.next_actor,'owner','opening preference routed work');
  await evaluate(`(()=>{const s=document.querySelector('.routing-preference select[name=preferred_agent]');s.value=${JSON.stringify(directAgentCard.assignment.agent_id)};s.dispatchEvent(new Event('change',{bubbles:true}));return true})()`);
  await clickCardControl('.routing-preference form[data-routing-preference] button');
  await waitDOM("!document.querySelector('[data-status-editor][open]')",'preference did not save');
  assert.equal((await mcpCall('wall_get_card',{id:directAgentCard.id})).card.next_actor,'owner','saving preference routed work');
  await openActions('preference');
  assert.equal(await evaluate("document.querySelector('.routing-preference select[name=preferred_agent]').value"),directAgentCard.assignment.agent_id,'preference not persisted');
  await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Escape',code:'Escape',windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('[data-status-editor][open]')",'preference did not cancel');
  await clickCardControl('.card-actions-menu>summary');
  await clickCardControl('.card-actions-menu a[data-fork-trigger]');
  await waitDOM("document.querySelector('#fork-dialog:modal input[name=title]')",'Duplicate card does not open editable confirmation');
  assert.ok(await evaluate("(()=>{const f=document.querySelector('#fork-dialog input[name=title]');f.value='Unsubmitted duplicate preview';return !f.disabled&&!f.readOnly&&f.value==='Unsubmitted duplicate preview'})()"),'Duplicate title is not editable');
  await clickCardControl('#fork-dialog [data-fork-cancel]');
  await waitDOM("!document.querySelector('#fork-dialog:modal')",'Duplicate cancel did not close');
  assert.equal(await evaluate("location.pathname"),'/cards/'+directAgentCard.id,'Duplicate cancel navigated or created');
  // Duplicate leaves Actions open on some browser paths; dismiss it without confirming.
  await evaluate("document.querySelector('.card-actions-menu').open=false");
  await openActions('route_schedule');
  await waitDOM("document.querySelector('[data-card-schedule-editor] .wall-editor-dialog:modal [data-schedule-preview]')",'snooze modal did not open');
  await clickCardControl('[data-card-schedule-editor] .dialog-close');
  await waitDOM("!document.querySelector('[data-card-schedule-editor] .wall-editor-dialog:modal')",'snooze cancel did not close');
  assert.equal((await mcpCall('wall_get_card',{id:directAgentCard.id})).card.status,'inbox','opening/cancelling snooze changed status');
  // The distinct new header schedule-and-next command uses the same modal
  // but selects the next mode. Scroll the long command section independently.
  await clickCardControl('.card-actions-menu>summary');
  await waitDOM("document.querySelector('.card-actions-menu').open",'Actions did not reopen after cancelling ordinary snooze');
  await clickCardControl('.card-actions-menu [data-header-schedule-next]');
  await waitDOM("document.querySelector('[data-card-schedule-editor] .wall-editor-dialog:modal [data-schedule-preview]')?.elements.schedule_navigation.value==='next'",'header snooze-and-next did not open exact next-mode modal');
  await clickCardControl('[data-card-schedule-editor] .dialog-close');
  await waitDOM("!document.querySelector('[data-card-schedule-editor] .wall-editor-dialog:modal')",'snooze-and-next cancel did not close');
  assert.equal((await mcpCall('wall_get_card',{id:directAgentCard.id})).card.status,'inbox','opening/cancelling snooze-and-next changed status');

  await openActions('route_agent');
  await waitDOM("document.querySelector('[data-status-editor][open] select[name=status]')?.value==='route_agent'&&!document.querySelector('[data-route-agent-fields]').hidden",'direct handoff picker did not reveal eligible writers');
  assert.ok(await evaluate("document.querySelector('[data-wall-frame=next-actor-display]').dataset.nextActor==='owner'"),'opening send picker routed work prematurely');
  await submit(directAgentCard.id?'/cards/'+directAgentCard.id+'/update':'',{status:'route_agent',send_agent:directAgentCard.assignment.agent_id});
  await waitDOM("document.querySelector('[data-wall-frame=next-actor-display]')?.dataset.nextActor==='assigned_agent'",'direct handoff did not update route or remove redundant action');
  const directThread=await mcpCall('wall_get_card',{id:directAgentCard.id});
  assert.equal(directThread.card.next_actor,'assigned_agent');
  assert.equal(directThread.card.status,'inbox');
  assert.equal(directThread.card.open_actions,1);
  assert.equal(directThread.posts.length,1);
  await clickCardControl('.card-header [data-status-editor]>summary');
  await evaluate("(()=>{const s=document.querySelector('[data-status-editor][open] select[name=status]');s.value='route_schedule';s.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
  await waitDOM("document.querySelector('[data-card-schedule-editor] .wall-editor-dialog:modal [data-schedule-preview]')",'status selector did not open snooze modal');
  await send('Emulation.setDeviceMetricsOverride',{width:390,height:780,deviceScaleFactor:1,mobile:false});
  assert.ok(await evaluate("(()=>{const r=document.querySelector('[data-card-schedule-editor] .wall-editor-dialog:modal').getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&r.width>=330})()"),'narrow schedule modal is clipped or smaller than expected');
  await send('Emulation.clearDeviceMetricsOverride');
  await evaluate("(()=>{const f=document.querySelector('[data-card-schedule-editor] [data-schedule-preview]');const s=f.elements.due_preset;s.value=[...s.options].find(o=>o.textContent.startsWith('Tomorrow 9am')).value;s.dispatchEvent(new Event('change',{bubbles:true}));f.elements.return_actor.value='owner';return true})()");
  assert.ok(await evaluate("document.querySelector('[data-card-schedule-editor] [data-wake-picker]').textContent.includes('Australia/Melbourne')"),'expected Melbourne schedule context');
  await clickCardControl('[data-card-schedule-editor] [data-schedule-preview] button:not([type=reset])');
  await waitDOM("document.querySelector('[data-card-schedule-editor] .wall-editor-dialog:modal [data-schedule-confirm]')",'exact wake preview failed');
  assert.ok(await evaluate("document.querySelector('[data-card-schedule-editor] [data-schedule-confirm] strong').textContent.includes('09:00:00')"),'Tomorrow preset was not 9am');
  assert.equal((await mcpCall('wall_get_card',{id:directAgentCard.id})).card.status,'inbox','preview mutated schedule before confirmation');
  await clickCardControl('[data-route-schedule] [data-schedule-confirm] button');
  await waitDOM("document.querySelector('.state-pill.scheduled')",'snooze confirm did not schedule');
  const scheduled=(await mcpCall('wall_get_card',{id:directAgentCard.id})).card;
  assert.equal(scheduled.status,'scheduled','schedule not persisted');
  assert.equal(scheduled.schedule.return_actor,'owner','return queue changed');
  console.log('Native trusted pointer Actions menu: vertical rows, preference save, duplicate cancel, direct agent queue, snooze preview/confirm passed');
  await send('Page.navigate',{url:base+path});
  await waitDOM("document.querySelector('#reply form') && document.readyState==='complete'",'history folding fixture missing');
  const agentPost=async(body,kind='information')=>mcpCall('wall_append_post',{id:path.split('/').at(-1),body,kind,event_id:'history:'+body});
  const ownerPost=async(body)=>{
    const r=await send('Runtime.evaluate',{expression:`(async()=>{const f=document.querySelector('#reply form');const response=await fetch(f.action,{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,body:${JSON.stringify(body)},post_kind:'legacy'})});return response.ok})()`,awaitPromise:true,returnByValue:true});assert.equal(r.result.value,true);
  };
  const firstBoundary=await agentPost('History left boundary');
  for(const body of ['History owner one','History owner two','History owner three'])await ownerPost(body);
  const rightBoundary=await agentPost('History right boundary');
  const postsFor=names=>`[...document.querySelectorAll('[data-wall-frame=thread]>[id^=post-]')].filter(p=>${JSON.stringify(names)}.includes(p.querySelector('.post-body')?.textContent.trim()))`;
  const userBodies=['History owner one','History owner two','History owner three'];
  await waitDOM(`${postsFor(userBodies)}.length===3 && ${postsFor(userBodies)}.every(p=>p.tagName==='ARTICLE') && document.getElementById('post-${rightBoundary.id}')?.tagName==='ARTICLE'`,'newest exchange folded prematurely');
  await presentProofPosts(['History left boundary',...userBodies,'History right boundary']);
  await ownerPost('History newest reply');
  await waitDOM(`${postsFor(['History newest reply'])}[0]?.tagName==='ARTICLE'`,'latest reply missing');
  assert.ok(await evaluate(`${postsFor(userBodies)}.every(p=>p.tagName==='ARTICLE'||p.open)`),'first view unexpectedly folded historical owner comments');
  await send('Page.navigate',{url:base+path});
  await waitDOM(`${postsFor(userBodies)}.length===3 && ${postsFor(userBodies)}.every(p=>p.matches('details.history-post:not([open])')) && document.getElementById('post-${rightBoundary.id}')?.matches('details.resolved-post') && ${postsFor(['History newest reply'])}[0]?.tagName==='ARTICLE'`,'seen resolved-context history run did not fold on fresh view');
  assert.ok(await evaluate(`${postsFor(userBodies)}.every(p=>p.querySelector('summary').textContent.includes('History · User comment')&&!p.querySelector('summary').textContent.includes('Done'))`),'historical owner comments mislabeled done');
  await testHumanAuthorBrowser({base,path,send,evaluate,waitDOM,submit,post:rightBoundary});
  const ownerID=await evaluate(`${postsFor(userBodies)}[0].id`);
  await evaluate(`document.getElementById(${JSON.stringify(ownerID)}).open=true`);
  await agentPost('Unresolved action after history','action');
  await waitDOM("document.body.textContent.includes('Unresolved action after history')",'real agent action missing');
  await ownerPost('Reply is not resolution');
  await waitDOM(`${postsFor(['Reply is not resolution'])}[0]?.tagName==='ARTICLE'`, 'newest owner reply missing');
  assert.ok(await evaluate(`document.getElementById(${JSON.stringify(ownerID)}).open && ${postsFor(['Unresolved action after history'])}[0]?.tagName==='ARTICLE'`),'manual expansion lost or agent action falsely resolved');
  const anchor=Number(ownerID.slice(5));
  await send('Page.navigate',{url:base+path+'?after='+(anchor-1)+'#'+ownerID});
  await waitDOM(`document.getElementById(${JSON.stringify(ownerID)})?.matches('details.history-post[open]')`,'explicit permalink failed to expand paginated history');
  assert.ok(await evaluate("document.querySelector('[data-wall-frame=thread]') && document.getElementById("+JSON.stringify(ownerID)+")"),'deep-link lost historical post');
  console.log('Native owner history runs, real MCP agent boundaries, WSS expansion, unresolved action and paginated anchor passed');

  await testCrossTabReadPush({base,path,port,send,evaluate,waitDOM,waitFor,observedFrames,mcpCall});
  await testSameCardReplyPush({base,path,port,send,evaluate,waitDOM,waitFor,mcpCall});

  // New counts are a subset of unread, not an alias. Test actual live MCP
  // creation/first opening/later reply against the named saved pilot filter.
  const pilotQ='=Tag(pilot:browser)';
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent(pilotQ)});
  const pilotLink="document.querySelector('[data-filter-name=\"Browser pilot filter\"]')";
  const pilotCounts=()=>evaluate(`${pilotLink}.querySelector('[data-filter-count]').textContent.match(/\\d+/g).map(Number)`);
  await waitDOM(`${pilotLink}?.querySelector('[data-filter-count]') && window.wallFragments?.some(f=>f.path===location.pathname+location.search)`,'named filter count/live subscription missing');
  const baseline=await pilotCounts();
  await evaluate(`window.countFilterLink=${pilotLink};window.countFilterLink.focus();document.querySelector('.queue-nav details.queue-label').open=true`);
  const counted=await mcpCall('wall_upsert_card',{title:'Queue count new fixture',namespace:'pilot:browser',external_id:'queue-count-116',link:'https://example.test/synthetic-source',tags:['pilot:browser'],labels:['project:long-alpha-label','project:long-beta-label','project:long-gamma-label','project:long-delta-label','project:long-epsilon-label','project:long-zeta-label'],initial_post:'New work from agent',initial_kind:'information',next_actor:'owner'});
  assert.ok(counted.id);
  await mcpCall('wall_update_card_reference',{id:counted.id,expected_revision:0,event_id:'queue-count-reference-116',description:'Actual card description for queue row'});
  const row=`document.querySelector('[data-wall-frame=row-${counted.id}]')`;
  await waitDOM(`${row}?.querySelector('.unread-pill')?.textContent==='New' && !${row}.querySelector('[data-wall-frame=schedule]') && ${row}.querySelector('.queue-card-description')?.textContent==='Actual card description for queue row'`,'card description missing from queue row');
  await waitFor(async()=>JSON.stringify(await pilotCounts())===JSON.stringify(baseline.map(v=>v+1)),'new and unread count did not increase');
  assert.ok(await evaluate(`window.countFilterLink===${pilotLink} && document.activeElement===window.countFilterLink && document.querySelector('.queue-nav details.queue-label').open`),'count-only WSS replaced focused filter or closed chooser');
  assert.ok(await evaluate(`${row}.cells.length===3 && ${row}.cells[2].matches(".queue-row-actions") && ${row}.cells[0].contains(${row}.querySelector('.queue-pills')) && ${row}.cells[0].contains(${row}.querySelector('.queue-card-title')) && Array.from(document.querySelectorAll('.queue tbody tr')).some(r=>r!==${row}&&!r.querySelector('.queue-card-description'))`),'queue title/description/chips layout invalid');
  const queueCopyProof=await evaluate(`(()=>{const r=${row},source=r.querySelector('.queue-source-reference'),copy=r.querySelector('[data-copy-card-link]'),title=r.querySelector('.queue-card-title > a[data-nav]');window.rowCopyWidth=copy.getBoundingClientRect().width;window.rowCopyURL='';window.rowCopyLocation=location.href;Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async value=>window.rowCopyURL=value}});copy.click();return {source:source?.href,sourceName:source?.getAttribute('aria-label'),notNav:!source?.hasAttribute('data-nav'),target:source?.target,titlePath:new URL(title.href).pathname,icon:Boolean(copy.querySelector('svg.card-copy-icon')),copyName:copy.title}})()`);
  assert.deepEqual(queueCopyProof,{source:'https://example.test/synthetic-source',sourceName:'Open source reference',notNav:true,target:'_blank',titlePath:'/cards/'+counted.id,icon:true,copyName:'Copy canonical card URL'});
  await waitDOM(`${row}.querySelector('[data-copy-card-link]')?.dataset.copyState==='copied'`,'compact row copy feedback missing');
  assert.equal(await evaluate('window.rowCopyURL'),base+'/cards/'+counted.id);
  assert.ok(await evaluate(`location.href===window.rowCopyLocation&&${row}.querySelector('[data-copy-card-link]').getBoundingClientRect().width===window.rowCopyWidth&&window.rowCopyWidth<=36`),'copy changed layout or was not compact');
  await send('Emulation.setDeviceMetricsOverride',{width:380,height:800,deviceScaleFactor:1,mobile:false});
  await waitDOM(`${row}.querySelector('.queue-pills').getBoundingClientRect().width>0 && new Set(Array.from(${row}.querySelector('.queue-pills').children,p=>p.getBoundingClientRect().top)).size>1`,'queue chips did not wrap in compact layout');
  assert.ok(await evaluate(`(()=>{const g=${row}.querySelector('.workflow-label-group'),p=[...g.querySelectorAll('[data-wall-frame^=pill-workflow-] > summary')],r=g.getBoundingClientRect();return g.getAttribute('role')==='group'&&g.querySelector('.queue-label-editor')&&p.length===6&&new Set(p.map(e=>e.getBoundingClientRect().top)).size>1&&p.every(e=>{const b=e.getBoundingClientRect();return b.left>=r.left-1&&b.right<=r.right+1})&&!g.querySelector('.access-pill,.state-pill,.unread-pill')})()`),'queue workflow group did not wrap or contains non-label state');
  await send('Emulation.clearDeviceMetricsOverride');
  await evaluate(`${row}.querySelector('.queue-card-title a[data-nav]').click()`);
  await waitDOM("document.querySelector('h1')?.textContent==='Queue count new fixture' && !document.querySelector('.card-pills .unread-pill')",'opening counted card did not acknowledge its unread state');
  assert.ok(await evaluate("(()=>{const g=document.querySelector('.card-pills [data-wall-frame=access-group]');return g?.getAttribute('role')==='group' && g.querySelector(':scope > [data-wall-frame=access-editor] > summary')?.textContent==='Access +' && Array.from(g.querySelectorAll(':scope > button[data-sharing-trigger]')).some(s=>s.textContent==='pilot:browser') && !g.querySelector('.workflow-pill')})()"),'access grant pills not grouped independently of workflow labels');
  const copyProof=await evaluate(`(()=>{window.copiedCardURL='';Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async value=>window.copiedCardURL=value}});const button=document.querySelector('.card-heading [data-copy-card-link]');window.cardCopyWidth=button.getBoundingClientRect().width;window.copyAddress=location.href;button.click();return !new URL(location.href).searchParams.has('origin') && Boolean(history.state?.wallOrigin)})()`);
  assert.equal(copyProof,true,'copy fixture lacks private origin history');
  await waitDOM("document.querySelector('.card-heading [data-copy-card-link]')?.textContent==='Copied'",'card copy feedback missing');
  assert.equal(await evaluate('window.copiedCardURL'),base+'/cards/'+counted.id);
  assert.ok(await evaluate("location.href===window.copyAddress && document.querySelector('.card-heading [data-copy-card-link]').getBoundingClientRect().width===window.cardCopyWidth"),'copy changed address or button size');
  assert.ok(await evaluate("(()=>{const title=document.querySelector('.card-heading h1'),copy=document.querySelector('.card-heading [data-copy-card-link]'),r=title.getBoundingClientRect(),b=copy.getBoundingClientRect();return getComputedStyle(title).display==='inline'&&b.left>=r.right&&b.left-r.right<20&&b.top<r.bottom&&b.bottom>r.top})()"),'card copy icon is not at the title end');
  await evaluate("document.querySelector('.card-actions-menu>summary').click();window.copiedCardURL='';document.querySelector('.card-actions-menu [data-copy-card-link]').click()");
  await waitDOM("document.querySelector('.card-actions-menu [data-copy-card-link]')?.dataset.copyState==='copied'",'Actions menu copy feedback missing');
  assert.equal(await evaluate('window.copiedCardURL'),base+'/cards/'+counted.id);
  assert.ok(await evaluate("location.href===window.copyAddress&&document.querySelector('.card-actions-menu').open"),'menu copy navigated or closed the Actions menu');
  await evaluate("document.querySelector('.card-actions-menu>summary').click()");
  await evaluate("Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async()=>{throw Error('denied')}}});document.querySelector('.card-heading [data-copy-card-link]').click()");
  await waitDOM("document.querySelector('dialog:modal [data-card-copy-fallback]')?.selectionEnd>0",'clipboard fallback did not select canonical URL');
  assert.equal(await evaluate("document.querySelector('[data-card-copy-fallback]').value"),base+'/cards/'+counted.id);
  await evaluate("document.querySelector('dialog:modal [data-card-copy-fallback]').closest('dialog').close()");
  await waitDOM("document.activeElement.matches('.card-heading [data-copy-card-link]')",'copy fallback did not restore focus');
  await evaluate("(()=>{const t=document.querySelector('#reply textarea');t.value='Private unsent first-tab draft';t.dispatchEvent(new Event('input',{bubbles:true}));return true})()");


  await evaluate("document.querySelector('.brand').click()");
  await waitDOM("location.pathname==='/' && document.querySelector('input[name=q]')?.value==="+JSON.stringify(pilotQ),'brand forgot exact saved filter');
  await waitFor(async()=>JSON.stringify(await pilotCounts())===JSON.stringify(baseline),'opening did not decrement both counts');
  await mcpCall('wall_append_post',{id:counted.id,body:'Later reply only',kind:'information',event_id:'queue-count-later'});
  await waitFor(async()=>JSON.stringify(await pilotCounts())===JSON.stringify([baseline[0],baseline[1]+1]),'later reply was counted as a new card');
  await waitDOM(`${row}?.querySelector('.unread-pill')?.textContent==='Unread'`,'later reply unread pill missing');
  await evaluate(`${row}.querySelector('.unread-pill').parentElement.open=true;${row}.querySelector('.unread-pill').parentElement.querySelector('button').click()`);
  await waitFor(async()=>JSON.stringify(await pilotCounts())===JSON.stringify(baseline),'explicit dismissal did not update full-query counts');
  // The agent menu distinguishes adding a filter from opening that queue.
  await evaluate("document.querySelector('.queue-nav details.queue-label').open=true");
  const existingFilter=`Array.from(document.querySelectorAll(".agent-queue-options a")).find(a=>a.dataset.filterName?.endsWith(" · Filter current")&&new URL(a.href).searchParams.get("q")?.includes(${JSON.stringify(rightBoundary.actor)}))`;
  await waitDOM(`Boolean(${existingFilter})`,'stable renamed agent filter missing');
  await evaluate(`${existingFilter}.click()`);
  await waitDOM("location.pathname==='/' && /Tag\\(.*pilot:browser/i.test(document.querySelector('input[name=q]').value) && /assignedto/i.test(document.querySelector('input[name=q]').value) && !/actionfor/i.test(document.querySelector('input[name=q]').value)",'adding assignment discarded current filter or silently restricted to agent inbox');
  const firstTabReturn=await evaluate("document.querySelector('.brand').getAttribute('href')");
  // A second real tab uses direct root default and can select a different
  // filter without affecting the first tab's return link.
  const second=await fetch('http://127.0.0.1:'+port+'/json/new?'+encodeURIComponent(base+'/cards/'+counted.id),{method:'PUT'}).then(r=>r.json());
  const otherSocket=new WebSocket(second.webSocketDebuggerUrl);await new Promise((resolve,reject)=>{otherSocket.addEventListener('open',resolve,{once:true});otherSocket.addEventListener('error',reject,{once:true})});
  let otherSeq=0;const otherPending=new Map();otherSocket.addEventListener('message',event=>{const m=JSON.parse(event.data),pending=otherPending.get(m.id);if(pending){otherPending.delete(m.id);clearTimeout(pending.timer);if(m.error)pending.reject(Error(m.error.message));else pending.resolve(m.result)}});
  const otherEvaluate=expression=>new Promise((resolve,reject)=>{const id=++otherSeq;const timer=setTimeout(()=>{otherPending.delete(id);reject(Error('second tab timed out'))},10000);otherPending.set(id,{timer,reject,resolve:r=>r.exceptionDetails?reject(Error(r.exceptionDetails.text)):resolve(r.result?.value)});otherSocket.send(JSON.stringify({id,method:'Runtime.evaluate',params:{expression,returnByValue:true}}))});
  try{
    await waitFor(()=>otherEvaluate("document.readyState==='complete' && document.querySelector('h1')?.textContent==='Queue count new fixture' && document.querySelector('#reply textarea')?.value==='' && !new URL(location.href).searchParams.has('origin') && document.querySelector('[aria-label=\"Originating queue\"] a')?.textContent==='Back to Inbox'"),'direct card in new tab inherited origin or draft');
    await otherEvaluate("document.querySelector('.brand').click()");
    await waitFor(()=>otherEvaluate("document.readyState==='complete' && document.querySelector('.queue-nav [aria-current=page]')?.dataset.filterName==='Inbox'"),'second direct root did not open default Inbox');
    await otherEvaluate("document.querySelector('[data-filter-name=\"Blocked\"]').click()");
    await waitFor(()=>otherEvaluate("document.querySelector('.queue-nav [aria-current=page]')?.dataset.filterName==='Blocked' && new URL(document.querySelector('.brand').href).searchParams.get('q')?.includes('blocked')"),'second tab filter did not update its own brand');
    assert.equal(await evaluate("document.querySelector('.brand').getAttribute('href')"),firstTabReturn,'second tab overwrote first tab return context');
  }finally{otherSocket.close();await fetch('http://127.0.0.1:'+port+'/json/close/'+second.id);await send('Page.bringToFront')}
  console.log('Native full filter counts, real new vs unread, focus, compact row wrap, saved origin and independent tab navigation passed');
  const currentCounted=await mcpCall('wall_get_card',{id:counted.id});
  const blockedFixture=await mcpCall('wall_upsert_card',{title:'Queue blocked fixture',namespace:'pilot:browser',external_id:'queue-blocked-116',tags:['pilot:browser'],initial_post:'Wait for real dependency',initial_kind:'information',next_actor:'owner',event_id:'queue-blocked-116',prerequisites:{operation:'create',all:[{id:counted.id,expected_revision:currentCounted.card.revision}],on_success:{status:'inbox',next_actor:'owner'}}});
  assert.equal(blockedFixture.status,'blocked');
  await send('Page.navigate',{url:base+'/?q='+encodeURIComponent('=Status(blocked)')});
  await waitDOM(`document.querySelector('[data-wall-frame=row-${blockedFixture.id}] .blocker-summary a')?.textContent==='Queue count new fixture'`,'real scoped blocked reason not visible in list');
  await evaluate(`document.querySelector('[data-wall-frame=row-${blockedFixture.id}] .queue-card-title a[data-nav]').click()`);
  await waitDOM("document.querySelector('.card-header .blocker-summary a')?.textContent==='Queue count new fixture'",'real linked blocker absent on primary Card tab');
  assert.ok(await evaluate(`new URL(document.querySelector('.card-header .blocker-summary a').href).pathname==='/cards/${counted.id}'`),'blocker link wrong card');
  console.log('Native actual prerequisite blocker summary and canonical link passed');
  await testBulkReadBrowser({base,send,evaluate,waitDOM,mcpCall});
  await testRapidFooter({base,path,send,evaluate,waitDOM,mcpCall});
  await testQueueRowActions({base,send,evaluate,waitDOM,mcpCall});
  await testActivityLeaseBrowser({base,send,evaluate,waitDOM,mcpCall});
  await testOwnerCommentEditBrowser({base,send,evaluate,waitDOM,submit,mcpCall});



  const footer=await evaluate("document.querySelector('footer').textContent");
  await send('Page.navigate',{url:base+'/synthetic-missing-page'});
  await waitDOM("Boolean(document.querySelector('[data-wall-error]')) && document.body.textContent.includes('404')", 'native error page missing');
  assert.equal(await evaluate("document.querySelector('footer').textContent"),footer);
  console.log('Native error page and runtime footer passed');
  await testSkippedBrowser({base,send,evaluate,waitDOM,submit});
  // This scenario deliberately leaves multiple unread/attention fixtures. Run
  // it after the first-tenant global queue-count/read assertions, before auth tests.
  await testCardDispositionBrowser({base,path,send,evaluate,waitDOM,submit});
  await send('Page.navigate',{url:base+'/account'});
  await waitDOM("Boolean(document.querySelector('form[action=\"/account\"]'))",'Account form missing');
  const newPassword='synthetic-browser-replacement-password';
  await delay(1100);
  await submit('/account',{current:password,username:'fixture',password:newPassword,confirm:newPassword});
  await waitDOM("location.pathname==='/settings/account' && document.body.textContent.includes('Sign-in username: fixture')",'Credential enrollment failed');
  await submit('/logout',{});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"] input[name=\"username\"]'))",'Named login missing');
  await delay(1100);
  await submit('/login',{username:'fixture',password:newPassword});
  await waitDOM("Boolean(document.querySelector('form[action=\"/logout\"]'))",'Named login failed');
  console.log('Native credential enrollment and named login passed');
  await send('WebAuthn.enable');
  const virtual=await send('WebAuthn.addVirtualAuthenticator',{options:{protocol:'ctap2',transport:'internal',hasResidentKey:true,hasUserVerification:true,isUserVerified:true,automaticPresenceSimulation:true}});
  await send('Page.navigate',{url:base+'/account'});
  await waitDOM("document.querySelector('form[data-passkey-register]') && !document.querySelector('form[data-passkey-register]').hidden",'passkey registration UI missing');
  await delay(1100);
  await evaluate(`(() => {const f=document.querySelector('form[data-passkey-register]');f.elements.name.value='Browser fixture key';f.elements.current.value=${JSON.stringify(newPassword)};f.requestSubmit();return true;})()`);
  await waitDOM("location.pathname==='/settings/account' && document.body.textContent.includes('Browser fixture key')",'native passkey registration failed').catch(async e=>{throw Error(e.message+': '+await evaluate("document.querySelector('[data-passkey-status]')?.textContent"))});
  await submit('/logout',{});
  await waitDOM("document.querySelector('[data-passkey-login]') && !document.querySelector('[data-passkey-login]').hidden",'passkey login UI missing');
  await delay(1100);
  await evaluate("document.querySelector('[data-passkey-login]').form.elements.username.value='fixture';document.querySelector('[data-passkey-login]').click()");
  await waitDOM("location.pathname==='/' && document.body.textContent.includes('fixture') && document.querySelector('form[action=\"/logout\"]')",'native passkey login failed');
  console.log('Native WebAuthn registration and sign in passed');
  // Verify a passkey does not bypass an already enabled TOTP factor.
  await send('Page.navigate',{url:base+'/account'});
  await delay(1100);
  await submit('/account/totp/begin',{current:newPassword});
  await waitDOM("document.querySelector('form[action=\"/account/totp/activate\"]') && document.querySelector('main code')",'TOTP enrollment missing');
  const setupKey=await evaluate("document.querySelector('main code').textContent");
  function totp(secret){
    const symbols='ABCDEFGHIJKLMNOPQRSTUVWXYZ234567',bytes=[];let bits=0,acc=0;
    for(const c of secret.toUpperCase().replace(/=+$/,'')){acc=(acc<<5)|symbols.indexOf(c);bits+=5;if(bits>=8){bits-=8;bytes.push((acc>>>bits)&255)}}
    const counter=Buffer.alloc(8);counter.writeBigUInt64BE(BigInt(Math.floor(Date.now()/30000)));
    const digest=createHmac('sha1',Buffer.from(bytes)).update(counter).digest(),off=digest[digest.length-1]&15;
    return String((digest.readUInt32BE(off)&0x7fffffff)%1000000).padStart(6,'0');
  }
  await delay(1100);
  await submit('/account/totp/activate',{factor:totp(setupKey)});
  await waitDOM("document.querySelector('main h1')?.textContent==='Recovery codes'",'TOTP activation failed');
  const recovery=await evaluate("document.querySelector('main li code').textContent");
  await submit('/logout',{});
  await waitDOM("document.querySelector('[data-passkey-login]') && !document.querySelector('[data-passkey-login]').hidden",'MFA passkey login UI missing');
  assert.equal(await evaluate("Boolean(document.querySelector('input[name=factor]'))"),false,'login disclosed TOTP enrollment without first-factor proof');
  await delay(1100);
  await evaluate("document.querySelector('[data-passkey-login]').form.elements.username.value='fixture';document.querySelector('[data-passkey-login]').click()");
  await waitDOM("location.pathname==='/login' && document.querySelector('[data-passkey-status]').textContent.includes('Your passkey was verified') && document.querySelector('input[name=factor]')?.required",'passkey did not prompt for required TOTP');
  assert.equal(await evaluate("document.querySelector('[data-passkey-login]').textContent"),'Verify code');
  await delay(1100);
  await evaluate("document.querySelector('input[name=factor]').value='invalid';document.querySelector('[data-passkey-login]').click()");
  await waitDOM("location.pathname==='/login' && document.querySelector('[data-passkey-status]').textContent.includes('Code was not accepted')",'invalid factor did not preserve verified challenge');
  await delay(1100);
  await evaluate(`(() => {const b=document.querySelector('[data-passkey-login]');b.form.elements.factor.value=${JSON.stringify(recovery)};b.click();return true})()`);
  await waitDOM("location.pathname==='/' && document.body.textContent.includes('fixture') && document.querySelector('form[action=\"/logout\"]')",'TOTP recovery with passkey failed');
  console.log('Native passkey requires configured TOTP or recovery code');


  await send('Page.navigate',{url:base+'/invitations'});
  await submit('/invitations',{});
  await waitDOM("Boolean(document.querySelector('input[aria-label=\"Invitation link\"]'))",'invitation link not shown');
  const inviteLink=await evaluate("document.querySelector('input[aria-label=\"Invitation link\"]').value");
  assert.ok(/^#[a-f0-9]{64}$/.test(new URL(inviteLink).hash));
  await submit('/logout',{});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"]'))",'owner logout before invite failed');
  await send('Page.navigate',{url:inviteLink});
  await waitDOM("document.querySelector('#invite-token')?.value.length===64 && location.hash===''",'fragment token not loaded/removed');
  await delay(1100);
  const invitedPassword='synthetic-invited-password-123';
  await submit('/invite',{username:'independent-browser-user',password:invitedPassword,confirm:invitedPassword});
  await waitDOM("location.pathname==='/' && document.body.textContent.includes('independent-browser-user') && document.body.textContent.includes('No cards in this view.')",'invited account not independent');
  await send('Page.navigate',{url:base+path});
  await waitDOM("Boolean(document.querySelector('[data-wall-error]')) && document.body.textContent.includes('404')",'foreign card did not return not found');
  await send('Page.navigate',{url:base+'/agents'});
  await waitDOM("document.body.textContent.includes('MCP endpoint:')",'tenant agents page missing');
  assert.match(await evaluate("document.querySelector('main code').textContent"),/\/t\/[a-f0-9]{32}\/mcp$/);
  assert.equal(await evaluate("document.body.textContent.includes('Browser Renamed')"),false,'first tenant display name leaked');
  assert.equal(await evaluate("document.body.textContent.includes('agent:browser-renamed-tag')"),false,'first tenant access tag leaked');
  await send('Page.navigate',{url:base+'/settings/integrity'});
  await waitDOM("location.pathname==='/settings/integrity'&&document.body.textContent.includes('No findings in the checks run')",'isolated tenant integrity report did not remain clean');
  assert.equal(await evaluate("document.body.textContent.includes('Native integrity fixture card')"),false,'first tenant integrity findings leaked');

  await submit('/logout',{});
  await waitDOM("Boolean(document.querySelector('form[action=\"/login\"]'))",'invited logout failed');
  await delay(1100);
  await submit('/login',{username:'independent-browser-user',password:invitedPassword});
  await waitDOM("location.pathname==='/' && document.body.textContent.includes('independent-browser-user')",'independent login failed');
  await send('Page.navigate',{url:base+'/settings/schedule-shortcuts'});
  await waitDOM("location.pathname==='/settings/schedule-shortcuts' && document.querySelector('form[action=\"/settings/schedule-shortcuts\"]')",'independent schedule settings did not load');
  const independentShortcuts=await evaluate("Array.from(document.querySelectorAll('fieldset legend')).map(e=>e.textContent)");
  assert.ok(independentShortcuts.includes('Tomorrow 9am') && independentShortcuts.includes('Next midnight') && !independentShortcuts.includes('Native eight hours'),'invited tenant inherited another account schedule shortcuts');
  console.log('Native invitation, independent account and foreign card denial passed');
  await send('Page.navigate',{url:base+'/account'});
  await waitDOM("document.querySelector('form[data-passkey-register]') && !document.querySelector('form[data-passkey-register]').hidden",'second tenant passkey registration UI missing');
  await delay(1100);
  await evaluate(`(() => {const f=document.querySelector('form[data-passkey-register]');f.elements.name.value='Second tenant key';f.elements.current.value=${JSON.stringify(invitedPassword)};f.requestSubmit();return true;})()`);
  await waitDOM("location.pathname==='/settings/account' && document.body.textContent.includes('Second tenant key') && !document.body.textContent.includes('Browser fixture key')",'second tenant passkey registration failed or leaked first key');
  await submit('/logout',{});
  await waitDOM("document.querySelector('[data-passkey-login]') && !document.querySelector('[data-passkey-login]').hidden",'second tenant sign in missing');
  await delay(1100);
  await evaluate("document.querySelector('[data-passkey-login]').form.elements.username.value='independent-browser-user';document.querySelector('[data-passkey-login]').click()");
  await waitDOM("location.pathname==='/' && document.body.textContent.includes('independent-browser-user') && document.querySelector('form[action=\"/logout\"]')",'second tenant passkey login failed');
  await send('Page.navigate',{url:base+'/account'});
  await waitDOM("document.querySelector('form[action=\"/account/passkeys/revoke\"]')",'passkey revoke form missing');
  await delay(1100);
  await submit('/account/passkeys/revoke',{current:invitedPassword});
  await waitDOM("location.pathname==='/settings/account' && !document.body.textContent.includes('Second tenant key')",'passkey revoke failed');
  await send('WebAuthn.removeVirtualAuthenticator',{authenticatorId:virtual.authenticatorId});
  console.log('Native two-tenant passkey isolation and revocation passed');
  await testStagedAttachmentsBrowser({base,send,evaluate,waitDOM});
  await testRuleEditorBrowser({base,send,evaluate,waitDOM,submit});
  await testActionWebhookBrowser({base,send,evaluate,waitDOM,submit});
  await testMarkdownTable({base,send,evaluate,waitDOM,submit});


  await testEffectiveGuidanceCopy({base,send,evaluate,waitDOM,submit});
  await testCardLayout({base,send,evaluate,waitDOM,submit});
  await testCardEditBrowser({base,send,evaluate,waitDOM,submit});
  await testSharingBrowser({base,send,evaluate,waitDOM,submit});
  await testReplyRecoveryBrowser({base,send,evaluate,waitDOM,submit});
  await testVersionReloadBrowser({base,send,evaluate,waitDOM,submit});
} finally {
  if (socket?.readyState === WebSocket.OPEN) {
    await Promise.race([send('Browser.close').catch(() => {}), delay(1500)]);
  }
  socket?.close();
  callback?.close();
  for (const item of pending.values()) clearTimeout(item.timer);
  if(browser.exitCode===null && !launchError) {
    browser.kill();
    await Promise.race([new Promise(resolve=>browser.once('exit',resolve)),delay(3000)]);
  }
  await rm(profile,{recursive:true,force:true,maxRetries:10,retryDelay:100});
}

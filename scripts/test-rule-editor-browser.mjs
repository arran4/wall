import assert from 'node:assert/strict';

export async function testRuleEditorBrowser({base,send,evaluate,waitDOM,submit}) {
 const create=async(title,status,labels='')=>{
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete' && document.querySelector('form[action=\\\"/cards\\\"] .chip-editor')",'rule fixture capture missing');
  await evaluate("document.querySelector('form[action=\\\"/cards\\\"]').closest('details').open=true");
  await submit('/cards',{title,body:'Synthetic rule fixture',post_kind:'information',status,status_reason:status==='blocked'||status==='hold'?'Synthetic waiting reason':'',labels});
  await waitDOM(`location.pathname.startsWith('/cards/') && document.querySelector('h1')?.textContent===${JSON.stringify(title)}`,'rule fixture card missing');
  return evaluate('location.pathname');
 };
 const openRules=async(path)=>{
  await send('Page.navigate',{url:base+path+'?tab=rules'});
  await waitDOM("document.readyState==='complete' && document.querySelector('[data-wall-frame=rules]')",'rules tab missing');
 };
 const openNew=async()=>{
  await evaluate("[...document.querySelectorAll('[data-wall-frame=rules] details[data-dialog-editor]>summary')].find(s=>s.textContent==='Add linked card action').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal form[data-rule-editor]')",'rule dialog missing');
 };
 const modal="document.querySelector('.wall-editor-dialog form[data-rule-editor]')";
 const choose=async(q,title)=>{
  await evaluate(`(()=>{const f=${modal};f.elements.other.value=${JSON.stringify(q)};f.elements.other.dispatchEvent(new Event('input',{bubbles:true}));return true})()`);
  await waitDOM(`[...document.querySelectorAll('[data-rule-card-results] button')].some(b=>b.textContent.includes(${JSON.stringify(title)}))`,'card search no match');
  await evaluate(`(()=>{const f=${modal};f.elements.other.focus();f.elements.other.dispatchEvent(new KeyboardEvent('keydown',{key:'ArrowDown',bubbles:true,cancelable:true}));f.elements.other.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',bubbles:true,cancelable:true}));return true})()`);
 };
 const preset=async(title)=>{
  await evaluate(`(()=>{const s=document.querySelector('.wall-editor-dialog [data-rule-preset]');s.value=[...s.options].find(o=>o.textContent===${JSON.stringify(title)}).value;s.dispatchEvent(new Event('change',{bubbles:true}));return true})()`);
  await waitDOM(`document.querySelector('.wall-editor-dialog [data-rule-preview]').textContent.includes(${JSON.stringify(title)})`,'preset parser preview missing');
 };
 const raw=async(value)=>evaluate(`(()=>{const f=${modal};f.querySelector("[data-rule-tab=advanced]").click();f.elements.rule_text.value=${JSON.stringify(value)};f.elements.rule_text.dispatchEvent(new Event('input',{bubbles:true}));return true})()`);
 const save=async()=>evaluate(modal+'.requestSubmit()');
 const status=async(path,to)=>{
  await send('Page.navigate',{url:base+path});
  await waitDOM("document.readyState==='complete' && document.querySelector('.card-pills .state-pill')",'rule source card missing');
  await evaluate("document.querySelector('.card-pills .state-pill').click()");
  await waitDOM("document.querySelector('[data-status-editor][open] select[name=status]')&&!document.querySelector('.wall-editor-dialog:modal')",'source anchored disposition missing');
  await evaluate(`(()=>{const f=document.querySelector('[data-status-editor][open] form');f.elements.status.value=${JSON.stringify(to)};f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));if(!f.elements.status_reason.disabled)f.elements.status_reason.value='Synthetic rule test';f.requestSubmit();return true})()`);
  await waitDOM(`document.querySelector('.card-pills .state-pill').classList.contains(${JSON.stringify(to)}) && !document.querySelector('[data-status-editor][open]')`,'source disposition did not save');
 };
 const target=await create('Rule fixture closed target','blocked');
 const source=await create('Rule fixture source','inbox','review');
 await openRules(source);
 await openNew();await choose('Rule fixture closed target','Rule fixture closed target');
 assert.equal(await evaluate(modal+'.elements.other.value'),target.slice(7));
 await preset('Unblock on closure → owner inbox');
 assert.match(await evaluate(modal+'.elements.rule_text.value'),/AppliedCount\(\) >= 1/);
 assert.equal(await evaluate("getComputedStyle(document.querySelector('.wall-editor-dialog [data-rule-count-field]')).display"),'none');
 await evaluate("(()=>{const s=document.querySelector('.wall-editor-dialog [data-rule-invalidation]');s.value='count';s.dispatchEvent(new Event('change',{bubbles:true}));const n=document.querySelector('.wall-editor-dialog [data-rule-applied-count]');n.value='3';n.dispatchEvent(new Event('input',{bubbles:true}));return true})()");
 await waitDOM("document.querySelector('.wall-editor-dialog [data-rule-preview]').textContent.includes('After 3 successful applications')",'count expiry preview missing');
 assert.match(await evaluate(modal+'.elements.rule_text.value'),/AppliedCount\(\) >= 3/);
 assert.notEqual(await evaluate("getComputedStyle(document.querySelector('.wall-editor-dialog [data-rule-count-field]')).display"),'none');
 await evaluate("(()=>{const s=document.querySelector('.wall-editor-dialog [data-rule-invalidation]');s.value='';s.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
 await preset('Unblock on closure → owner inbox');
 assert.doesNotMatch(await evaluate(modal+'.elements.rule_text.value'),/invalidate/);
 await evaluate("(()=>{const s=document.querySelector('.wall-editor-dialog [data-rule-invalidation]');s.value='AfterApplied()';s.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
 assert.ok(await evaluate("document.querySelector('[data-rule-tab=template]').getAttribute('aria-selected')==='true'&&document.querySelector('[data-rule-panel=advanced]').hidden&&!document.querySelector('[data-rule-source]')"),'template-first view still exposed narrow raw fields');
 await evaluate("(()=>{const p=document.querySelector('[data-rule-preset]');p.value=[...p.options].find(o=>o.value.startsWith('incoming:')&&o.textContent==='Promote on failure → assigned agent').value;p.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
 assert.ok(await evaluate(modal+".elements.direction.value==='incoming'&&document.querySelector('[data-rule-flow]').textContent.startsWith('Rule fixture closed target')&&!document.querySelector('[data-rule-agent-required]').hidden"),'incoming failure template did not show actual direction or assignment requirement');
 await preset('Unblock on closure → owner inbox');
 await evaluate("document.querySelector('.wall-editor-dialog .dialog-close').click()");
 await waitDOM("!document.querySelector('.wall-editor-dialog') && document.activeElement.textContent==='Add linked card action'",'Cancel focus not restored');
 assert.equal(await evaluate("document.querySelectorAll('[data-wall-frame=rules] tr[id^=rule-]').length"),0);
 await openNew();await choose('=AND(Status(blocked) Text("Rule fixture closed target"))','Rule fixture closed target');
 const invalid='if\n - Source: Status(done)\n - Target: OR(Status(blocked) Status(Scheduled))\nthen\n - Target.SetStatus("inbox")\n - Target.SetNextActor("assigned_agent")';
 await raw(invalid);await evaluate("window.ruleDocumentProbe=true");await save();
 await waitDOM("document.querySelector('.wall-editor-dialog [data-rule-error]')?.textContent.includes('line 3') && document.querySelector('.wall-editor-dialog textarea[name=rule_text]').getAttribute('aria-invalid')==='true'&&document.querySelector('[data-rule-tab=advanced]').getAttribute('aria-selected')==='true'",'inline parser 400 not shown at exact Advanced DSL line');
 assert.equal(await evaluate(modal+'.elements.rule_text.value'),invalid);
 assert.equal(await evaluate(modal+'.elements.other.value'),target.slice(7));
 assert.equal(await evaluate("window.ruleDocumentProbe && document.querySelector('.wall-editor-dialog:modal')!==null"),true);
 await preset('Unblock on closure → owner inbox');
 const submittedRule=await evaluate(modal+'.elements.rule_text.value'),submissionEvent=await evaluate(modal+'.elements.rule_event.value');
 assert.match(submissionEvent,/^[a-f0-9]{32}$/);
 // Let the real authenticated POST commit, then drop only its receipt.
 // No synthetic success is returned. Preview requests remain unaffected.
 await evaluate(`(()=>{const actual=window.fetch;window.fetch=async function(url,opts){const r=await actual.call(this,url,opts);if(opts?.method==='POST'&&new URL(String(url),location.href).pathname===location.pathname+'/relations'){window.fetch=actual;if(r.status!==204)throw Error('synthetic receipt fixture expected real 204');window.ruleLostID=r.headers.get('X-Wall-Rule-ID');window.ruleLostEvent=r.headers.get('X-Wall-Rule-Event');throw new TypeError('connection lost after commit')}return r};return true})()`);
 await save();
 await waitDOM("window.ruleLostID && document.querySelector('.wall-editor-dialog [data-rule-error]')?.textContent.includes('Retry the unchanged submission')",'ambiguous create did not retain its editor');
 assert.equal(await evaluate('window.ruleLostEvent'),submissionEvent);
 assert.equal(await evaluate(modal+'.elements.rule_event.value'),submissionEvent);
 assert.equal(await evaluate(modal+'.elements.rule_text.value'),submittedRule);
 const changedRule=submittedRule.replace(/Status\((?:"done"|done)\)/,'Status("failed")');
 assert.notEqual(changedRule,submittedRule,'changed-replay fixture must actually change the rule');
 await raw(changedRule);await save();
 await waitDOM("document.querySelector('.wall-editor-dialog [data-rule-error]')?.textContent.includes('action conflicts')",'changed replay did not fail closed');
 assert.equal(await evaluate(modal+'.elements.rule_event.value'),submissionEvent);
 assert.equal(await evaluate(modal+'.elements.rule_text.value'),changedRule);
 await raw(submittedRule);await save();
 await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('[data-wall-frame=rules] tbody tr[id^=rule-] strong')?.textContent==='Unblock on closure → owner inbox'",'rule save receipt not rendered');
 assert.equal(await evaluate("document.querySelectorAll('[data-wall-frame=rules] tbody tr[id^=rule-]').length"),1,'retry created duplicate rule');
 // Exercise the actual rules-table CSS with deliberately asymmetric content.
 // Unlike the global 48% first-column rule, the browser must be free to
 // give the longer target column substantially more room than the source.
 const layout=await evaluate(`(()=>{const original=document.querySelector('[data-wall-frame=rules]>table'),probe=original.cloneNode(false);
  probe.append(original.tHead.cloneNode(true));const row=probe.createTBody().insertRow();
  for(const value of ['A','A target with considerably more descriptive content '.repeat(12),'Move','Enabled'])row.insertCell().textContent=value;
  original.after(probe);try{return {layout:getComputedStyle(probe).tableLayout,source:row.cells[0].getBoundingClientRect().width,target:row.cells[1].getBoundingClientRect().width,align:getComputedStyle(row.cells[0]).verticalAlign}}finally{probe.remove()}})()`);
 assert.equal(layout.layout,'auto','linked action table must use automatic layout');
 assert.ok(layout.target>layout.source*1.25,'linked action table is still forcing the first column width');
 assert.equal(layout.align,'top','linked action cells should align naturally at the top');
 assert.equal(await evaluate("document.querySelector('[data-wall-frame=rules] tbody tr[id^=rule-]').id"),'rule-'+await evaluate('window.ruleLostID'));
 assert.notEqual(await evaluate("document.querySelector('[data-wall-frame=rules] form input[name=rule_event]').value"),submissionEvent,'confirmed commit did not rotate its submission token');
 assert.equal(await evaluate('window.ruleDocumentProbe'),true,'rule save navigated full document');
 await evaluate("[...document.querySelectorAll('[data-wall-frame=rules] summary')].find(s=>s.textContent==='Edit rule').click()");
 await waitDOM("document.querySelector('.wall-editor-dialog form[data-rule-editor]')",'rule edit dialog missing');
 const custom='if\n - Source: (Status(done) OR Status(failed)) AND Label("review")\n - Target: Status(blocked) AND NOT Label("hold")\nthen\n - Target.SetStatus(inbox)\n - Target.SetNextActor(owner)';
 await raw(custom);
 await evaluate("document.querySelector('[data-rule-tab=template]').click();document.querySelector('[data-rule-tab=advanced]').click()");
 assert.equal(await evaluate(modal+'.elements.rule_text.value'),custom,'switching tabs overwrote custom DSL');
 await waitDOM("document.querySelector('.wall-editor-dialog [data-rule-preview]').textContent.includes('Custom rule')",'nested two-sided expression preview missing');
 await save();
 await waitDOM("!document.querySelector('.wall-editor-dialog') && [...document.querySelectorAll('[data-wall-frame=rules] tr[id^=rule-] strong')].some(e=>e.textContent==='Custom rule')",'replacement did not render');
 await evaluate("[...document.querySelectorAll('.card-tabs a')].find(a=>a.textContent.includes('Relationships')).click()");
 await waitDOM("document.querySelector('[data-wall-frame=relationships]')?.textContent.includes('Custom rule')",'derived relationship summary missing');
 await evaluate("[...document.querySelectorAll('.rule-exact summary')].find(s=>s.textContent.includes('Custom rule')).click()");
 assert.match(await evaluate("[...document.querySelectorAll('.rule-exact[open] pre')].map(e=>e.textContent).join(' ')"),/Status\(blocked\) AND NOT Label\("hold"\)/);
 await status(source,'done');
 await send('Page.navigate',{url:base+target});
 await waitDOM("document.querySelector('.card-pills .state-pill.inbox')",'nested closure did not promote target');
 const failureTarget=await create('Rule fixture failure target','blocked');
 const failureSource=await create('Rule fixture failure source','inbox');
 await openRules(failureSource);await openNew();await choose('Rule fixture failure target','Rule fixture failure target');await preset('Promote on failure → owner inbox');
 await evaluate("(()=>{const s=document.querySelector('.wall-editor-dialog [data-rule-invalidation]');s.value='Target.NoLongerMatches()';s.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
 await waitDOM("document.querySelector('.wall-editor-dialog [data-rule-preview]').textContent.includes('Target condition no longer met')",'invalidation preview missing');
 assert.match(await evaluate(modal+'.elements.rule_text.value'),/invalidate\n - Target.NoLongerMatches\(\)/);
 await save();
 await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('[data-wall-frame=rules] tbody tr[id^=rule-] strong')?.textContent.includes('Promote on failure')",'failure rule not rendered');
 await status(failureSource,'failed');
 await send('Page.navigate',{url:base+failureTarget});
 await waitDOM("document.querySelector('.card-pills .state-pill.inbox')",'failure did not promote target');
 await openRules(failureTarget);await waitDOM("document.querySelector('[data-wall-frame=rules] tbody tr[id^=rule-]')?.textContent.includes('Expired')&&document.querySelector('[data-wall-frame=rules] tbody tr[id^=rule-]')?.textContent.includes('Last: applied')&&document.querySelector('[data-wall-frame=rules] tbody tr[id^=rule-]')?.textContent.includes('Applied: 1')",'applied rule history/invalidation missing');
 console.log('Native scoped card search, Cancel, inline invalid rule, preset, nested replacement, closure and failure promotions passed');
}

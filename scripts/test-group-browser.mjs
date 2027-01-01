// Exercise distinct quick-filter preferences and nested, overlapping group
// membership on the real browser, retaining queue origin and WSS updates.
import assert from 'node:assert/strict';

export async function testGroupBrowser({base,send,evaluate,waitDOM,withHeldNavigationModule}) {
  await waitDOM("location.pathname==='/' && document.querySelector('form[action=\"/cards\"]')",'Group fixture capture missing');
  const asyncEval=async expression=>{const r=await send("Runtime.evaluate",{expression,returnByValue:true,awaitPromise:true});if(r.exceptionDetails)throw Error(r.exceptionDetails.exception?.description||r.exceptionDetails.text);return r.result.value};
  const fixture=await asyncEval(`(async()=>{
    const csrf=document.querySelector('form[action="/cards"] input[name=csrf]').value;
    const post=async(path,fields)=>{const r=await fetch(path,{method:'POST',body:new URLSearchParams({csrf,...fields})});if(!r.ok)throw Error(path+' '+r.status);return new URL(r.url).pathname};
    for(const [title,labels] of [
      ['Saved group A','project:native-group, workstream:native-supplier, workflow:native-ready'],
      ['Saved group A outsider','workflow:native-ready'],
      ['Saved group B','workstream:native-supplier, workflow:native-ready'],
      ['Saved group C not ready','project:native-group']])
      await post('/cards',{title,labels,body:'Group fixture'});
    const mk=(name,query)=>post('/groups',{revision:'0',name,query});
    const root=await mk('Native saved group','=Label("project:native-group") OrderBy(title,asc)');
    const child=await mk('Native supplier','=Label("workstream:native-supplier")');
    const overlap=await mk('Native overlap','=AND(Label("project:native-group") Label("workstream:native-supplier"))');
    const ready=await mk('Native ready','=Label("workflow:native-ready")');
    const edge=async(parent,child,mode)=>post(parent+'/edges',{child:child.split('/').pop(),mode});
    await edge(root,child,'union');await edge(child,overlap,'union');await edge(root,ready,'intersection');
    await post('/settings/groups',{operation:'save',count:'3','0-name':'Group all members','0-position':'1','0-search':'','1-name':'Group open only','1-position':'2','1-search':'=Status(inbox)','2-name':'Group zero','2-position':'3','2-search':'=Status(failed)'});
    return root;
  })()`);
  assert.match(fixture,/^\/groups\/[a-f0-9]{32}$/);
  // Both catalogue search controls reuse the live fragments and preserve
  // the form and current scope while narrowing their respective results.
  await withHeldNavigationModule(async release=>{
    await send('Page.navigate',{url:base+'/groups'});
    await waitDOM("location.pathname==='/groups' && document.querySelector('[data-wall-frame=catalog-search]') && document.querySelector('[data-wall-frame=saved-group-results]').textContent.includes('Native supplier')",'group catalogue initial results missing',{beforeReady:true});
    assert.equal(await evaluate("document.readyState!=='complete' && !window.wallSocket"),true,'cold catalogue test did not precede module startup');
    await evaluate("window.catalogInput=document.querySelector('input[name=q]');catalogInput.focus();catalogInput.value='Native supplier';catalogInput.setSelectionRange(1,5);catalogInput.dispatchEvent(new Event('input',{bubbles:true}))");
    await release();
  });
  await waitDOM("new URL(location.href).searchParams.get('q')==='Native supplier' && document.querySelector('[data-wall-frame=saved-group-results]').textContent.includes('Native supplier') && !document.querySelector('[data-wall-frame=saved-group-results]').textContent.includes('Native ready')",'group catalogue did not search as typed');
  assert.ok(await evaluate("catalogInput===document.querySelector('input[name=q]')&&document.activeElement===catalogInput&&catalogInput.selectionStart===1&&catalogInput.selectionEnd===5"),'group catalogue lost input identity/caret');
  await evaluate("const f=catalogInput.form;catalogInput.value='';f.elements.prefix.value='workflow:';f.elements.prefix.dispatchEvent(new Event('input',{bubbles:true}))");
  await waitDOM("new URL(location.href).searchParams.get('prefix')==='workflow:' && document.querySelector('[data-wall-frame=label-group-results]').textContent.includes('workflow:native-ready') && !document.querySelector('[data-wall-frame=label-group-results]').textContent.includes('project:native-group')",'group prefix was ignored');
  await send('Page.navigate',{url:base+'/projects'});
  await waitDOM("location.pathname==='/projects' && document.readyState==='complete' && window.wallFragments?.some(f=>f.path===location.pathname+location.search) && document.querySelector('[data-wall-frame=project-results]')?.textContent.includes('project:native-group')",'project catalogue fixture missing');
  await evaluate("window.projectInput=document.querySelector('input[name=q]');projectInput.value='native-group';projectInput.dispatchEvent(new Event('input',{bubbles:true}))");
  await waitDOM("new URL(location.href).searchParams.get('q')==='native-group'&&document.querySelector('[data-wall-frame=project-results]').textContent.includes('project:native-group')",'project live search failed');
  assert.ok(await evaluate("projectInput===document.querySelector('input[name=q]')"),'project search input was replaced');
  // Independent filters appear on both kinds of group, not the global queue.
  await send('Page.navigate',{url:base+'/collections/project:native-group'});
  await waitDOM("location.pathname.startsWith('/collections/') && document.readyState==='complete' && window.wallFragments?.some(f=>f.path===location.pathname+location.search) && document.querySelector('[data-filter-name=\"Group open only\"]') && !document.querySelector('[data-filter-name=\"Inbox\"]')",'label-group filters missing');
  await evaluate("window.collectionInput=document.querySelector('input[name=q]');collectionInput.value='Saved group C';collectionInput.dispatchEvent(new Event('input',{bubbles:true}))");
  await waitDOM("document.querySelector('.queue')?.textContent.includes('Saved group C not ready') && !document.querySelector('.queue').textContent.includes('Saved group A')",'collection live search leaked label membership');
  assert.ok(await evaluate("collectionInput===document.querySelector('input[name=q]')"),'collection search replaced input');
  await send('Page.navigate',{url:base+fixture});
  const groupPath=JSON.stringify(fixture);
  await waitDOM("location.pathname==="+groupPath+" && document.readyState==='complete' && window.wallFragments?.some(f=>f.path===location.pathname+location.search) && document.querySelector('[data-filter-name=\"Group open only\"]')",'saved-group queue missing');
  assert.ok(await evaluate("document.querySelector('.configure-queue')?.textContent.trim()==='Group filters'&&new URL(document.querySelector('.configure-queue').href).pathname==='/settings/groups'&&new URL(document.querySelector('.configure-queue').href).searchParams.get('group')===location.pathname"),'group contextual filter settings link lost group');
  const rows="Array.from(document.querySelectorAll('.queue-card-title > a[data-nav]')).map(a=>a.textContent)";
  assert.deepEqual(await evaluate(rows),['Saved group A','Saved group B']);
  await evaluate("window.scopedSearch=document.querySelector('input[name=q]');scopedSearch.value='Saved group B';scopedSearch.dispatchEvent(new Event('input',{bubbles:true}))");
  await waitDOM("new URL(location.href).searchParams.get('q')==='Saved group B'&&document.querySelector('.queue').textContent.includes('Saved group B')&&!Array.from(document.querySelectorAll('.queue-card-title > a[data-nav]')).some(a=>a.textContent==='Saved group A')",'saved group live search failed');
  assert.ok(await evaluate("scopedSearch===document.querySelector('input[name=q]')"),'saved group live search replaced input');
  await evaluate("document.querySelector('[data-filter-name=\"Group open only\"]').click()");
  await waitDOM("location.pathname==="+groupPath+" && document.querySelector('[data-filter-name=\"Group open only\"][aria-current=page]')",'group quick filter navigated away');
  assert.deepEqual(await evaluate(rows),['Saved group A','Saved group B']);
  await evaluate("document.querySelector('[data-filter-name=\"Group zero\"]').click()");
  await waitDOM("location.pathname==="+groupPath+" && document.querySelector('[data-wall-frame=queue-empty]')",'zero group leaked membership');
  assert.equal(await evaluate("document.querySelector('[data-filter-name=\"Group zero\"] [data-filter-count]').textContent"),'(0/0)');
  await evaluate("document.querySelector('[data-filter-name=\"Group open only\"]').click()");
  await waitDOM("document.querySelector('[data-filter-name=\"Group open only\"][aria-current=page]') && document.querySelector('.queue-card-title a[data-nav]')",'return to group filter missing');
  const search=await evaluate("document.querySelector('input[name=q]').value");
  // Copy is a canonical URL, not the scoped navigation token; opening and
  // moving through the ordered group retain the actual route and search.
  await evaluate(`(()=>{window.groupCopied='';Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async value=>window.groupCopied=value}});document.querySelector('.queue [data-copy-card-link]').click()})()`);
  await waitDOM("document.querySelector('.queue [data-copy-card-link]')?.textContent==='Copied'",'group canonical copy failed');
  assert.match(await evaluate("window.groupCopied"),/^https?:\/\/[^/]+\/cards\/[a-f0-9]{32}$/);
  await evaluate("document.querySelector('.queue-card-title a[data-nav]').click()");
  await waitDOM("document.querySelector('h1').textContent==='Saved group A' && document.querySelector('[aria-label=\"Originating queue\"]')",'saved-group card origin missing');
  await evaluate("(()=>{const f=document.querySelector('#reply form');((t)=>{if(t.checked!==false)t.click()})(document.querySelector('[data-with-reply]'));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));document.querySelector('[data-options-submit]').click()})()");
  await waitDOM("document.querySelector('h1').textContent==='Saved group B'",'group next included outsider');
  await evaluate("Array.from(document.querySelectorAll('[aria-label=\"Originating queue\"] a')).find(a=>a.textContent.startsWith('Back to')).click()");
  await waitDOM("location.pathname==="+groupPath+" && document.querySelector('input[name=q]').value==="+JSON.stringify(search),'group back lost filter');
  // A change on a member updates the same group's subscribed queue; no GET.
  await waitDOM("window.wallFragments?.some(f=>f.path===location.pathname+location.search)",'group WSS not subscribed');
  await evaluate(`(()=>{window.groupRow=document.querySelector('.queue tbody tr');window.groupFragmentCount=window.wallFragments.length})()`);
  const update=await asyncEval(`(async()=>{const csrf=document.querySelector('input[name=csrf]').value;const r=await fetch('/cards',{method:'POST',body:new URLSearchParams({csrf,title:'Saved group D',labels:'project:native-group, workflow:native-ready',body:'new group member'})});return r.ok})()`);
  assert.equal(update,true);
  await waitDOM("document.body.textContent.includes('Saved group D') && window.wallFragments.length>window.groupFragmentCount",'group WSS membership update missing');
  assert.ok(await evaluate("window.groupRow===document.querySelector('.queue tbody tr')"),'group WSS replaced untouched row');
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.querySelector('[data-filter-name=\"Inbox\"]') && !document.querySelector('[data-filter-name=\"Group open only\"]')",'group settings leaked into global queue');
  console.log('Native independent Group filters, nested membership, zero counts, canonical copy, scoped origin and WSS passed');
}

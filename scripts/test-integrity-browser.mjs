import assert from 'node:assert/strict';

export async function testIntegrityBrowser({base,send,evaluate,waitDOM,submit}){
  // Real owner capture + revoked grant, not an artificial HTML-only row.
  await send('Page.navigate',{url:base+'/settings/agents'});
  await submit('/agents',{name:'Native integrity fixture writer',tags:'agent:integrity-fixture',permission:'write'});
  await waitDOM("Array.from(document.querySelectorAll('tr')).some(r=>r.textContent.includes('Native integrity fixture writer')&&r.textContent.includes('Active'))",'integrity fixture agent missing');
  const revokePath=await evaluate("Array.from(document.querySelectorAll('tr')).find(r=>r.textContent.includes('Native integrity fixture writer')).querySelector('form[action$=\"/revoke\"]').action");
  const agentID=new URL(revokePath).pathname.split('/')[2];
  await send('Page.navigate',{url:base+'/new'});
  await waitDOM("document.querySelector('form[action=\"/cards\"] select[name=assignment] option[data-agent-name=\"Native integrity fixture writer\"]')",'integrity capture assignment option missing');
  const assignment=await evaluate("document.querySelector('form[action=\"/cards\"] select[name=assignment] option[data-agent-name=\"Native integrity fixture writer\"]').value");
  await submit('/cards',{title:'Native integrity fixture card',body:'Synthetic fixture body not in diagnostics',status:'planned',assignment,post_kind:'information'});
  await waitDOM("location.pathname.startsWith('/cards/')&&document.querySelector('h1')?.textContent==='Native integrity fixture card'",'integrity fixture capture failed');
  const cardPath=await evaluate("location.pathname");
  await send('Page.navigate',{url:base+'/settings/agents'});
  await submit(new URL(revokePath).pathname,{});
  await waitDOM("Array.from(document.querySelectorAll('tr')).some(r=>r.textContent.includes('Native integrity fixture writer')&&r.textContent.includes('Revoked'))",'integrity fixture revoke failed');
  await send('Page.navigate',{url:base+'/settings/integrity?category=assignments'});
  const row='Array.from(document.querySelectorAll(".timer-audit tbody tr")).find(el=>el.querySelector("a")?.getAttribute("href")==='+JSON.stringify(cardPath)+')';
  await waitDOM(`(${row})?.textContent.includes('Assigned agent is revoked')`,'integrity revoked assignment missing');
  const expectedRow=await evaluate(`(${row}).querySelector('[data-post-text]').textContent`);
  assert.ok(expectedRow.includes(agentID)&&expectedRow.includes('Native integrity fixture card')&&expectedRow.includes(cardPath));
  assert.ok(!expectedRow.includes('Synthetic fixture body not in diagnostics'));
  await evaluate(`(()=>{window.integrityCopied=null;Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async v=>{window.integrityCopied=v}}});(${row}).querySelector('[data-post-copy]').click();return true})()`);
  await waitDOM("window.integrityCopied!==null",'integrity row copy failed');
  assert.equal(await evaluate('window.integrityCopied'),expectedRow);
  const report=await evaluate("document.querySelector('section.audit-copy [data-post-text]').textContent");
  await evaluate("window.integrityCopied=null;document.querySelector('section.audit-copy [data-post-copy]').click()");
  await waitDOM("window.integrityCopied!==null",'integrity copy all failed');
  assert.equal(await evaluate('window.integrityCopied'),report);
  assert.ok(report.includes(expectedRow),'copied report omitted visible finding');
  await evaluate("document.querySelector('[data-integrity-category=database]').click()");
  await waitDOM("location.search.includes('category=database')&&document.querySelector('[data-integrity-category=database][aria-current=page]')&&!document.body.textContent.includes('Native integrity fixture card')",'database filter retained assignment finding');
  await evaluate("document.querySelector('[data-integrity-category=assignments]').click()");
  await waitDOM(`(${row})?.textContent.includes('Assigned agent is revoked')`,'diagnostic read changed actual assignment or lost finding');
  console.log('Native real revoked assignment diagnostics, direct links, exact copy and filters passed');
}

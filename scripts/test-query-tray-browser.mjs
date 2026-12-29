import assert from 'node:assert/strict';

export async function testQueryTrayBrowser({base,send,evaluate,waitDOM}) {
 await send('Page.navigate',{url:base+'/?view=all'});
 await waitDOM("document.readyState==='complete' && document.querySelector('form[data-query-compose]')",'query tray missing');
 await evaluate("window.queryTrayRoute=location.href;window.queryTrayProbe=true;document.querySelector('.queue-query-picker').open=true");
 await waitDOM("!document.querySelector('[data-query-visual]').hidden && !document.querySelector('[data-query-sort-tray]').hidden",'expanded tray missing');
 const set=async(q)=>evaluate(`(()=>{const f=document.querySelector('form[data-query-compose]');f.elements.q.value=${JSON.stringify(q)};f.elements.q.dispatchEvent(new Event('input',{bubbles:true}));return true})()`);
 const chooseSort=async(field,dir)=>{
  await evaluate(`(()=>{const f=document.querySelector('form[data-query-compose]');f.querySelector('[data-query-sort-tray]').open=true;f.querySelector('[data-formula-sort]').value=${JSON.stringify(field)};f.querySelector('[data-formula-direction]').value=${JSON.stringify(dir)};f.querySelector('[data-query-compose-op=order]').click();return true})()`);
  await waitDOM(`document.querySelector('input[name=q]').value.endsWith(${JSON.stringify('OrderBy('+field+','+dir+')')})`,'ordering not composed');
 };
 const same=()=>evaluate("location.href===window.queryTrayRoute && window.queryTrayProbe===true");
 await set('');await waitDOM("document.querySelector('[data-query-tree]').textContent==='No conditions.'",'blank query not projected');
 await chooseSort('created','asc');assert.equal(await evaluate("document.querySelector('input[name=q]').value"),'=OrderBy(created,asc)');
 assert.equal(await same(),true);
 await set('plain text OrderBy(title,asc)');await waitDOM("document.querySelector('[data-query-tree]').textContent.includes('plain text OrderBy(title,asc)')",'plain literal not projected');
 await chooseSort('updated','desc');assert.match(await evaluate("document.querySelector('input[name=q]').value"),/text\("plain text OrderBy\(title,asc\)"\) OrderBy\(updated,desc\)$/i);
 await set('=OR(Tag("pilot:browser") AND(Status(blocked) NOT(Label("hold")))) OrderBy(created,asc)');
 await waitDOM("document.querySelector('[data-query-tree] .query-or .query-and .query-not')",'nested query pills missing');
 await chooseSort('title','desc');
 assert.equal(await same(),true);
 await waitDOM("document.querySelector('[data-query-tree] .query-or .query-and .query-not') && document.querySelector('[data-query-order]').textContent.includes('Title ↓')",'ordering text or nested structure not synchronized');
 await evaluate("document.querySelector('[data-query-tree] button[aria-label=\\\"Remove NOT\\\"]').click()");
 await waitDOM("!document.querySelector('input[name=q]').value.includes('hold') && document.querySelector('input[name=q]').value.endsWith('OrderBy(title,desc)')",'remove did not preserve order');
 await waitDOM("document.querySelector('[data-query-tree] button[aria-label=\\\"Negate Status: blocked\\\"]')",'updated condition not rendered');
 await evaluate("document.querySelector('[data-query-tree] button[aria-label=\\\"Negate Status: blocked\\\"]').click()");
 await waitDOM("document.querySelector('input[name=q]').value.includes('NOT(status(\\\"blocked\\\"))')",'negation not composed');
 await evaluate("document.querySelector('[data-query-compose-op=clear-order]').click()");
 await waitDOM("!document.querySelector('input[name=q]').value.includes('OrderBy')",'clear ordering not composed');
 assert.equal(await same(),true,'query tray sent a search before Find');
 await evaluate("document.querySelector('form[data-query-compose] button:not([name])').click()");
 await waitDOM("new URL(location.href).searchParams.get('q')?.includes('NOT(status(\\\"blocked\\\"))')",'explicit Find did not apply query');
 console.log('Native expandable nested query tray, plain/blank/formula ordering and explicit Find passed');
}

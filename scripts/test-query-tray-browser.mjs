import assert from 'node:assert/strict';

export async function testQueryTrayBrowser({base,send,evaluate,waitDOM}) {
 await send('Page.navigate',{url:base+'/?view=all'});
 await waitDOM("document.readyState==='complete' && document.querySelector('form[data-query-compose]')",'query tray missing');
 await evaluate("window.queryTrayMain=document.querySelector('main[data-wall]');window.queryTrayInput=document.querySelector('input[name=q]');window.queryTrayProbe=true;document.querySelector('.queue-query-picker').open=true");
 await waitDOM("!document.querySelector('[data-query-visual]').hidden && !document.querySelector('[data-query-sort-tray]').hidden",'expanded tray missing');
 const set=async(q)=>evaluate(`(()=>{const f=document.querySelector('form[data-query-compose]');f.elements.q.value=${JSON.stringify(q)};f.elements.q.dispatchEvent(new Event('input',{bubbles:true}));return true})()`);
 const chooseSort=async(field,dir)=>{
  await evaluate(`(()=>{const f=document.querySelector('form[data-query-compose]');f.querySelector('[data-query-sort-tray]').open=true;f.querySelector('[data-formula-sort]').value=${JSON.stringify(field)};f.querySelector('[data-formula-direction]').value=${JSON.stringify(dir)};f.querySelector('[data-query-compose-op=order]').click();return true})()`);
  await waitDOM(`document.querySelector('input[name=q]').value.endsWith(${JSON.stringify('OrderBy('+field+','+dir+')')})`,'ordering not composed');
 };
 const same=()=>evaluate("document.querySelector('main[data-wall]')===window.queryTrayMain && document.querySelector('input[name=q]')===window.queryTrayInput && window.queryTrayProbe===true");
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
 assert.equal(await same(),true,'live search replaced the editing surface');
 await evaluate("document.querySelector('form[data-query-compose] button:not([name])').click()");
 await waitDOM("new URL(location.href).searchParams.get('q')?.includes('NOT(status(\\\"blocked\\\"))')",'explicit Find did not apply query');
 // Hold one actual WSS response and deliver it after the newer query.
 await waitDOM("window.historyProofSockets.at(-1)?.readyState===1","live WebSocket unavailable");
 await evaluate(`(()=>{const ws=window.historyProofSockets.at(-1),original=ws.onmessage;window.searchHeld=[];window.searchOriginal=original;window.searchSocket=ws;ws.onmessage=e=>{try{const f=JSON.parse(e.data);if(new URL(f.path,location.href).searchParams.get('q')==='live-race-older'){window.searchHeld.push(e);return}}catch{}original.call(ws,e)};return true})()`);
 await set("live-race-older");
 await waitDOM("window.searchHeld.length>0","older search did not use WSS");
 await set("Synthetic browser discussion");
 await waitDOM("new URL(location.href).searchParams.get('q')==='Synthetic browser discussion' && document.querySelector('.queue').textContent.includes('Synthetic browser discussion')","newer live search missing");
 await evaluate("window.searchSocket.onmessage=window.searchOriginal;window.searchHeld.forEach(e=>window.searchOriginal.call(window.searchSocket,e));true");
 assert.ok(await evaluate("document.querySelector('.queue').textContent.includes('Synthetic browser discussion')&&document.querySelector('input[name=q]').value==='Synthetic browser discussion'"),"late older result replaced the current queue");
 // The word completion, visual condition picker and live WSS queue share the parser.
 await evaluate("document.querySelector('input[name=q]').focus();document.querySelector('input[name=q]').value='=W';document.querySelector('input[name=q]').setSelectionRange(2,2);document.querySelector('input[name=q]').dispatchEvent(new Event('input',{bubbles:true}))");
 await waitDOM("document.querySelector('.word-query-suggestions button')?.textContent.startsWith('Word(')",'Word suggestion missing');
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'ArrowDown',code:'ArrowDown',windowsVirtualKeyCode:40});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'ArrowDown',code:'ArrowDown',windowsVirtualKeyCode:40});
 await send('Input.dispatchKeyEvent',{type:'keyDown',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
 await send('Input.dispatchKeyEvent',{type:'keyUp',key:'Enter',code:'Enter',windowsVirtualKeyCode:13});
 await waitDOM("document.querySelector('input[name=q]').value==='=Word(cat)'",'Keyboard completion missing');
 await set('=Word(discussions)');
 await waitDOM("new URL(location.href).searchParams.get('q')==='=Word(discussions)' && document.querySelector('.queue').textContent.includes('Synthetic browser discussion')",'Word plural did not use live queue');
 await set('=ExactWord(discussions)');
 await waitDOM("new URL(location.href).searchParams.get('q')==='=ExactWord(discussions)' && !document.querySelector('.queue').textContent.includes('Synthetic browser discussion')",'ExactWord unexpectedly expanded plural');
 await evaluate("(()=>{const f=document.querySelector('form[data-query-compose]'),field=f.querySelector('[data-formula-field]');field.value='exactword';field.dispatchEvent(new Event('change',{bubbles:true}));return true})()");
 await waitDOM("document.querySelector('[data-formula-help]').textContent.includes('not cats')",'ExactWord operand help missing');
 await set('=Word(discussions)');
 await waitDOM("new URL(location.href).searchParams.get('q')==='=Word(discussions)' && document.querySelector('.queue').textContent.includes('Synthetic browser discussion')",'Word recovery failed');
 await set("=Unknown(");
 await waitDOM("document.querySelector('[data-live-search-status]').textContent.includes('Previous results retained')","invalid search did not report inline");
 assert.ok(await evaluate("document.querySelector('input[name=q]').value==='=Unknown('&&document.querySelector('.queue').textContent.includes('Synthetic browser discussion')"),"invalid input destroyed valid prior results");
 await set("Synthetic");
 await waitDOM("new URL(location.href).searchParams.get('q')==='Synthetic'&&document.querySelector('.queue').textContent.includes('Synthetic browser discussion')","live recovery failed");
 assert.equal(await same(),true);
 console.log('Native expandable nested query tray, plain/blank/formula ordering and live Find passed');
}

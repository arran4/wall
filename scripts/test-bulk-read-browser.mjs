import assert from 'node:assert/strict';

export async function testBulkReadBrowser({base,send,evaluate,waitDOM,mcpCall}){
 const cards=[];
 for(const suffix of ["A","B","C"]){
  const c=await mcpCall("wall_upsert_card",{title:"Bulk read fixture "+suffix,namespace:"pilot:browser",external_id:"bulk-read-"+suffix,tags:["pilot:browser"],initial_post:"Closing evidence "+suffix,initial_kind:"information",initial_owner_attention:suffix==="B",next_actor:"owner"});
  const done=await mcpCall("wall_update_card",{id:c.id,status:"done",status_reason:"Synthetic closing proof",expected_revision:c.revision,event_id:"bulk-done-"+suffix});
  assert.equal(done.status,"done");cards.push(done.id);
 }
 const query='=AND(Status(done) Unread() Text("Bulk read fixture")) OrderBy(title,asc)';
 await send("Page.navigate",{url:base+"/?q="+encodeURIComponent(query)});
 await waitDOM("document.readyState==='complete' && document.querySelectorAll('[data-bulk-id]').length===3 && !document.querySelector('[data-bulk-controls]').hidden && [...document.querySelectorAll('[data-bulk-choice]')].every(l=>l.hidden&&l.getBoundingClientRect().width===0)",'bulk selection not compact initially');
 const controlGeometry=`(()=>[...document.querySelectorAll('[data-search] input[name=q],[data-search]>button,.queue-query-picker>summary,[data-bulk-toggle]')].map(e=>{const r=e.getBoundingClientRect();return [r.x,r.y,r.width,r.height]}))()`;
 const before=await evaluate(controlGeometry);
 await evaluate("document.querySelector('[data-bulk-toggle]').click()");
 await waitDOM("document.querySelector('[data-bulk-toggle]').getAttribute('aria-expanded')==='true'&&!document.querySelector('[data-bulk-actions]').hidden",'bulk disclosure did not open');
 assert.deepEqual(await evaluate(controlGeometry),before,'opening the selection disclosure reflowed the search controls');
 await waitDOM("[...document.querySelectorAll('[data-bulk-choice]')].every(l=>!l.hidden)",'selection mode did not reveal checks');
 await evaluate("const boxes=document.querySelectorAll('[data-bulk-check]');boxes[0].click();boxes[2].dispatchEvent(new MouseEvent('click',{bubbles:true,shiftKey:true}))");
 await waitDOM("document.querySelector('[data-bulk-count]').textContent==='3 selected' && [...document.querySelectorAll('[data-bulk-check]')].every(b=>b.checked)",'shift range selection failed');
 assert.deepEqual(await evaluate(controlGeometry),before,'selection count changed the search/control geometry');
 await evaluate("document.querySelector('[data-bulk-toggle]').click()");
 await waitDOM("document.querySelector('[data-bulk-toggle]').getAttribute('aria-expanded')==='false'&&document.querySelector('[data-bulk-actions]').hidden&&document.querySelector('[data-bulk-toggle]').getAttribute('aria-pressed')==='true'&&document.querySelector('[data-bulk-count]').textContent==='3 selected'",'collapse lost selection mode or count');
 assert.deepEqual(await evaluate(controlGeometry),before,'collapsing the disclosure changed control geometry');
 await send('Emulation.setDeviceMetricsOverride',{width:390,height:844,deviceScaleFactor:1,mobile:false});
 try{
  const narrowBefore=await evaluate(controlGeometry);
  await evaluate("document.querySelector('[data-bulk-toggle]').click()");
  await waitDOM("document.querySelector('[data-bulk-toggle]').getAttribute('aria-expanded')==='true'",'narrow disclosure did not open');
  assert.deepEqual(await evaluate(controlGeometry),narrowBefore,'narrow selection popup reflowed search controls');
  assert.ok(await evaluate("(()=>{const r=document.querySelector('.bulk-read-popover').getBoundingClientRect();return r.left>=0&&r.right<=innerWidth&&r.width>0})()"),'narrow selection popover overflows viewport');
  await evaluate("document.querySelector('[data-bulk-toggle]').click()");
 }finally{await send('Emulation.clearDeviceMetricsOverride')}
 const late=cards[0];
 const oldToken=await evaluate(`document.querySelector('[data-bulk-id="${late}"]').dataset.bulkToken`);
 await mcpCall("wall_append_post",{id:late,body:"Arrived after selection",kind:"information",event_id:"bulk-late-post"});
 await waitDOM(`document.querySelector('[data-bulk-id="${late}"]').dataset.bulkToken!==${JSON.stringify(oldToken)} && document.querySelector('[data-bulk-id="${late}"] [data-bulk-check]').checked && document.querySelector('[data-bulk-count]').textContent==='3 selected'`,'WSS lost selection or did not update row watermark');
 await waitDOM("document.querySelector('[data-bulk-toggle]').getAttribute('aria-expanded')==='false'&&document.querySelector('[data-bulk-count]').textContent==='3 selected'",'WSS did not preserve collapsed selection disclosure');
 await evaluate("document.querySelector('[data-bulk-toggle]').click()");
 await waitDOM("document.querySelector('[data-bulk-toggle]').getAttribute('aria-expanded')==='true'&&!document.querySelector('[data-bulk-apply=read]').disabled",'selected action no longer available when reopening');
 await evaluate("document.querySelector('[data-bulk-apply=read]').click()");
 await waitDOM(`document.querySelector('[data-bulk-status]').textContent.includes('Updated 3 card(s). 1 still unread.') && document.querySelector('[data-bulk-status]').textContent.includes('1 still have directed notices') && document.querySelectorAll('[data-bulk-id]').length===1 && document.querySelector('[data-bulk-id="${late}"]')`,'bulk read consumed a later post, lost notice, or failed to report');
 assert.ok(await evaluate("[...document.querySelectorAll('[data-bulk-choice]')].every(l=>l.hidden&&l.getBoundingClientRect().width===0)"),'selection controls remained visible after apply');
 await evaluate("document.querySelector('[data-bulk-toggle]').click();document.querySelector('[data-bulk-page]').click()");
 await waitDOM("document.querySelector('[data-bulk-count]').textContent==='1 selected'",'select current page failed');
 await evaluate("document.querySelector('[data-bulk-cancel]').click()");
 await waitDOM("document.querySelector('[data-bulk-toggle]').getAttribute('aria-pressed')==='false'&&document.querySelector('[data-bulk-choice]').hidden",'explicit cancel did not leave selection mode');
 await evaluate("document.querySelector('[data-bulk-toggle]').click();document.querySelector('[data-bulk-page]').click()");
 await evaluate("document.querySelector('[data-bulk-toggle]').dispatchEvent(new KeyboardEvent('keydown',{key:'Escape',bubbles:true,cancelable:true}))");
 await waitDOM("document.querySelector('[data-bulk-toggle]').getAttribute('aria-pressed')==='false' && document.querySelector('[data-bulk-choice]').hidden",'Escape did not cancel selection');
 await evaluate("document.querySelector('[data-bulk-toggle]').click();document.querySelector('[data-bulk-page]').click();document.querySelector('[data-bulk-apply=read]').click()");
 await waitDOM("document.querySelector('[data-bulk-status]').textContent.includes('Updated 1 card(s).') && !document.querySelector('[data-bulk-id]')",'second explicit read did not clear the current snapshot');
 console.log("Native bulk read range, current page, Escape, captured WSS watermark and directed notice passed");
}

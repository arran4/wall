import assert from 'node:assert/strict';
export async function testRelationshipCount({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'relationship capture missing');
 await submit('/cards',{title:'Relationship count fixture',body:'Synthetic info',post_kind:'information'});
 await waitDOM("document.querySelector('h1')?.textContent==='Relationship count fixture'&&document.querySelector('.card-tabs a[href*=\"tab=relationships\"]')?.textContent==='Relationships (0)'",'zero related count missing');
 const cardPath=await evaluate('location.pathname');
 await evaluate("document.querySelector('.card-tabs a[href*=\"tab=relationships\"]').click()");
 await waitDOM("document.querySelector('[data-wall-frame=relationships]')&&!document.querySelector('[data-wall-frame=thread]') && document.querySelector('#reply[data-footer-mode=options] [data-footer-reply-panel]').hidden",'relationship tab missing');
 for(const n of [1,2]){
  const result=await send('Runtime.evaluate',{expression:`(async()=>{const html=await fetch(${JSON.stringify(cardPath+'/fork')}).then(r=>r.text());const f=new DOMParser().parseFromString(html,'text/html').querySelector('form[data-fork-form]');const fields=new FormData(f);fields.set('title','Related fixture '+${n});const r=await fetch(f.action,{method:'POST',body:fields});return r.ok})()`,awaitPromise:true,returnByValue:true});assert.equal(result.result.value,true);
  await waitDOM("document.querySelector('.card-tabs a[href*=\"tab=relationships\"]')?.textContent==='Relationships ("+n+")'&&document.querySelector('[data-wall-frame=relationships]').textContent.includes('Related fixture "+n+"')",'live related count not refreshed');
  assert.equal(await evaluate("document.querySelector('.card-tabs a[href*=\"tab=rules\"]').textContent"),'Rules (0)');
 }
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'&&document.querySelector('#reply')",'relationship count return failed');
 console.log('Native relationship count 0→1→2 live, independent rule count passed');
}

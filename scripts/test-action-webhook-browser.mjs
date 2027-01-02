import assert from 'node:assert/strict';
import {createHash,createHmac} from 'node:crypto';

// Synthetic loopback only. Runs in the existing authenticated Chromium harness,
// including its independently invited tenant (so callback routing is exercised).
export async function testActionWebhookBrowser({base,send,evaluate,waitDOM,submit}) {
 const title='Synthetic signed action webhook fixture';
 await send('Page.navigate',{url:base+'/'});
 await waitDOM('document.querySelector(\'form[action="/cards"] .chip-editor\')','webhook card capture missing');
 await evaluate('document.querySelector(\'form[action="/cards"]\').closest("details").open=true');
 await submit('/cards',{title,body:'Synthetic callback fixture',post_kind:'information',status:'blocked',status_reason:'Fixture waiting reason'});
 await waitDOM(`location.pathname.startsWith('/cards/')&&document.querySelector('h1')?.textContent===${JSON.stringify(title)}`,'webhook card missing');
 const card=await evaluate('location.pathname');
 await send('Page.navigate',{url:base+card+'?tab=rules'});
 await waitDOM('document.querySelector("[data-native-webhook-create]")','callback form missing');
 await evaluate('(()=>{const f=document.querySelector("[data-native-webhook-create]");f.closest("details").open=true;f.elements.label.value="Synthetic callback";f.elements.expires_hours.value="1";f.requestSubmit();return true})()').catch(e=>{if(!String(e).includes('context'))throw e});
 await waitDOM('document.querySelector("h1")?.textContent==="Action webhook created"','one-time signing receipt was swallowed by SPA navigation');
 const [url,hook,key]=await evaluate('[...document.querySelectorAll("code")].map(c=>c.textContent)');
 assert.match(hook,/^[a-f0-9]{32}$/);assert.match(key,/^[a-f0-9]{64}$/);
 assert.equal(new URL(url).origin,new URL(base).origin);assert.ok(new URL(url).pathname.endsWith('/api/v1/action-webhooks/'+hook));
 await send('Page.navigate',{url:base+card+'?tab=rules'});
 await waitDOM('document.body.textContent.includes("external setup not verified")','registration incorrectly assumed before delivery');
 const metadataPath=card+'/action-webhooks/'+hook+'/metadata';
 await evaluate(`(()=>{const f=document.querySelector('form[action="${metadataPath}"]');f.closest('details').open=true;return true})()`);
 await submit(metadataPath,{label:'Synthetic callback edited',expires_hours:'2'});
 await waitDOM('document.body.textContent.includes("Synthetic callback edited · active")','callback metadata update missing');
 assert.equal(await evaluate(`document.body.textContent.includes(${JSON.stringify(key)})`),false,'ordinary metadata view exposed signing key');
 const body='{}',stamp=String(Math.floor(Date.now()/1000)),delivery='browser-test-1';
 const sign=createHmac('sha256',Buffer.from(key,'hex')).update(['wall-action-v1','POST',new URL(url).pathname,stamp,delivery,createHash('sha256').update(body).digest('hex')].join('\n')).digest('hex');
 const headers={'X-Wall-Timestamp':stamp,'X-Wall-Delivery':delivery,'X-Wall-Signature':sign};
 const response=await fetch(url,{method:'POST',headers,body});assert.equal(response.status,200);const applied=await response.json();assert.equal(applied.outcome,'applied');assert.equal(applied.applied_count,1);
 const replay=await fetch(url,{method:'POST',headers,body});assert.equal(replay.status,200);assert.deepEqual(await replay.json(),applied);
 await send('Page.navigate',{url:base+card+'?tab=rules'});
 await waitDOM('document.body.textContent.includes("Synthetic callback edited · invalidated")','one-shot lifetime state missing');
 assert.equal(await evaluate(`document.body.textContent.includes(${JSON.stringify(key)})`),false,'normal card rendered secret');
 assert.ok(await evaluate(`document.body.textContent.includes(${JSON.stringify(hook)})&&document.body.textContent.includes('browser-test-1')&&document.body.textContent.includes('authenticated delivery observed')`),'callback audit absent');
 await send('Page.navigate',{url:base+card});
 await waitDOM('document.querySelector(".card-pills .state-pill")?.classList.contains("inbox")','signed action did not move card');
 console.log('Native one-time signed action webhook, callback receipt/retry and scoped visibility passed');
}

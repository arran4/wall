import assert from 'node:assert/strict';

export async function testWaitingKindBrowser({base,send,evaluate,waitDOM,submit,returnPath}) {
 const title='Synthetic classified waiting fixture';
 await send('Page.navigate',{url:base+'/'});
 await waitDOM('document.querySelector(\'form[action="/cards"] .chip-editor\')','waiting fixture capture missing');
 await evaluate('document.querySelector(\'form[action="/cards"]\').closest("details").open=true');
 await submit('/cards',{title,body:'Synthetic wait fixture',post_kind:'information',status:'inbox'});
 await waitDOM(`location.pathname.startsWith('/cards/')&&document.querySelector('h1')?.textContent===${JSON.stringify(title)}`,'waiting fixture card missing');
 const path=await evaluate('location.pathname');
 const form='document.querySelector(".card-pills [data-status-form]")';
 const open=async()=>{await evaluate('document.querySelector(".card-pills .state-pill").click()');await waitDOM('document.querySelector(".card-pills [data-status-editor][open] [data-status-form]")','waiting status editor missing')};
 const change=async(kind,reason)=>{
  await evaluate(`(()=>{const f=${form};f.elements.status.value='blocked';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));f.elements.waiting_kind.value=${JSON.stringify(kind)};f.elements.waiting_kind.dispatchEvent(new Event('change',{bubbles:true}));f.elements.status_reason.value=${JSON.stringify(reason)};f.elements.status_reason.dispatchEvent(new Event('input',{bubbles:true}));return true})()`);
  assert.equal(await evaluate(`${form}.elements.waiting_kind.disabled`),false);assert.ok(await evaluate(`${form}.elements.waiting_kind.closest("[data-waiting-kind]").getClientRects().length>0`));assert.equal(await evaluate(`${form}.elements.status_reason.required`),true);
  await evaluate(form+'.requestSubmit()');
  await waitDOM('!document.querySelector(".card-pills [data-status-editor][open]")','classified blocked change not committed');
 };
 await open();assert.equal(await evaluate(`${form}.elements.waiting_kind.closest("[data-waiting-kind]").getClientRects().length`),0);await change('access_or_capability','Waiting for authorized test access');
 await waitDOM('document.querySelector("[data-wall-frame=blockers]")?.textContent.includes("Access or capability:")&&document.querySelector("[data-wall-frame=blockers]")?.textContent.includes("Waiting for authorized test access")','classified wait summary missing');
 await open();await change('external_reply','Waiting for authorized test access');
 await waitDOM('document.querySelector("[data-wall-frame=blockers]")?.textContent.includes("External reply:")','same-reason type correction did not update');
 await open();await change('unknown','Waiting for authorized test access');
 await waitDOM('document.querySelector("[data-wall-frame=blockers]")?.textContent.includes("Waiting for authorized test access")&&!document.querySelector("[data-wall-frame=blockers]")?.textContent.includes("External reply:")','clear classification changed reason or did not clear');
 await open();await evaluate(`(()=>{const f=${form};f.elements.status.value='inbox';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));return true})()`);assert.equal(await evaluate(`${form}.elements.waiting_kind.disabled`),true);await evaluate(form+'.requestSubmit()');
 await waitDOM('location.pathname==='+JSON.stringify(path)+'&&document.querySelector(".card-pills .state-pill")?.classList.contains("inbox")','return to Inbox failed');
 // Hold is a deliberate owner waiting decision, with an actual required
 // reason and visible context, not a generic routing or dependency label.
 await open();
 await evaluate(`(()=>{const f=${form};f.elements.status.value='hold';f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));f.elements.status_reason.value='';return true})()`);
 assert.equal(await evaluate(`${form}.elements.status_reason.required`),true);
 assert.equal(await evaluate(`${form}.checkValidity()`),false);
 await evaluate(`(()=>{const f=${form};f.elements.status_reason.value='Synthetic owner review';f.elements.status_reason.dispatchEvent(new Event('input',{bubbles:true}));f.requestSubmit();return true})()`);
 await waitDOM('document.querySelector(".card-pills .state-pill")?.classList.contains("hold") && document.querySelector("[data-wall-frame=blockers]")?.textContent.includes("Synthetic owner review")','Hold explanation did not save or display');
 if(returnPath){await send('Page.navigate',{url:base+returnPath});await waitDOM('location.pathname==='+JSON.stringify(returnPath)+'&&document.querySelector(".card-pills .state-pill")','restore previous browser fixture failed')}
 console.log('Native manual waiting classification, correction, clear and unchanged routing passed');
}

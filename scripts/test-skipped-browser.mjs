// Verify real owner form submission, the distinct skipped pill, and explicit
// reopen. The disposable test discussion is kept terminal afterwards.
import assert from 'node:assert/strict';

export async function testSkippedBrowser({base,send,evaluate,waitDOM,submit}) {
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete' && document.querySelector('form[action=\"/cards\"]')",'skip capture missing');
  await submit('/cards',{title:'Synthetic optional waiver',body:'An optional rehearsal',post_kind:'action'});
  await waitDOM("location.pathname.startsWith('/cards/') && document.querySelector('h1')?.textContent==='Synthetic optional waiver'",'waiver discussion missing');
  const path=await evaluate('location.pathname');
  await evaluate(`(() => {
    const form=document.querySelector('input[name=resolution_outcome][value=skipped]').form;
    form.closest('details').open=true;
    form.elements.resolution_evidence.value='Owner waived optional rehearsal';
    form.requestSubmit();
    return true;
  })()`).catch(error=>{if(!/context|target/.test(String(error)))throw error;});
  await waitDOM("document.body.textContent.includes('Skipped actions: 1') && document.body.textContent.includes('Skipped by owner (not completed)') && document.querySelector('.state-pill.inbox')",'step waiver was not independently shown');
  async function setStatus(status, reason='') {
    await waitDOM("document.readyState==='complete' && window.wallFragments?.some(f=>f.path===location.pathname+location.search) && Boolean(document.querySelector('[data-wall-frame=status] summary'))",'status controls not ready');
    await evaluate("document.querySelector('[data-wall-frame=status] summary').click()");
    await waitDOM("document.querySelector('[data-status-editor][open] form[data-status-form]')",'status editor did not open');
    await evaluate(`(() => {
      const f=document.querySelector('[data-status-editor][open] form[data-status-form]');
      f.elements.status.value=${JSON.stringify(status)};f.elements.status.dispatchEvent(new Event('change',{bubbles:true}));
      f.elements.status_reason.value=${JSON.stringify(reason)};
      f.requestSubmit();
      return true;
    })()`).catch(error=>{if(!/context|target/.test(String(error)))throw error;});
    await waitDOM("document.querySelector('.state-pill')?.classList.contains("+JSON.stringify(status)+")",'wrong waiver status '+status);
  }
  await setStatus('skipped','Owner waived discussion');
  assert.equal(await evaluate("Boolean(document.querySelector('[data-wall-frame=schedule],[data-wall-frame=next-actor]'))"),false);
  await waitDOM("document.body.textContent.includes('Owner waived discussion')",'waiver reason not visible');
  await setStatus('inbox');
  await evaluate(`(() => {
    const form=Array.from(document.querySelectorAll('form[action^="/cards/"][action$="/done"]')).find(f=>f.elements.done?.value==='0');
    if(!form) throw Error('reopen comment form missing');
    const details=form.closest('details'); if(details) details.open=true;
    form.requestSubmit();
    return true;
  })()`).catch(error=>{if(!/context|target/.test(String(error)))throw error;});
  await waitDOM("location.pathname==="+JSON.stringify(path)+" && !document.body.textContent.includes('Skipped actions: 1') && document.body.textContent.includes('Mark comment done')",'explicit reopen did not restore unresolved action');
  await setStatus('skipped','Owner deferred optional discussion by explicit waiver');
  console.log('Native skipped comment and card outcomes, terminal controls and explicit reopen passed');
}

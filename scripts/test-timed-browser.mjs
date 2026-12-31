// Native browser flow through real forms and WSS. Called by the existing
// synthetic loopback browser smoke test after creating an ordinary card.
import assert from 'node:assert/strict';
import {setTimeout as delay} from 'node:timers/promises';

export async function testTimedBrowser({base,path,send,evaluate,waitDOM,submit}) {
    const navigate=async p=>{
        await send('Page.navigate',{url:base+p});
        await waitDOM('location.pathname==='+JSON.stringify(p)+' && document.readyState===\'complete\'','timed page navigation failed');
    };
    const open=async()=>{
        await waitDOM("Boolean(document.querySelector('.card-actions-menu [data-open-routing=route_schedule]'))","schedule control missing");
        await evaluate("document.querySelector('.card-actions-menu').open=true;document.querySelector('[data-open-routing=route_schedule]').click()");
        await waitDOM("document.querySelector('[data-status-editor][open] [data-route-schedule]:not([hidden]) form[action$=\"/schedule/preview\"]')&&!document.querySelector('.wall-editor-dialog:modal')",'schedule not local');
    };
    const status=async value=>waitDOM("document.querySelector('.state-pill')?.classList.contains("+JSON.stringify(value)+")",'timed status did not become '+value);
    const timerPreview=fields=>submit(path+'/schedule/preview',{return_actor:'owner',return_status:'inbox',...fields});
    const confirmation='[data-status-editor][open] [data-route-schedule] [data-schedule-confirm], .wall-editor-dialog:modal [data-schedule-confirm]';
    const timerSubmit=async fields=>{await timerPreview(fields);await waitDOM("document.querySelector("+JSON.stringify(confirmation)+")?.querySelector('code')",'exact schedule preview missing');const shown=await evaluate("document.querySelector("+JSON.stringify(confirmation)+").querySelector('strong').textContent");assert.ok(await evaluate("document.querySelector("+JSON.stringify(confirmation)+").querySelector('code').textContent.endsWith('Z')"));await submit(path+'/schedule',{});return shown};
    const cancel=async value=>{
        await open();
        await evaluate("document.querySelector('[data-status-editor][open] [data-route-schedule] button[value="+JSON.stringify(value)+"]').click()");
        await status('inbox');
    };
    await navigate('/settings/timezone');
    // submit() changes the input on the old document before the native POST.
    // Wait for the actual 303 destination, not our own input assignment. The
    // subsequent shortcut form's preference version includes the saved zone.
    await evaluate('window.__wallTimedTimezoneBeforeSave=true');
    await submit('/settings/timezone',{timezone:'Australia/Melbourne'});
    await waitDOM("location.pathname==='/settings/timezone' && document.readyState==='complete' && window.__wallTimedTimezoneBeforeSave!==true && document.querySelector('input[name=timezone]')?.value==='Australia/Melbourne' && document.querySelector('.panel p strong')?.textContent==='Australia/Melbourne'",'timezone save redirect or persisted zone missing');
    await navigate('/settings/schedule-shortcuts');
    await waitDOM("document.querySelector('input[name=\"8-name\"]') && document.querySelector('main p strong')?.textContent==='Australia/Melbourne'",'optional shortcut row or persisted timezone missing');
    assert.ok(await evaluate(`(()=>{const row=document.querySelector('[data-schedule-shortcut]:last-of-type'),kind=row.querySelector('[data-shortcut-kind]'),amount=row.querySelector('[data-shortcut-field=amount]'),clock=row.querySelector('[data-shortcut-field=clock]'),weekday=row.querySelector('[data-shortcut-field=weekday]');const switchTo=k=>{kind.value=k;kind.dispatchEvent(new Event('change',{bubbles:true}))};switchTo('weekday');const weekdayOK=amount.hidden&&amount.querySelector('input').disabled&&!clock.hidden&&!weekday.hidden;switchTo('business-day');const businessOK=amount.hidden&&!clock.hidden&&weekday.hidden;switchTo('elapsed');return weekdayOK&&businessOK&&!amount.hidden&&clock.hidden&&weekday.hidden})()`),'settings hide irrelevant inputs');
    await evaluate(`(()=>{window.__wallTimedShortcutBeforeSave=true;const f=document.querySelector('form[action="/settings/schedule-shortcuts"]');f.elements.namedItem('8-name').value='Native eight hours';f.elements.namedItem('8-amount').value='480';f.elements.namedItem('8-position').value='1';f.querySelector('button[value=save]').click()})()`);
    await waitDOM("location.pathname==='/settings/schedule-shortcuts' && document.readyState==='complete' && window.__wallTimedShortcutBeforeSave!==true && Array.from(document.querySelectorAll('fieldset legend')).some(e=>e.textContent==='Native eight hours')",'saved shortcut missing');
    await navigate(path);
    await open();
    const elapsed=await evaluate("Array.from(document.querySelector('[data-status-editor][open] [data-route-schedule] select[name=due_preset]').options).find(o=>o.textContent.startsWith('Native eight hours')).value");
    assert.ok(await evaluate(`(()=>{const f=document.querySelector('[data-status-editor][open] [data-route-schedule] form[data-schedule-preview]'),picker=f.querySelector('[data-wake-picker]'),custom=picker.querySelector('[data-custom-wake]'),input=f.elements.due_local,select=f.elements.due_preset;input.value='2035-01-02T14:37';const switchTo=k=>{select.value=k;select.dispatchEvent(new Event('change',{bubbles:true}))};switchTo(${JSON.stringify(elapsed)});const presetOK=custom.hidden&&input.disabled&& !new FormData(f).has('due_local');switchTo('custom');return presetOK&&!custom.hidden&&!input.disabled&&input.value==='2035-01-02T14:37'})()`),'preset must hide irrelevant custom time and retain typed value');
    const before=Date.now();await timerPreview({due_preset:elapsed,due_local:''});
    await waitDOM("document.querySelector('[data-status-editor][open] [data-route-schedule] [data-schedule-confirm] code')",'elapsed preview missing');
    const absolute=await evaluate("document.querySelector('[data-status-editor][open] [data-route-schedule] [data-schedule-confirm] code').textContent");
    const due=Date.parse(absolute);assert.ok(due>=before+8*3600000&&due<=Date.now()+8*3600000,'elapsed must be eight exact hours at preview');
    await delay(1100);assert.equal(await evaluate("document.querySelector('[data-status-editor][open] [data-route-schedule] [data-schedule-confirm] code').textContent"),absolute,'preview changed while open');
    await submit(path+'/schedule',{});await status('scheduled');await cancel('cancel');
    await open();
    await timerSubmit({due_preset:'custom',due_local:'2035-01-02T14:37'});
    await status('scheduled');
    await waitDOM("document.querySelector('[data-wall-frame=wake-display]')?.textContent.includes('2035-01-02 14:37')",'precise local wake time missing');
    await open();
    const tomorrow=await evaluate("Array.from(document.querySelector('[data-status-editor][open] [data-route-schedule] select[name=due_preset]').options).find(o=>o.textContent.startsWith('Tomorrow')).value");
    assert.match(tomorrow,/^\d+$/);
    const shown=await timerSubmit({due_preset:tomorrow,due_local:''});
    await waitDOM("document.querySelector('[data-wall-frame=wake-display]')?.textContent.includes("+JSON.stringify(shown.slice(0,16))+")",'reschedule preset failed');
    await cancel('cancel');
    await open();
    await timerSubmit({due_preset:'custom',due_local:'2035-01-03T16:42'});
    await status('scheduled');
    await cancel('return-now');
    // Melbourne advances clocks on the first Sunday in October; 02:30
    // does not exist on that date. Never shift it to a different time.
    await open();
    await timerPreview({due_preset:'custom',due_local:'2035-10-07T02:30'});
    await waitDOM("document.body.textContent.includes('ambiguous or does not exist')",'DST gap was silently accepted');
    await navigate(path);
    await status('inbox');
    // Actual due processing while the browser stays on the discussion.
    const soon=new Date(Date.now()+65000);
    const local=new Intl.DateTimeFormat('sv-SE',{timeZone:'Australia/Melbourne',year:'numeric',month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hourCycle:'h23'}).format(soon).replace(' ','T');
    await open();
    await timerSubmit({due_preset:'custom',due_local:local});
    await status('scheduled');
    const deadline=Date.now()+85000;
    while(Date.now()<deadline){
        if(await evaluate("document.querySelector('.state-pill')?.classList.contains('inbox')"))break;
        await delay(250);
    }
    assert.equal(await evaluate("document.querySelector('.state-pill')?.classList.contains('inbox')"),true,'due transition did not reach browser by WSS');
    // The detailed card has one Actions entry; queue rows use the compact
    // status action until scheduled, and preserve the current queue on save.
    await send('Page.navigate',{url:base+'/?view=all'});
    const row=`[...document.querySelectorAll('.queue-card-title>a[data-nav]')].find(a=>new URL(a.href,location.href).pathname===${JSON.stringify(path)})?.closest('tr')`;
    await waitDOM(`document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&(${row})`,'schedule queue fixture unavailable');
    assert.equal(await evaluate(`Boolean((${row}).querySelector('[data-wall-frame=schedule]'))`),false,'unscheduled row exposes prominent timer control');
    const queueSearch=await evaluate("document.querySelector('input[name=q]').value");
    await evaluate(`(${row}).querySelector('[data-wall-frame=status]>summary').click()`);
    await waitDOM("document.querySelector('[data-status-editor][open] .schedule-action>summary')",'queue status schedule entry missing');
    await evaluate("document.querySelector('[data-status-editor][open] .schedule-action>summary').click()");
    await timerSubmit({due_preset:'custom',due_local:'2035-01-04T11:42'});
    await waitDOM(`location.pathname==='/'&&document.querySelector('input[name=q]')?.value===${JSON.stringify(queueSearch)}&&(${row})?.querySelector('[data-wall-frame=schedule] summary')?.textContent.includes('2035-01-04 11:42')`,'queue schedule lost context or active timer');
    await evaluate(`(${row}).querySelector('[data-wall-frame=schedule]>summary').click()`);
    await waitDOM("document.querySelector('.wall-editor-dialog:modal button[value=cancel]')",'active queue schedule cancel missing');
    await evaluate("document.querySelector('.wall-editor-dialog button[value=cancel]').click()");
    await waitDOM(`location.pathname==='/'&&document.querySelector('input[name=q]')?.value===${JSON.stringify(queueSearch)}&&!(${row})?.querySelector('[data-wall-frame=schedule]')`,'queue cancellation lost context');
    await navigate(path);
    await status('inbox');
    console.log('Native queue exact schedule preview, active summary and contextual cancellation passed');
    console.log('Native scheduling, exact local time, presets, DST rejection, cancel, return now and due WSS passed');
}

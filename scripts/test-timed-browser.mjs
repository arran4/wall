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
        await waitDOM("Boolean(document.querySelector('[data-wall-frame=status] summary'))", "status control missing");
        const scheduled=await evaluate("Boolean(document.querySelector('[data-wall-frame=schedule] summary'))");
        if(scheduled)await evaluate("document.querySelector('[data-wall-frame=schedule] summary').click()");
        else{
            await evaluate("document.querySelector('[data-wall-frame=status] summary').click()");
            await waitDOM("document.querySelector('.wall-editor-dialog:modal .schedule-action > summary')",'unscheduled action absent from status dialog');
            await evaluate("document.querySelector('.wall-editor-dialog .schedule-action > summary').click()");
        }
        await waitDOM("document.querySelector('.wall-editor-dialog:modal form[action$=\"/schedule\"]')",'schedule not modal');
    };
    const status=async value=>waitDOM("document.querySelector('.state-pill')?.classList.contains("+JSON.stringify(value)+")",'timed status did not become '+value);
    const timerSubmit=fields=>submit(path+'/schedule',{return_actor:'owner',return_status:'inbox',...fields});
    const cancel=async value=>{
        await open();
        await evaluate("document.querySelector('.wall-editor-dialog button[value="+JSON.stringify(value)+"]').click()");
        await status('inbox');
    };
    await navigate('/settings/timezone');
    await submit('/settings/timezone',{timezone:'Australia/Melbourne'});
    await waitDOM("document.querySelector('input[name=timezone]')?.value==='Australia/Melbourne'",'timezone save failed');
    await navigate(path);
    await open();
    await timerSubmit({due_preset:'custom',due_local:'2035-01-02T14:37'});
    await status('scheduled');
    await waitDOM("document.querySelector('[data-wall-frame=schedule] summary')?.textContent.includes('2035-01-02 14:37')",'precise local wake time missing');
    await open();
    const tomorrow=await evaluate("Array.from(document.querySelector('.wall-editor-dialog select[name=due_preset]').options).find(o=>o.textContent.startsWith('Tomorrow')).value");
    assert.match(tomorrow,/^tomorrow\|\d{4}-\d{2}-\d{2}T09:00$/);
    await timerSubmit({due_preset:tomorrow,due_local:''});
    await waitDOM("document.querySelector('[data-wall-frame=schedule] summary')?.textContent.includes("+JSON.stringify(tomorrow.split('|')[1].replace('T',' '))+")",'reschedule preset failed');
    await cancel('cancel');
    await open();
    await timerSubmit({due_preset:'custom',due_local:'2035-01-03T16:42'});
    await status('scheduled');
    await cancel('return-now');
    // Melbourne advances clocks on the first Sunday in October; 02:30
    // does not exist on that date. Never shift it to a different time.
    await open();
    await timerSubmit({due_preset:'custom',due_local:'2035-10-07T02:30'});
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
    console.log('Native scheduling, exact local time, presets, DST rejection, cancel, return now and due WSS passed');
}

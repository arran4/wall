import assert from 'node:assert/strict';

export async function testResourceCheckBrowser({base,path,send,evaluate,waitDOM,submit}) {
  const route=path+'/resources', tab=path+'?tab=external';
  await send('Page.navigate',{url:base+tab});
  await waitDOM("document.readyState==='complete'&&document.querySelector('[data-wall-frame=external] [data-resource-schedule]')",'external resource form is absent');
  await evaluate("Array.from(document.querySelectorAll('[data-wall-frame=external] summary')).find(e=>e.textContent==='Add external resource').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-resource-schedule]')",'add resource schedule dialog missing');
  assert.ok(await evaluate(`(()=>{const f=document.querySelector('.wall-editor-dialog form'),zone=f.querySelector('[data-resource-cron]'),custom=f.querySelector('[data-resource-custom]'),interval=f.querySelector('[data-resource-interval]');const hidden=e=>getComputedStyle(e).display==='none';if(!hidden(zone)||!hidden(custom)||hidden(interval)||f.elements.check_preset.value!=='60')return false;f.elements.check_preset.value='custom';f.elements.check_preset.dispatchEvent(new Event('change',{bubbles:true}));if(hidden(custom))return false;f.elements.custom_check_minutes.value='17';f.elements.schedule_mode.value='cron';f.elements.schedule_mode.dispatchEvent(new Event('change',{bubbles:true}));if(hidden(zone)||!hidden(interval))return false;f.elements.schedule_mode.value='interval';f.elements.schedule_mode.dispatchEvent(new Event('change',{bubbles:true}));if(hidden(custom)||f.elements.custom_check_minutes.value!=='17')return false;f.elements.schedule_mode.value='cron';f.elements.schedule_mode.dispatchEvent(new Event('change',{bubbles:true}));f.elements.custom_check_minutes.value='invalid inactive value';return !hidden(zone)&&hidden(interval)})()`),'resource schedule controls do not adapt or preserve typed values');
  assert.ok(await evaluate(`(()=>{const f=document.querySelector('.wall-editor-dialog form');return new FormData(f).getAll('origin').length===1&&f.elements.provider_origin&&f.elements.origin.type==='hidden'})()`),'provider origin must be distinct from contextual navigation token');
  await submit(route,{provider:'github',provider_origin:'',repository:'example/resource-browser',kind:'issue',identifier:'250',schedule_mode:'cron',schedule_cron:'0 9 * * 1-5',schedule_zone:'Australia/Melbourne'});
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('[data-wall-frame=external]')?.textContent.includes('Cron 0 9 * * 1-5 · Australia/Melbourne')&&document.body.textContent.includes('Initial check due')",'cron resource was not persisted correctly');
  await evaluate("Array.from(document.querySelectorAll('[data-wall-frame=external] summary')).find(e=>e.textContent==='Change check schedule').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal [data-resource-schedule]')",'schedule edit dialog not modal');
  assert.ok(await evaluate(`(()=>{const f=document.querySelector('.wall-editor-dialog form');return f.elements.schedule_mode.value==='cron'&&f.elements.schedule_cron.value==='0 9 * * 1-5'&&f.elements.schedule_zone.value==='Australia/Melbourne'&&getComputedStyle(f.querySelector('[data-resource-interval]')).display==='none'})()`),'saved cron was not loaded in editor');
  const edit=await evaluate("new URL(document.querySelector('.wall-editor-dialog form').action,location.href).pathname");
  await submit(edit,{schedule_mode:'interval',check_preset:'1440',schedule_cron:'invalid inactive cron'});
  await waitDOM("!document.querySelector('.wall-editor-dialog')&&document.querySelector('[data-wall-frame=external]')?.textContent.includes('About daily')",'interval edit did not persist');
  await send('Page.navigate',{url:base+path});
  await waitDOM("document.querySelector('[data-wall-frame=thread]') && document.readyState==='complete'&&document.querySelector('#reply')",'could not return to comments');
  console.log('Native approximate/cron external resource scheduling and editing passed');
}

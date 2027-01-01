// Reproduce the README screenshots using only a fresh, locally started
// synthetic scenario. No URL, account, token or data directory is accepted.
import assert from 'node:assert/strict';
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, writeFile, rm, mkdir} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join, resolve} from 'node:path';
import {setTimeout as delay} from 'node:timers/promises';

assert.ok(process.argv[2], 'Usage: node scripts/capture-demo-screenshots.mjs /path/to/wall [output directory]');
const binary = resolve(process.argv[2]);
const output = resolve(process.argv[3] || 'docs/images');
const profile = await mkdtemp(join(tmpdir(), 'wall-docs-chrome-'));
const server = spawn(binary, ['scenario', 'serve', '--listen', 'localhost:0', 'demonstration'], {stdio: ['ignore','pipe','ignore']});
let startup = '', serverError, browserError, browser, socket;
server.stdout.setEncoding('utf8').on('data', s => {startup += s});
server.on('error', e => {serverError = e});
let seq = 0;
const pending = new Map();
async function waitFor(read, message) {
  for (let i=0; i<200; i++) {
    if (serverError) throw serverError;
    if (browserError) throw browserError;
    if (server.exitCode !== null) throw Error('Scenario server stopped');
    try { const result = await read(); if (result) return result; } catch {}
    await delay(100);
  }
  throw Error(message);
}
function send(method, params = {}) {
  const id = ++seq;
  return new Promise((resolve,reject) => {
    const timer = setTimeout(() => {pending.delete(id); reject(Error(method+' timed out'));},10000);
    pending.set(id,{resolve,reject,timer});
    socket.send(JSON.stringify({id,method,params}));
  });
}
async function evaluate(expression) {
  const result = await send('Runtime.evaluate', {expression, returnByValue:true});
  if (result.exceptionDetails) throw Error('Browser evaluation failed');
  return result.result?.value;
}
async function navigate(base,path,proof) {
  await send('Page.navigate',{url:base+path});
  await waitFor(() => evaluate(proof),'Expected synthetic view did not load');
  await delay(400);
}
async function capture(name) {
  const {data} = await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:false});
  await writeFile(join(output,name),Buffer.from(data,'base64'));
}
function stop(child) {
  if (!child || child.exitCode !== null || child.signalCode !== null) return Promise.resolve();
  return new Promise(resolve => {child.once('exit',resolve); child.kill('SIGTERM');});
}
try {
  const details = await waitFor(() => {
    const base = /^Wall scenario demonstration: (.+)$/m.exec(startup)?.[1];
    const manifest = /^Synthetic login and named card routes: (.+)$/m.exec(startup)?.[1];
    return base && manifest && {base,manifest};
  },'Scenario did not start');
  const base = details.base;
  assert.ok(['localhost','127.0.0.1'].includes(new URL(base).hostname));
  const manifest = JSON.parse(await readFile(details.manifest,'utf8'));
  assert.equal(manifest.username,'sam');
  browser = spawn(process.env.CHROME_PATH || 'google-chrome', [
    '--headless','--no-sandbox','--disable-dev-shm-usage','--no-first-run','--disable-background-networking',
    '--remote-debugging-port=0','--user-data-dir='+profile,'about:blank'
  ],{stdio:'ignore'});
  browser.on('error',e=>{browserError=e;});
  const port = await waitFor(async () => (await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0],'Chrome did not start');
  const target = await fetch('http://127.0.0.1:'+port+'/json/new?about:blank',{method:'PUT'}).then(r=>r.json());
  socket = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve,reject)=>{socket.addEventListener('open',resolve,{once:true});socket.addEventListener('error',reject,{once:true});});
  socket.addEventListener('message',event=>{
    const msg=JSON.parse(event.data), item=pending.get(msg.id);
    if(!item)return;
    pending.delete(msg.id);clearTimeout(item.timer);
    if(msg.error)item.reject(Error(msg.error.message));else item.resolve(msg.result);
  });
  await send('Page.enable');
  await send('Emulation.setDeviceMetricsOverride',{width:1440,height:1080,deviceScaleFactor:1,mobile:false});
  await send('Emulation.setEmulatedMedia',{features:[{name:'prefers-color-scheme',value:'light'}]});
  await send('Emulation.setTimezoneOverride',{timezoneId:'UTC'});
  await navigate(base,'/login',"document.readyState==='complete' && !!document.querySelector('form[action=\"/login\"]')");
  await evaluate(`(()=>{const form=document.querySelector('form[action="/login"]');form.elements.username.value=${JSON.stringify(manifest.username)};form.elements.password.value=${JSON.stringify(manifest.password)};form.requestSubmit();return true})()`).catch(()=>{});
  await waitFor(()=>evaluate("!!document.querySelector('form[action=\"/logout\"]')"),'Synthetic sign-in did not complete');
  await mkdir(output,{recursive:true});
  await navigate(base,'/?q='+encodeURIComponent('=Label(project:launch)'),"document.readyState==='complete' && document.querySelector('[data-wall-frame=queue]')?.textContent.includes('Confirm product naming') && document.querySelector('[data-wall-frame=queue]')?.textContent.includes('Publish launch announcement')");
  await capture('demo-queue.png');
  await navigate(base,'/cards/'+manifest.cards.acceptance,"document.readyState==='complete' && document.querySelector('h1')?.textContent.includes('Verify launch candidate on staging')");
  await capture('demo-card.png');
  await navigate(base,'/cards/'+manifest.cards.acceptance+'?tab=rules',"document.readyState==='complete' && document.querySelector('[data-wall-frame=rules]')?.textContent.includes('Publish launch announcement')");
  await capture('demo-rules.png');
  console.log('Captured three authenticated synthetic demonstration views.');
} finally {
  socket?.close();
  await Promise.all([stop(browser), stop(server)]);
  await rm(profile,{recursive:true,force:true});
}

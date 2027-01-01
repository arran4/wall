import assert from 'node:assert/strict';
import {setTimeout as delay} from 'node:timers/promises';

// Mock only the public version response, not the app or its WSS/browser
// implementation. This exercises the actual page and a reconnect boundary
// without upgrading or restarting the shared synthetic fixture server.
export async function testVersionReloadBrowser({base,send,evaluate,waitDOM,submit}){
 const injected=await send('Page.addScriptToEvaluateOnNewDocument',{source:`(()=>{
  const nativeFetch=window.fetch.bind(window);
  window.versionProbeCount=0;
  window.fetch=function(input,options){
   if(new URL(typeof input==="string"?input:input.url,location.href).pathname==="/healthz"){
    window.versionProbeCount++;
    if(window.mockVersion)return Promise.resolve(new Response("ok\\n",{headers:{"X-Wall-Version":window.mockVersion}}));
   }
   return nativeFetch(input,options);
  };
 })()`});
 try{
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\\\"/cards\\\"]')&&window.versionProbeCount>0",'version fixture page missing');
  await submit('/cards',{title:'Synthetic reload proof',body:'Information',post_kind:'information'});
  await waitDOM("document.querySelector('h1')?.textContent==='Synthetic reload proof'&&window.historyProofSockets?.at(-1)?.readyState===1",'version fixture capture missing');
  // Ordinary same-version focus check: not even a full page reload.
  await evaluate("window.__versionDocument=document.querySelector('main[data-wall]');window.__versionProbe=window.versionProbeCount;window.dispatchEvent(new Event('focus'))");
  await waitDOM("window.versionProbeCount>window.__versionProbe",'same version focus did not probe');
  await delay(750);
  assert.ok(await evaluate("window.__versionDocument===document.querySelector('main[data-wall]')&&!document.getElementById('wall-version-notice')"),'same version replaced the document');
  await evaluate(`(()=>{const t=document.querySelector('#reply textarea');((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));t.value='Unsent version upgrade reply';t.dispatchEvent(new Event('input',{bubbles:true}));t.focus();window.__versionInput=t;window.mockVersion='synthetic-other-version';window.historyProofSockets.at(-1).close()})()`);
  await waitDOM("document.querySelector('#wall-version-notice')?.textContent.includes('Wall has been updated')",'version mismatch during reconnect not detected');
  await delay(650);
  assert.ok(await evaluate("window.__versionDocument===document.querySelector('main[data-wall]')&&window.__versionInput.value==='Unsent version upgrade reply'&&window.__versionInput.isConnected"),'upgrade discarded unsent reply');
  // Explicitly discard the synthetic draft, then hold a real text selection.
  await evaluate(`(()=>{const original=window.confirm;window.confirm=()=>true;document.querySelector('[data-discard-reply-draft]').click();window.confirm=original;document.activeElement.blur();const text=document.querySelector('h1').firstChild,range=document.createRange();range.selectNodeContents(text);getSelection().removeAllRanges();getSelection().addRange(range)})()`);
  await delay(750);
  assert.ok(await evaluate("window.__versionDocument===document.querySelector('main[data-wall]')&&getSelection().toString()==='Synthetic reload proof'"),'upgrade interrupted selection');
  // Clear the last protection. The tab reloads itself rather than waiting for
  // an unrelated user click; the injected mock resets with the new document.
  await evaluate("getSelection().removeAllRanges();document.activeElement.blur()");
  await waitDOM("!window.__versionDocument&&document.readyState==='complete'&&document.querySelector('h1')?.textContent==='Synthetic reload proof'&&!document.querySelector('#wall-version-notice')",'clean page did not reload automatically');
  console.log('Native same-version no-op, version reconnect, draft/selection deferral and safe full reload passed');
 }finally{await send('Page.removeScriptToEvaluateOnNewDocument',{identifier:injected.identifier})}
}

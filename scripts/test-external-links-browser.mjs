import assert from 'node:assert/strict';
import {createServer} from 'node:http';
import {setTimeout as delay} from 'node:timers/promises';

// Chrome can preconnect without sending an HTTP request. Node's server.close
// waits for those sockets (and stops the request-timeout checker); tear down
// all fixture connections explicitly before the browser itself is closed.
export function trackFixtureShutdown(server) {
  const sockets=new Set();
  server.on('connection',socket=>{
    sockets.add(socket);
    socket.once('close',()=>sockets.delete(socket));
  });
  return ()=>new Promise((resolve,reject)=>{
    const timer=setTimeout(()=>reject(Error('external HTTP fixture shutdown timed out')),3000);
    server.close(error=>{
      clearTimeout(timer);
      if(error)reject(error);else resolve();
    });
    server.closeAllConnections();
    for(const socket of sockets)socket.destroy();
  });
}

// Local second origin proves native navigation without accessing real external
// websites. This exercises real clicks, HTTP forms and the browser's targets.
export async function testExternalLinksBrowser({base,send,evaluate,waitDOM,submit}) {
  const requests=[];
  const external=createServer((req,res)=>{
    requests.push({path:req.url,referer:req.headers.referer});
    res.setHeader('Content-Type','text/html');
    res.end('<!doctype html><title>External fixture</title><script>document.title=window.opener?"External with opener":"External without opener"</script>');
  });
  const shutdown=trackFixtureShutdown(external);
  await new Promise((resolve,reject)=>external.once('error',reject).listen(0,'127.0.0.1',resolve));
  const destination='http://127.0.0.1:'+external.address().port+'/external-link-proof';
  const setting='/settings/external-links';
  const selector='.post-body a[href="'+destination+'"]';
  const click=async selector=>{
    const point=await evaluate(`(()=>{const a=document.querySelector(${JSON.stringify(selector)});a.scrollIntoView({block:"center"});const r=a.getBoundingClientRect();return {x:r.x+r.width/2,y:r.y+r.height/2}})()`);
    await send('Input.dispatchMouseEvent',{type:'mousePressed',button:'left',clickCount:1,...point});
    await send('Input.dispatchMouseEvent',{type:'mouseReleased',button:'left',clickCount:1,...point});
  };
  const preference=async mode=>{
    await send('Page.navigate',{url:base+setting});
    await waitDOM("document.querySelector('select[name=external_links]')",'external link preference missing');
    await evaluate('window.externalLinkPreferenceBeforeSave=true');
    await submit(setting,{external_links:mode});
    await waitDOM(`!window.externalLinkPreferenceBeforeSave&&location.pathname==='${setting}'&&document.querySelector('select[name=external_links]')?.value===${JSON.stringify(mode)}`,'external link preference did not persist');
  };
  try {
    await send('Page.navigate',{url:base+'/new'});
    await waitDOM("document.querySelector('form[action=\"/cards\"]')",'native link capture missing');
    await submit('/cards',{title:'Synthetic external link preference',body:'[External fixture]('+destination+') [Internal fixture]('+base+'/settings)',link:destination+'?legacy=1'});
    await waitDOM("location.pathname.startsWith('/cards/')&&document.querySelector("+JSON.stringify(selector)+")",'external link fixture not created');
    const path=await evaluate('location.pathname');
    const openCard=async()=>{
      await send('Page.navigate',{url:base+path});
      await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.querySelector("+JSON.stringify(selector)+")",'fixture card missing');
    };
    const targets=async()=>await evaluate(`(()=>({markdown:document.querySelector(${JSON.stringify(selector)})?.target,legacy:document.querySelector(${JSON.stringify('a[href="'+destination+'?legacy=1"]')})?.target,internal:document.querySelector('.post-body a[href="'+location.origin+'/settings"]')?.target,rel:document.querySelector(${JSON.stringify(selector)})?.rel}))()`);
    assert.deepEqual(await targets(),{markdown:'',legacy:'_blank',internal:'',rel:'noreferrer noopener'});
    await preference('new-tab');
    await openCard();
    assert.deepEqual(await targets(),{markdown:'_blank',legacy:'_blank',internal:'',rel:'noreferrer noopener'});
    await click(selector);
    let popup;
    for(let i=0;i<100;i++){
      const {targetInfos}=await send('Target.getTargets');
      popup=targetInfos.find(t=>t.url===destination&&t.title==='External without opener');
      if(popup)break;
      await delay(100);
    }
    assert.ok(popup,'new external browser target did not open without an opener');
    assert.equal(await evaluate('location.pathname'),path,'external new-tab click replaced the Wall card');
    assert.ok(requests.some(r=>r.path==='/external-link-proof'&&!r.referer),'external new-tab navigation disclosed a Wall referrer');
    await send('Target.closeTarget',{targetId:popup.targetId});
    await send('Page.bringToFront');
    // Internal links are still same-context, despite the new-tab preference.
    await click('.post-body a[href="'+base+'/settings"]');
    await waitDOM("location.pathname==='/settings'&&document.querySelector('main h1')",'internal link did not remain in the Wall tab');
    await preference('same-tab');
    await openCard();
    assert.deepEqual(await targets(),{markdown:'',legacy:'',internal:'',rel:'noreferrer noopener'});
    await click(selector);
    await waitDOM('location.href==='+JSON.stringify(destination)+'&&document.title==="External without opener"','external same-tab click did not navigate the current browser context',{beforeReady:true});
    // Keep the requested preference enabled so the later independently
    // invited account test proves it has not inherited the first user's choice.
    await preference('new-tab');
    await openCard();
    console.log('Native external link opening, same-origin navigation, no opener/referrer and saved preference passed');
  } finally { await shutdown(); }
}

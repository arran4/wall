import assert from 'node:assert/strict';

export async function testReplySizingBrowser({base,path,send,evaluate,waitDOM,submit}){
 const viewport={width:1280,height:900,deviceScaleFactor:1,mobile:false};
 const selector='form[data-reply] textarea[name=body]';
 const editor='document.querySelector('+JSON.stringify(selector)+')';
 const metrics=()=>evaluate(`(()=>{const t=${editor},r=t.getBoundingClientRect();return {height:t.offsetHeight,client:t.clientHeight,scroll:t.scrollHeight,width:r.width,page:document.documentElement.scrollWidth,view:document.documentElement.clientWidth,resize:getComputedStyle(t).resize,length:t.value.length,selection:t.selectionStart,focused:document.activeElement===t}})()`);
 const fits=async message=>waitDOM(`${editor}?.hasAttribute('data-autosize')&&${editor}.clientHeight+1>=${editor}.scrollHeight`,message);
 const key=async (name,code,virtual,modifiers=0)=>{
  for(const type of ['keyDown','keyUp'])await send('Input.dispatchKeyEvent',{type,key:name,code,windowsVirtualKeyCode:virtual,modifiers});
 };
 const body=Array.from({length:36},(_,i)=>JSON.stringify({synthetic:i,description:'wrapping text for responsive editor sizing '.repeat(5),flag:true})).join('\n');
 await send('Emulation.setDeviceMetricsOverride',viewport);
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.querySelector('form[action=\"/cards\"]')",'reply sizing capture unavailable');
 await submit('/cards',{title:'Reply sizing fixture',body:'Synthetic sizing context',post_kind:'information'});
 await waitDOM("document.querySelector('h1')?.textContent==='Reply sizing fixture'&&document.querySelector('#reply[data-enhanced]')",'reply sizing fixture missing');
 const card=await evaluate('location.pathname');
 await evaluate("if(!document.querySelector('[data-with-reply]').checked)document.querySelector('[data-with-reply]').click()");
 await fits('initial reply not fitted');
 const empty=await metrics();
 assert.equal(empty.resize,'none');
 await evaluate(editor+'.focus()');
 // Actual editing events and paste-sized multiline insertion, rather than setting value.
 await send('Input.insertText',{text:'one line'});
 for(let i=0;i<10;i++){await send('Input.insertText',{text:'\ntyped '+i})}
 await fits('typed lines remain clamped');
 let typed=await metrics();
 assert.ok(typed.height>empty.height&&typed.focused&&typed.selection===typed.length,JSON.stringify({empty,typed}));
 await key('a','KeyA',65,2);
 await send('Input.insertText',{text:body});
 await fits('pasted long text remains clipped');
 const desktop=await metrics();
 assert.ok(desktop.height>viewport.height&&desktop.page===desktop.view&&desktop.focused&&desktop.length===body.length&&desktop.selection===body.length,JSON.stringify(desktop));
 await send('Emulation.setDeviceMetricsOverride',{...viewport,width:390,height:844,mobile:true});
 await waitDOM('innerWidth===390','mobile viewport not applied');
 await fits('mobile wrapping clipped');
 const mobile=await metrics();
 assert.ok(mobile.height>desktop.height&&mobile.width<desktop.width&&mobile.page===mobile.view&&mobile.length===body.length&&mobile.selection===body.length,JSON.stringify({desktop,mobile}));
 await send('Emulation.setDeviceMetricsOverride',viewport);
 await waitDOM(`innerWidth===1280&&${editor}.offsetHeight===${desktop.height}`,'wider window did not shrink');
 await key('a','KeyA',65,2);await key('Backspace','Backspace',8);
 await waitDOM(`${editor}.value===''&&${editor}.offsetHeight===${empty.height}`,'deleting content did not restore six rows');
 await send('Input.insertText',{text:body});
 await fits('second paste clipped');
 // Apply a genuine live post from the server while unsent draft is kept.
 const update=await send('Runtime.evaluate',{expression:`(async()=>{const f=document.querySelector('#reply form');return (await fetch(f.action,{method:'POST',body:new URLSearchParams({csrf:f.elements.csrf.value,body:'Synthetic live update for sizing',post_kind:'information'})})).ok})()`,awaitPromise:true,returnByValue:true});
 assert.ok(update.result.value);
 await waitDOM("document.querySelector('.thread').textContent.includes('Synthetic live update for sizing')",'live update missing');
 await fits('live draft clipped');
 const live=await metrics();
 assert.equal(live.length,body.length);assert.equal(live.height,desktop.height);
 // Hide/show footer, then navigate via existing return link and restore draft.
 await evaluate("document.querySelector('[data-with-reply]').click();document.querySelector('[data-with-reply]').click()");
 await fits('restored visible reply clipped');
 await evaluate("document.querySelector('.footer-actions a[data-nav]').click()");
 await waitDOM("location.pathname==='/'&&document.querySelector('a[href="+JSON.stringify(card)+"]')",'queue return missing');
 await evaluate("document.querySelector('a[href="+JSON.stringify(card)+"]').click()");
 await waitDOM("location.pathname==="+JSON.stringify(card)+"&&"+editor+"?.value.length==="+body.length,'draft not restored on reopening');
 await fits('restored draft clipped');
 assert.equal((await metrics()).height,desktop.height);
 await evaluate("const f=document.querySelector('#reply form');f.elements.reply_disposition.value='unchanged';f.elements.reply_navigation.value='stay';f.requestSubmit()");
 await waitDOM(`${editor}?.value===''&&${editor}.offsetHeight===${empty.height}`,'successful reply failed to shrink');
 // Without JS the original six-row textarea has native manual resize.
 await send('Emulation.setScriptExecutionDisabled',{value:true});
 try{
  await send('Page.navigate',{url:base+card});
  await waitDOM(`document.readyState==='complete'&&${editor}&&!document.querySelector('#reply[data-enhanced]')`,'no-JS editor unavailable',{beforeReady:true});
  const native=await metrics();assert.equal(native.resize,'vertical');assert.equal(native.height,empty.height);
 }finally{await send('Emulation.setScriptExecutionDisabled',{value:false})}
 await send('Emulation.clearDeviceMetricsOverride');
 await send('Page.navigate',{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.querySelector('#reply[data-enhanced]')",'reply sizing fixture return failed');
 console.log('Native reply autosizing: multiline input, paste-sized insertion, narrow/wide wrapping, deletion, live draft, reopen, submit, no-JS resize',JSON.stringify({empty:empty.height,typed:typed.height,desktop:desktop.height,mobile:mobile.height}));
}

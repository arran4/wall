// Proof with a genuinely authorized OAuth agent, not an inferred access tag.
import assert from 'node:assert/strict';
import {mkdir,writeFile} from 'node:fs/promises';
import {join} from 'node:path';
import {testOwnPostBrowser} from './test-own-post-browser.mjs';

export async function testHumanAuthorBrowser({base,path,send,evaluate,waitDOM,submit,post}) {
  const root = '#post-'+post.id;
  const selector = JSON.stringify(root);
  const id = post.actor;
  const name = 'Synthetic browser OAuth';
  assert.equal(post.display_author,'agent:'+name);
  await waitDOM(`document.querySelector(${selector})?.querySelector('summary')?.textContent.includes(${JSON.stringify(name)})`, 'folded comment missing human author');
  assert.equal(await evaluate(`document.querySelector(${selector}).querySelector('summary').title`),name+' · Agent ID: '+id);
  await evaluate(`document.querySelector(${selector}).open=true;document.querySelector(${selector}+' .agent-identity').open=true`);
  await send('Emulation.setDeviceMetricsOverride',{width:760,height:820,deviceScaleFactor:1,mobile:false});
  assert.ok(await evaluate(`(()=>{const a=document.querySelector(${selector}+' aside');return a.scrollWidth<=a.clientWidth+1&&a.querySelector('.comment-author-name').textContent===${JSON.stringify(name)}})()`),'author overflows narrow metadata rail');
  await evaluate(`Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async t=>{window.copiedAuthorID=t}}});document.querySelector(${selector}+' .agent-identity [data-post-copy]').click()`);
  await waitDOM(`window.copiedAuthorID===${JSON.stringify(id)}`,'comment copy did not use exact stable ID');
  await send('Emulation.clearDeviceMetricsOverride');
  await send('Page.navigate',{url:base+'/agents'});
  const row = `[...document.querySelectorAll('.agent-management tbody tr')].find(r=>r.querySelector('.agent-identity code')?.textContent===${JSON.stringify(id)})`;
  await waitDOM(`Boolean(${row})`,'registered agent missing exact stable ID');
  assert.equal(await evaluate(`(${row}).querySelector('.agent-display-name').textContent`),name);
  assert.ok(await evaluate(`(${row}).textContent.includes('OAuth')&&(${row}).textContent.includes('pilot:browser')&&(${row}).textContent.includes('Read and write')`),'authentication and exact grant details lost');
  await evaluate(`Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async t=>{window.copiedAuthorID=t}}});const r=(${row});r.querySelector('.agent-identity').open=true;r.querySelector('.agent-identity button').click()`);
  await waitDOM(`window.copiedAuthorID===${JSON.stringify(id)}`,'Agents list copy did not use exact stable ID');
  const rename=await evaluate(`(${row}).querySelector('form[action$="/rename"]').getAttribute('action')`);
  const longName='Unbroken'+ 'x'.repeat(70);
  // The copied ID remains the stable principal; only the fixed author
  // position drops the redundant prefix. Short names fit on one line.
  await submit(rename,{name:'ChatGPT'});
  // Submitting is asynchronous; wait for the actual committed rename rendered
  // by Wall before navigating, just as for the later long-name rename.
  await waitDOM(`(${row})?.querySelector('.agent-display-name').textContent==='ChatGPT'`,'short display-only rename did not persist');
  await send('Page.navigate',{url:base+path});
  await waitDOM(`document.querySelector(${selector})?.querySelector('summary .comment-history-author')?.textContent==='ChatGPT'`,'compact historical author missing');
  await evaluate(`document.querySelector(${selector}).open=true`);
  const menuFits=(name,clipped)=>`(()=>{const root=document.querySelector(${selector}),rail=root.querySelector('aside'),label=rail.querySelector('.comment-author-name'),menu=rail.querySelector('.comment-actions>summary'),l=label.getBoundingClientRect(),m=menu.getBoundingClientRect();return label.textContent===${JSON.stringify(name)}&&getComputedStyle(label).whiteSpace==='nowrap'&&getComputedStyle(label).textOverflow==='ellipsis'&&(label.scrollWidth>label.clientWidth)===${clipped}&&l.right<=m.left&&m.width>=25&&rail.scrollWidth<=rail.clientWidth+1})()`;
  for(const width of [760,1200,390]){
    await send('Emulation.setDeviceMetricsOverride',{width,height:820,deviceScaleFactor:1,mobile:false});
    assert.ok(await evaluate(menuFits('ChatGPT',false)), 'short author or menu crowded at '+width);
  }
  await send('Emulation.clearDeviceMetricsOverride');
  await send('Page.navigate',{url:base+'/agents'});
  await waitDOM(`Boolean(${row})`,'agent absent after short rename');
  await submit(rename,{name:longName});
  await waitDOM(`(${row})?.querySelector('.agent-display-name').textContent===${JSON.stringify(longName)}`,'display-only rename did not persist');
  await send('Page.navigate',{url:base+path});
  await waitDOM(`document.querySelector(${selector})?.querySelector('summary')?.textContent.includes(${JSON.stringify(longName)})`,'historical folded name did not update');
  await evaluate(`document.querySelector(${selector}).open=true`);
  const proof=process.env.WALL_COMMENT_AUTHOR_SCREENSHOT_DIR;
  if(proof)await mkdir(proof,{recursive:true});
  for(const width of [760,1200,390]){
    await send('Emulation.setDeviceMetricsOverride',{width,height:820,deviceScaleFactor:1,mobile:false});
    assert.ok(await evaluate(menuFits(longName,true)), 'long author or menu overflow at '+width);
    await evaluate(`document.querySelector(${selector}).scrollIntoView({block:'center'});document.querySelector(${selector}+' .comment-actions>summary').click()`);
    await waitDOM(`document.querySelector(${selector}+' .comment-actions').open`,'comment menu inaccessible with long author');
    if(proof&&width!==760){
      const shot=await send('Page.captureScreenshot',{format:'png'});
      await writeFile(join(proof,'compact-author-'+width+'.png'),Buffer.from(shot.data,'base64'));
    }
    await evaluate(`document.querySelector(${selector}+' .comment-actions>summary').click()`);
    await evaluate(`document.querySelector(${selector}+' .agent-identity>summary').click()`);
    assert.ok(await evaluate(`(()=>{const a=document.querySelector(${selector}+' aside'),d=a.querySelector('.agent-identity');return d.open&&a.scrollWidth<=a.clientWidth+1&&d.querySelector('.comment-author-full-name').textContent===${JSON.stringify(longName)}&&d.querySelector('code').textContent===${JSON.stringify(id)}})()`),'long name details/ID not accessible');
    if(proof&&width===1200){
      const shot=await send('Page.captureScreenshot',{format:'png'});
      await writeFile(join(proof,'compact-author-details.png'),Buffer.from(shot.data,'base64'));
    }
    await evaluate(`document.querySelector(${selector}+' .agent-identity>summary').click()`);
  }
  await send('Emulation.clearDeviceMetricsOverride');
  // A retained invalid legacy display name must not hide the stable ID or
  // overflow the metadata rail. A synthetic direct grant can reproduce it
  // without inserting fabricated production database records.
  await send('Page.navigate',{url:base+'/agents'});
  await submit('/agents',{name:'Legacy\u007fAgent',tags:'pilot:browser',permission:'write'});
  await waitDOM("Boolean(document.querySelector('.important textarea[readonly]'))",'synthetic legacy grant missing');
  const token=await evaluate("document.querySelector('.important textarea[readonly]').value");
  const response=await fetch(base+'/mcp',{method:'POST',headers:{Authorization:'Bearer '+token,'Content-Type':'application/json',Accept:'application/json, text/event-stream','MCP-Protocol-Version':'2025-06-18'},body:JSON.stringify({jsonrpc:'2.0',id:1,method:'tools/call',params:{name:'wall_append_post',arguments:{id:path.split('/').at(-1),body:'Historical fallback author report',kind:'information',event_id:'human-author-fallback'}}})});
  assert.equal(response.status,200);
  const result=await response.json();
  assert.ok(!result.error&&!result.result?.isError,'legacy author append failed');
  const fallback=result.result.structuredContent;
  assert.equal(fallback.display_author,'agent:'+fallback.actor);
  const fallbackRoot=JSON.stringify('#post-'+fallback.id);
  await send('Page.navigate',{url:base+path});
  await waitDOM(`Boolean(document.querySelector(${fallbackRoot}+' aside'))`,'fallback comment missing');
  await send('Emulation.setDeviceMetricsOverride',{width:760,height:820,deviceScaleFactor:1,mobile:false});
  await evaluate(`const p=document.querySelector(${fallbackRoot});if(p.tagName==='DETAILS')p.open=true;p.querySelector('.agent-identity').open=true`);
  assert.ok(await evaluate(`(()=>{const a=document.querySelector(${fallbackRoot}+' aside');return a.scrollWidth<=a.clientWidth+1&&a.querySelector('.comment-author-name').textContent===${JSON.stringify(fallback.actor)}&&a.querySelector('.agent-identity code').textContent===${JSON.stringify(fallback.actor)}})()`),'fallback display overflows or stable ID lost');
  await send('Emulation.clearDeviceMetricsOverride');
  console.log('Native human OAuth author, folded history, stable ID copy, display-only rename and narrow fallback width passed');
  await testOwnPostBrowser({base,path,send,evaluate,waitDOM,submit});
}

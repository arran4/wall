import assert from 'node:assert/strict';

export async function testStagedAttachmentsBrowser({base,send,evaluate,waitDOM}) {
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete' && document.querySelector('form[action=\\\"/cards\\\"] .chip-editor')",'staged capture form missing');
  // A scaled client threshold exercises the same multi-request path without
  // spending CI bandwidth on megabytes of synthetic padding.
  const attach=async (selector,prefix,body)=>{
    await evaluate(`(()=>{const f=document.querySelector(${JSON.stringify(selector)});
      f.dataset.directTransferBytes='65536';
      if(f.elements.body){f.elements.body.value=${JSON.stringify(body)};f.elements.body.setSelectionRange(f.elements.body.value.length,f.elements.body.value.length);}
      if(f.elements.reply_disposition){((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));f.elements.reply_disposition.value='unchanged';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='stay';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));}
      if(f.querySelector('[data-capture-files]'))f.querySelector('[data-capture-files]').open=true;
      const area=f.querySelector('[data-attachment-drop]'),hint=area.querySelector('.attachment-hint'),picker=f.elements.attachment;
      const style=getComputedStyle(hint),box=area.getBoundingClientRect();
      if(!area.contains(picker)||style.fontStyle!=='italic'||Number(style.fontWeight)>=600||box.width<=0||box.height<=0)throw Error('attachment hint not inside visible picker or not italic');
      const dt=new DataTransfer();
      dt.items.add(new File(['A'.repeat(90000)],${JSON.stringify(prefix+'-a.log')},{type:'text/plain'}));
      if(hint.dispatchEvent(new DragEvent('dragover',{dataTransfer:dt,bubbles:true,cancelable:true})))throw Error('attachment hint is not a drop target');
      if(hint.dispatchEvent(new DragEvent('drop',{dataTransfer:dt,bubbles:true,cancelable:true})))throw Error('attachment hint drop not handled');
      const pasted=new DataTransfer();
      pasted.items.add(new File(['B'.repeat(90000)],${JSON.stringify(prefix+'-b.log')},{type:'text/plain'}));
      picker.focus();
      if(picker.dispatchEvent(new ClipboardEvent('paste',{clipboardData:pasted,bubbles:true,cancelable:true})))throw Error('attachment picker paste not handled');
      window.stagedNativeCalls=[];const original=window.stagedNativeFetch||window.fetch;window.stagedNativeFetch=original;window.fetch=async (...args)=>{
        const r=await original(...args);const url=String(args[0]);
        if(url.includes('/attachment-staging/')||args[1]?.headers?.['X-Wall-Staged']==='1')window.stagedNativeCalls.push({url,status:r.status});
        return r;
      };
      return true;
    })()`);
    await waitDOM(`document.querySelector(${JSON.stringify(selector)})?.querySelectorAll('[data-staged-files] li').length===2`,'staged files not selected');
    await evaluate(`document.querySelector(${JSON.stringify(selector)}).requestSubmit()`);
  };
  const check=async (prefix)=>{
    const calls=await evaluate('window.stagedNativeCalls');
    assert.equal(calls.filter(c=>c.url.endsWith('/begin')&&c.status===200).length,2,'two stage reservations');
    assert.equal(calls.filter(c=>c.url.includes('/chunk?')&&c.status===200).length,2,'two staged chunks');
    assert.equal(calls.filter(c=>c.status===204).length,1,'one final save receipt');
    for(const [suffix,char] of [['a','A'],['b','B']]){
      const name=prefix+'-'+suffix+'.log';
      const result=await send('Runtime.evaluate',{expression:`(async()=>{const a=[...document.querySelectorAll('a[href^="/attachments/"]')].find(a=>a.textContent.includes(${JSON.stringify(name)}));if(!a)throw Error('missing attachment '+${JSON.stringify(name)});const r=await fetch(a.href);return {status:r.status,exact:(await r.text())===${JSON.stringify(char)}.repeat(90000)}})()`,awaitPromise:true,returnByValue:true});
      assert.deepEqual(result.result.value,{status:200,exact:true},'exact bytes '+name);
    }
  };
  await evaluate("document.querySelector('form[action=\\\"/cards\\\"]').closest('details').open=true");
  await attach('form[action="/cards"]','staged-capture','Staged browser fixture');
  await waitDOM("location.pathname.startsWith('/cards/') && document.querySelector('h1')?.textContent==='Staged browser fixture' && document.body.textContent.includes('staged-capture-b.log')",'staged capture not saved');
  await check('staged-capture');
  await attach('#reply form','staged-reply','Staged browser reply');
  await waitDOM("document.querySelector('.thread')?.textContent.includes('Staged browser reply') && document.querySelector('.thread')?.textContent.includes('staged-reply-b.log')",'staged reply not saved');
  await check('staged-reply');
  const posts=await evaluate("document.querySelectorAll('[data-wall-frame=thread] .post').length");
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent.startsWith('Attachments (')).click()");
  await waitDOM("location.search.includes('tab=evidence') && document.querySelector('[data-card-evidence]')",'staged evidence tab missing');
  await evaluate("document.querySelector('[data-card-evidence] details[data-dialog-editor] summary').click()");
  await waitDOM("document.querySelector('.wall-editor-dialog:modal form[data-evidence-upload]')",'staged evidence modal missing');
  await attach('form[data-evidence-upload]','staged-evidence','');
  await waitDOM("!document.querySelector('.wall-editor-dialog') && document.querySelector('.evidence-list')?.textContent.includes('staged-evidence-b.log')",'staged evidence not saved');
  await check('staged-evidence');
  await evaluate("Array.from(document.querySelectorAll('.card-tabs a')).find(a=>a.textContent==='Comments').click()");
  await waitDOM("document.querySelector('[data-wall-frame=thread]') && document.querySelector('#reply')",'discussion missing after staged evidence');
  assert.equal(await evaluate("document.querySelectorAll('[data-wall-frame=thread] .post').length"),posts,'staged evidence created an unwanted comment');
  console.log('Native staged capture, reply and evidence each committed two separate chunks and exact downloads');
}

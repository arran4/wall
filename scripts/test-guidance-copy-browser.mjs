import assert from 'node:assert/strict';

export async function testEffectiveGuidanceCopy({base,path,send,evaluate,waitDOM,submit}){
 await send('Page.navigate',{url:base+'/guidance'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('[data-effective-guidance] [data-post-copy]')",'copyable guidance missing');
 const existing=await evaluate("document.querySelector('[data-effective-guidance] [data-post-text]').textContent");
 const prior=await evaluate("document.querySelector('textarea[name=body]').value");
 const builtIn=prior&&existing.endsWith('\n\n'+prior)?existing.slice(0,-prior.length-2):existing;
 assert.ok(builtIn.includes('ActionFor(me)')&&builtIn.includes('never closes the card or changes the next actor'));
 const synthetic="Literal <script>never</script>\n\n`code`\n> quote syntax\n";
 await evaluate(`(()=>{const form=document.querySelector('textarea[name=body]').form;form.elements.body.value=${JSON.stringify(synthetic)};form.requestSubmit();return true})()`);
 await waitDOM("document.querySelector('[data-effective-guidance] [data-post-text]')?.textContent.includes('Literal <script>never</script>')",'shared literal guidance not rendered');
 assert.equal(await evaluate("document.querySelector('[data-effective-guidance] [data-post-text]').textContent"),builtIn+"\n\n"+synthetic);
 assert.ok(await evaluate("!document.querySelector('[data-effective-guidance] script')"));
 await evaluate("(()=>{window.guidanceCopied=null;Object.defineProperty(navigator,'clipboard',{configurable:true,value:{writeText:async v=>{window.guidanceCopied=v}}});document.querySelector('[data-effective-guidance] [data-post-copy]').click();return true})()");
 await waitDOM("window.guidanceCopied!==null&&document.querySelector('[data-effective-guidance] [data-post-copy]').textContent==='Copied'",'guidance copy affordance failed');
 assert.equal(await evaluate('window.guidanceCopied'),builtIn+"\n\n"+synthetic);
 if(path){await send('Page.navigate',{url:base+path});await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'&&document.querySelector('#reply')",'guidance copy return failed');}
 console.log('Native effective guidance exact text and existing copy affordance passed');
}

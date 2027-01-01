import assert from 'node:assert/strict';

export async function testNavigationContextBrowser({base,send,evaluate,waitDOM,submit}){
 const ids={};
 for(const suffix of ['A','B','C']){
  const title='Navigation context fixture '+suffix;
  await send('Page.navigate',{url:base+'/'});
  await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'navigation capture missing');
  await submit('/cards',{title,body:'Synthetic context only',post_kind:'information'});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify(title),'navigation fixture missing');
  ids[suffix]=await evaluate('location.pathname');
 }
 const queue='/?'+new URLSearchParams({q:'=Text("Navigation context fixture") Status(inbox) OrderBy(title,asc)'});
 await send('Page.navigate',{url:base+queue});
 await waitDOM("document.readyState==='complete'&&document.documentElement.classList.contains('has-post-block-controls')&&document.querySelector('.queue')?.textContent.includes('Navigation context fixture C')",'navigation query missing');
 await evaluate("Array.from(document.querySelectorAll('.queue a[data-nav]')).find(a=>a.textContent==='Navigation context fixture B').click()");
 const next='document.querySelector(\'.footer-actions\')?.dataset.nextUrl';
 await waitDOM(`location.pathname===${JSON.stringify(ids.B)}&&${next}===${JSON.stringify(ids.C)}`,'middle card next not C');
 assert.equal(await evaluate("document.querySelector('#reply').dataset.footerMode"),"reply",'With reply defaults checked');
 assert.ok(await evaluate("(()=>{const c=document.querySelector('[data-with-reply]'),f=document.querySelector('#reply form'),b=document.querySelector('[data-reply-submit]'),n=document.querySelector('.footer-actions');return c.checked&&b.form===f&&Math.abs(b.getBoundingClientRect().top-n.getBoundingClientRect().top)<30&&document.querySelectorAll('[data-with-reply]').length===1})()"),'shared desktop footer and default checkbox');
 await evaluate("document.querySelector('[data-with-reply]').click()");
 assert.ok(await evaluate("!document.querySelector('[data-with-reply]').checked&&document.querySelector('[data-footer-reply-panel]').hidden&&!document.querySelector('[data-options-submit]').hidden&&!document.querySelector('.footer-actions').hidden"),'action-only footer should retain navigation');
 await evaluate("document.querySelector('[data-with-reply]').click()");
 // Keep a live unsent reply intact when changing only its search context.
 await evaluate(`(()=>{const f=document.querySelector('#reply form');window.navigationDraft=f;f.elements.body.value='unsent navigation draft';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));document.querySelector('[data-navigation-context-menu]>summary').click();return true})()`);
 await evaluate("document.querySelector('[data-navigation-context] button[value=reverse]').click()");
 await waitDOM(`location.pathname===${JSON.stringify(ids.B)}&&location.search===''&&${next}===${JSON.stringify(ids.A)}&&document.querySelector('[data-navigation-context] textarea').value.includes('OrderBy(title,desc)')`,'reverse failed to apply visible query and predecessor');
 assert.equal(await evaluate("document.querySelector('#reply form')===window.navigationDraft&&window.navigationDraft.elements.body.value==='unsent navigation draft'"),true,'reversal replaced draft');
 assert.equal(await evaluate("window.navigationDraft.elements.origin.value===document.querySelector('main').dataset.origin"),true,'retained reply navigation context stale');
 const origin=await evaluate("document.querySelector('main').dataset.origin");
 await evaluate("document.querySelector('[data-navigation-context-menu]>summary').click();document.querySelector('[data-navigation-context] textarea').value='=invalid(';");
 await evaluate("document.querySelector('[data-navigation-context] button[value=apply]').click()");
 await waitDOM("!document.querySelector('[data-navigation-context-error]').hidden",'invalid query error absent');
 assert.equal(await evaluate("document.querySelector('main').dataset.origin"),origin,'failed search replaced context');
 assert.equal(await evaluate("document.querySelector('[data-navigation-context] textarea').value"),'=invalid(','failed edit discarded');
 await evaluate("document.querySelector('[data-navigation-context] textarea').value='=Text(\"Navigation context fixture C\") OrderBy(title,asc)';document.querySelector('[data-navigation-context] button[value=reset]').click()");
 await waitDOM(`${next}===${JSON.stringify(ids.C)}&&document.querySelector('[data-navigation-context-menu]').textContent.includes('Next starts from the first eligible match')`,'outside reset did not start at first eligible card');
 assert.equal(await evaluate("location.pathname"),ids.B);
 const back=await evaluate("document.querySelector('nav[data-wall-frame=breadcrumb] a').getAttribute('href')");
 assert.match(new URL(back,base).searchParams.get('q'),/Navigation context fixture C/);
 // Preserve browser's real visit history; in-card query edits replace current
 // history state, not add virtual preceding card visits.
 await evaluate("document.querySelector('#reply form').elements.body.value='';document.querySelector('#reply form').elements.body.dispatchEvent(new Event('input',{bubbles:true}));");
 console.log('Navigation context browser reversal, same-card draft, reset, clean URL passed');
}

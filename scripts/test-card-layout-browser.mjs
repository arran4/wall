import assert from 'node:assert/strict';
import {mkdir,writeFile} from 'node:fs/promises';
import {join} from 'node:path';

export async function testCardLayout({base,send,evaluate,waitDOM,submit}) {
 const viewport={width:1280,height:900,deviceScaleFactor:1,mobile:false};
 await send('Emulation.setDeviceMetricsOverride',viewport);
 await send('Page.navigate',{url:base+'/settings/timezone'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/settings/timezone\"]')",'short settings page missing');
 const short=await evaluate("({footer:document.querySelector('body>footer').getBoundingClientRect().bottom,height:innerHeight,scroll:document.documentElement.scrollHeight})");
 assert.ok(Math.abs(short.footer-short.height)<2&&short.scroll===short.height,JSON.stringify(short));
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'layout capture missing');
 await evaluate("document.querySelector('form[action=\"/cards\"]').closest('details').open=true");
 await submit('/cards',{title:'Sticky layout fixture',body:Array(80).fill('Synthetic comment paragraph for scroll measurement.').join('\n\n'),post_kind:'action'});
 await waitDOM("document.querySelector('.card-header h1')?.textContent==='Sticky layout fixture'&&document.querySelector('main[data-card-sticky]')",'sticky card context not enabled');
 const initial=await evaluate("({footer:document.querySelector('body>footer').getBoundingClientRect().top,height:innerHeight,body:document.documentElement.scrollHeight})");
 assert.ok(initial.footer>initial.height&&initial.body>initial.height,JSON.stringify(initial));
 await evaluate("window.scrollTo(0,650);true");
 await waitDOM("scrollY>600&&Math.abs(document.querySelector('.card-header').getBoundingClientRect().top)<2&&Math.abs(document.querySelector('.card-tabs').getBoundingClientRect().top-document.querySelector('.card-header').getBoundingClientRect().bottom)<2",'card heading/tabs not sticky together');
 const scroll=await evaluate("({header:document.querySelector('.card-header').getBoundingClientRect().height,tabs:document.querySelector('.card-tabs').getBoundingClientRect().height,viewport:innerHeight})");
 assert.ok(scroll.header+scroll.tabs<=scroll.viewport*.4,JSON.stringify(scroll));
 await evaluate("document.querySelector('.card-actions-menu>summary').click()");
 assert.ok(await evaluate("document.querySelector('.card-actions-menu').open&&document.querySelector('.card-actions-menu>div').getBoundingClientRect().bottom>document.querySelector('.card-tabs').getBoundingClientRect().bottom"),'sticky actions menu not accessible');
 await evaluate("document.querySelector('.card-actions-menu>summary').click()");
 await send('Emulation.setDeviceMetricsOverride',{...viewport,width:390,height:340});
 await waitDOM("!document.querySelector('main[data-card-sticky]')",'small viewport obscured by large pinned header');
 await send('Emulation.clearDeviceMetricsOverride');
 await testWideCardLayout({base,send,evaluate,waitDOM,submit});
 console.log('Native card layout: footer bottom and natural document flow, sticky heading/tabs/actions, low-height fallback passed');
}


// Test the actual rendered card and the same route transition the user uses.
// The wide card gains space, not the prose or unrelated application views.
async function testWideCardLayout({base,send,evaluate,waitDOM,submit}){
 const viewport={width:1280,height:960,deviceScaleFactor:1,mobile:false};
 await send('Emulation.setDeviceMetricsOverride',viewport);
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'wide card capture missing');
 await evaluate("document.querySelector('form[action=\"/cards\"]').closest('details').open=true");
 const paragraph='A deployment review should make the significant information easy to scan, while preserving the details needed for verification. Capturing reproducible evidence and recording the actual outcome reduces handoffs and keeps a work queue useful. ';
 const body=paragraph.repeat(4)+'\n\n| Component | Candidate revision | Platform | Validation | Details |\n|---|---|---|---|---|\n| Render engine | 589d46a13d27b51ca1c12cb3bbf4c454 | Linux x86-64 | Complete | Exact source and generated assets checked |\n| Browser | 12fdabe813ffa6a84412b110472b8d81 | Linux arm64 | Complete | Desktop and mobile viewport checked |\n\n```sh\n'+'echo '+ 'very-long-command-argument-'.repeat(14)+'\n```';
 await submit('/cards',{title:'Responsive discussion fixture',body,post_kind:'action'});
 await waitDOM("document.querySelector('.card-header h1')?.textContent==='Responsive discussion fixture'&&document.querySelector('.markdown-table-scroll')&&document.querySelector('.post-block')",'wide card content missing');
 const read=()=>evaluate(`(()=>{
  const q=s=>document.querySelector(s), w=e=>Math.round(e.getBoundingClientRect().width);
  const main=q('main'), p=q('.post-body>p'), table=q('.markdown-table-scroll'), block=q('.post-block');
  return {main:w(main),header:w(q('body>header')),footer:w(q('body>footer')),tabs:w(q('.card-tabs')),
   prose:w(p),rootFont:parseFloat(getComputedStyle(document.documentElement).fontSize),table:w(table),code:w(block),page:document.documentElement.scrollWidth,client:document.documentElement.clientWidth};
 })()`);
 const standard=await read();
 assert.equal(standard.main,1100);
 const proof=process.env.WALL_WIDE_CARD_SCREENSHOT_DIR;
 if(proof)await mkdir(proof,{recursive:true});
 const shot=async name=>{
  if(!proof)return;
  await evaluate('window.scrollTo(0,0);true');
  const capture=await send('Page.captureScreenshot',{format:'png'});
  await writeFile(join(proof,name+'.png'),Buffer.from(capture.data,'base64'));
 };
 await shot('standard-1280');
 const measurements=[];
 for(const width of [1920,3840]){
  await send('Emulation.setDeviceMetricsOverride',{...viewport,width});
  await waitDOM('innerWidth==='+width,'wide viewport not applied');
  const size=await read();
  measurements.push(size);
  assert.ok(size.main>=1500&&size.main<=1800&&size.header===size.main&&size.footer===size.main&&size.tabs===size.main-24,JSON.stringify(size));
  assert.ok(size.table>standard.table+300&&size.code>standard.code+300&&size.prose<size.table&&size.prose<=standard.prose+20&&size.prose<=size.rootFont*54+1,JSON.stringify({standard,size}));
  assert.equal(size.page,size.client,JSON.stringify(size));
  await shot('wide-'+width);
 }
 assert.ok(measurements[1].main>measurements[0].main);
 // The available system font differs across platforms. Simulate wider glyphs
 // to exercise the independent rem cap as well as the ch reading measure.
 await evaluate("document.querySelector('.post-body>p').style.fontFamily='monospace';document.querySelector('.post-body>p').style.fontSize='20px';true");
 const wideGlyphs=await read();
 assert.ok(wideGlyphs.prose<=wideGlyphs.rootFont*54+1&&wideGlyphs.prose<wideGlyphs.table,JSON.stringify(wideGlyphs));
 await evaluate("document.querySelector('.post-body>p').removeAttribute('style');true");
 await send('Emulation.setDeviceMetricsOverride',{...viewport,width:390,height:844});
 await waitDOM('innerWidth===390','phone viewport not applied');
 const phone=await read();
 assert.ok(phone.main===phone.client&&phone.page===phone.client&&phone.prose<=phone.main&&phone.table<=phone.main&&phone.code<=phone.main,JSON.stringify(phone));
 await shot('phone-390');
 await send('Emulation.setDeviceMetricsOverride',{...viewport,width:1920});
 await evaluate("document.querySelector('body>header a[data-queue-return-link]').click()");
 await waitDOM("location.pathname==='/'&&document.querySelector('form[action=\"/cards\"]')",'back to queue failed');
 assert.equal(await evaluate("Math.round(document.querySelector('main').getBoundingClientRect().width)"),1100,'wide card CSS leaked into the queue');
 assert.equal(await evaluate("Math.round(document.querySelector('body>header').getBoundingClientRect().width)"),1100,'wide card CSS leaked into the queue header');
 await send('Emulation.clearDeviceMetricsOverride');
 console.log('Native responsive card widths:',JSON.stringify({standard,wide:measurements,phone}));
}

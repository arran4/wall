import assert from 'node:assert/strict';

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
 console.log('Native card layout: footer bottom and natural document flow, sticky heading/tabs/actions, low-height fallback passed');
}

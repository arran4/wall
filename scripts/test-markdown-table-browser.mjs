import assert from 'node:assert/strict';

export async function testMarkdownTable({base,send,evaluate,waitDOM,submit}) {
 const viewport={width:1280,height:900,deviceScaleFactor:1,mobile:false};
 await send('Emulation.setDeviceMetricsOverride',viewport);
 await send('Page.navigate',{url:base+'/'});
 await waitDOM("document.readyState==='complete'&&document.querySelector('form[action=\"/cards\"]')",'Markdown capture missing');
 const body='| # | Package name | Build status |\n|---|---|---|\n| 1 | native package | waiting for review |\n| 2 | secondary package | successfully completed |\n\n| # | Long text |\n|---|---|\n| 3 | '+ 'unbreakableidentifier'.repeat(30)+' |';
 await evaluate("document.querySelector('form[action=\"/cards\"]').closest('details').open=true");
 await submit('/cards',{title:'Markdown layout fixture',body,post_kind:'action'});
 await waitDOM("document.querySelector('.card-header h1')?.textContent==='Markdown layout fixture'&&document.querySelectorAll('.markdown-body table').length===2",'rendered tables missing');
 const dims=await evaluate("(()=>{const t=document.querySelector('.markdown-body table'),cells=t.rows[1].cells;return {index:cells[0].getBoundingClientRect().width,second:cells[1].getBoundingClientRect().width,third:cells[2].getBoundingClientRect().width,weight:getComputedStyle(cells[0]).fontWeight}})()");
 assert.ok(dims.index<dims.second&&dims.index<dims.third&&dims.weight==='400',JSON.stringify(dims));
 await send('Emulation.setDeviceMetricsOverride',{...viewport,width:400,height:800});
 const narrow=await evaluate("(()=>{const t=document.querySelectorAll('.markdown-body table')[1];return {table:t.clientWidth,scroll:t.scrollWidth,page:document.documentElement.scrollWidth,viewport:innerWidth}})()");
 assert.ok(narrow.scroll>narrow.table&&narrow.page===narrow.viewport,JSON.stringify(narrow));
 await send('Emulation.clearDeviceMetricsOverride');
 console.log('Native Markdown tables: natural first column, oversized identifier scroll confined to table passed');
}

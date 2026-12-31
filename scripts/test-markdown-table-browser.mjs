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
 await waitDOM("innerWidth===400&&document.querySelectorAll('.markdown-body .markdown-table-scroll').length===2",'narrow Markdown scroll regions missing');
 const narrow=await evaluate(`(()=>{
  const boxes=[...document.querySelectorAll('.markdown-body .markdown-table-scroll')],box=boxes[1],table=box.querySelector('table');
  const viewport=innerWidth,clientWidth=document.documentElement.clientWidth,page=document.documentElement.scrollWidth,rect=box.getBoundingClientRect();
  const dimensions={table:box.clientWidth,scroll:box.scrollWidth,actualTable:table.getBoundingClientRect().width,page,viewport,clientWidth,boxRight:rect.right};
  // Diagnose any remaining non-table offender without clipping the page or
  // weakening the full-width assertion. Compare against the same page with
  // only the table regions temporarily removed from layout.
  const clipped=e=>boxes.some(b=>b!==e&&b.contains(e));
  dimensions.outside=[...document.querySelectorAll('body *')].filter(e=>!clipped(e)).map(e=>({e,r:e.getBoundingClientRect()})).filter(({r})=>r.width>0&&r.height>0&&r.right>clientWidth+1).slice(0,12).map(({e,r})=>({tag:e.tagName,class:e.className,id:e.id,right:Math.round(r.right)}));
  for(const b of boxes)b.style.display='none';
  dimensions.withoutTables=document.documentElement.scrollWidth;
  dimensions.withoutTablesClientWidth=document.documentElement.clientWidth;
  for(const b of boxes)b.style.removeProperty('display');
  return dimensions;
 })()`);
 assert.ok(narrow.scroll>narrow.table&&narrow.actualTable>narrow.table&&narrow.viewport===400&&narrow.boxRight<=narrow.clientWidth&&narrow.page===narrow.clientWidth&&narrow.withoutTables===narrow.withoutTablesClientWidth&&narrow.outside.length===0,JSON.stringify(narrow));
 await send('Emulation.clearDeviceMetricsOverride');
 console.log('Native Markdown tables: natural first column, oversized identifier scroll confined to table passed');
}

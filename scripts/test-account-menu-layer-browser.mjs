import assert from "node:assert/strict";

// Exercise actual pointer hit testing rather than programmatic .click().
// The sticky card layers must not paint above the account dropdown.
export async function testAccountMenuLayer({base,path,send,evaluate,waitDOM,submit}){
 await send("Page.navigate",{url:base+"/"});
 await waitDOM("document.querySelector('form[action=\"/cards\"]')","account-menu fixture capture missing");
 await submit("/cards",{title:"Account menu overlap fixture",body:"Synthetic card paragraph.\n\n".repeat(80),post_kind:"information"});
 await waitDOM("document.querySelector('h1')?.textContent==='Account menu overlap fixture'","account-menu fixture missing");
 const cardPath=await evaluate("location.pathname");
 await send("Emulation.setDeviceMetricsOverride",{width:1100,height:900,deviceScaleFactor:1,mobile:false});
 const click=async({x,y})=>{
  await send("Input.dispatchMouseEvent",{type:"mouseMoved",x,y});
  await send("Input.dispatchMouseEvent",{type:"mousePressed",x,y,button:"left",clickCount:1});
  await send("Input.dispatchMouseEvent",{type:"mouseReleased",x,y,button:"left",clickCount:1});
 };
 const open=async()=>{
  await waitDOM("document.querySelector('main[data-card-sticky]')&&document.querySelector('.account-menu>summary')","sticky card fixture not ready");
  const point=await evaluate("(()=>{const r=document.querySelector('.account-menu>summary').getBoundingClientRect();return {x:r.left+r.width/2,y:r.top+r.height/2}})()");
  await click(point);
  await waitDOM("document.querySelector('.account-menu').open","account dropdown failed to open through pointer");
 };
 const overlaps=()=>evaluate(`(()=>{
  const menu=document.querySelector(".account-options"),m=menu.getBoundingClientRect(),links=[...menu.querySelectorAll("a[href]")];
  return [".card-header",".card-tabs"].map(selector=>{
   const chrome=document.querySelector(selector).getBoundingClientRect(),points=[];
   for(const a of links){
    const r=a.getBoundingClientRect(),left=Math.max(r.left,m.left,chrome.left,0),right=Math.min(r.right,m.right,chrome.right,innerWidth),top=Math.max(r.top,m.top,chrome.top,0),bottom=Math.min(r.bottom,m.bottom,chrome.bottom,innerHeight);
    if(right-left<4||bottom-top<4)continue;
    const x=(left+right)/2,y=(top+bottom)/2,hit=document.elementFromPoint(x,y);
    points.push({x,y,hit:a.contains(hit),href:a.getAttribute("href")});
   }
   return {selector,points};
  });
 })()`);
 const assertOverlap=async()=>{
  const groups=await overlaps();
  for(const g of groups){
   assert.ok(g.points.length>0,"fixture did not overlap "+g.selector);
   assert.ok(g.points.every(p=>p.hit),"account menu link obscured by "+g.selector);
  }
  return groups;
 };
 try{
  await open();await assertOverlap();
  await send("Input.dispatchKeyEvent",{type:"keyDown",key:"Escape",code:"Escape",windowsVirtualKeyCode:27});
  await send("Input.dispatchKeyEvent",{type:"keyUp",key:"Escape",code:"Escape",windowsVirtualKeyCode:27});
  await waitDOM("!document.querySelector('.account-menu').open","Escape did not dismiss menu");
  await evaluate("window.scrollTo(0,20)");
  await waitDOM("window.scrollY>=15","card did not scroll");
  await open();
  const groups=await assertOverlap(),target=groups.flatMap(g=>g.points).find(p=>p.href?.startsWith("/settings")||p.href==="/groups"||p.href==="/projects");
  assert.ok(target,"no safe settings link overlapped the card chrome");
  await click(target);
  await waitDOM("location.pathname==="+JSON.stringify(new URL(target.href,base).pathname)+"&&!document.querySelector('.account-menu').open","pointer click on overlapping settings link did not navigate");
 }finally{
  await send("Emulation.clearDeviceMetricsOverride");
  await send("Page.navigate",{url:base+path});
  await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'","account-menu fixture restore failed");
 }
 console.log("Native account dropdown remains above header and tabs at top and after scroll; overlapping link receives real pointer input");
}

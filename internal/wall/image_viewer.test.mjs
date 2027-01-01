import assert from "node:assert/strict";
import {test} from "node:test";
import {attachmentImageURL,zoomAround,measurePointers,quarterTurn,fitImageScale,restoreViewerFocus} from "./templates/image-viewer.mjs";
test("accepts only same-origin attachment image endpoints",()=>{
 const origin="https://wall.example.test",id="0123456789abcdef0123456789abcdef";
 assert.equal(attachmentImageURL("/images/"+id,origin)?.origin,origin);
 assert.equal(attachmentImageURL("/attachments/"+id,origin)?.pathname,"/attachments/"+id);
 for(const raw of ["https://foreign.example/images/"+id,"//foreign.example/images/"+id,"/images/"+id+"?download=1","data:image/png;base64,xx","/unrelated"])assert.equal(attachmentImageURL(raw,origin),null);
});
test("zoom preserves the anchor and clamps scale",()=>{
 assert.deepEqual(zoomAround(1,0,0,2,20,30),{scale:2,x:-20,y:-30});
 assert.equal(zoomAround(32,1,2,2).scale,32);
 assert.equal(zoomAround(.01,1,2,.5).scale,.01);
});
test("pinch measurement uses midpoint and distance",()=>{
 const points=new Map([[1,{x:1,y:1}],[2,{x:7,y:9}]]);
 assert.deepEqual(measurePointers(points),{x:4,y:5,d:10});
});

test("quarter turns normalize and fit dimensions follow displayed orientation",()=>{
 assert.equal(quarterTurn(0,-1),3);
 assert.equal(quarterTurn(3,1),0);
 assert.equal(quarterTurn(3,5),0);
 assert.equal(fitImageScale(200,100,400,100,0),.5);
 assert.equal(fitImageScale(200,100,400,100,1),.25);
 assert.equal(fitImageScale(200,100,100,400,1),.5);
 assert.equal(fitImageScale(1800,1400,662,936),1400/936);
 assert.equal(fitImageScale(1800,1400,662,936,1),1800/936);
 assert.equal(fitImageScale(400,800,662,936),400/662);
 assert.equal(fitImageScale(1800,1400,1,1),32);
 assert.equal(fitImageScale(0,0,662,936),1);
});

test("a queued viewer close only restores lost focus, not a new editor selection or reopened viewer",()=>{
 let focused=[];
 const trigger={isConnected:true,focus:()=>focused.push("trigger")},brand={isConnected:true,focus:()=>focused.push("brand")},input={isConnected:true};
 const body={isConnected:true},dialog={open:false,contains:()=>false};
 const doc={activeElement:input,body,querySelector:()=>brand};
 assert.equal(restoreViewerFocus(doc,dialog,trigger),false);
 assert.deepEqual(focused,[]);
 doc.activeElement=body;
 dialog.open=true;
 assert.equal(restoreViewerFocus(doc,dialog,trigger),false);
 dialog.open=false;
 assert.equal(restoreViewerFocus(doc,dialog,trigger),true);
 assert.deepEqual(focused,["trigger"]);
 trigger.isConnected=false;
 assert.equal(restoreViewerFocus(doc,dialog,trigger),true);
 assert.deepEqual(focused,["trigger","brand"]);
});

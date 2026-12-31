import {test} from "node:test";
import assert from "node:assert/strict";
import {protectedDOM,installVersionReload} from "./templates/version-reload.mjs";

const cleanDoc=()=>({
 visibilityState:"visible",activeElement:null,
 getSelection:()=>({isCollapsed:true}),querySelector:()=>null,querySelectorAll:()=>[],addEventListener:()=>{},
});
test("focused controls, selected text, dialog and changed search are local work",()=>{
 const doc=cleanDoc();
 assert.equal(protectedDOM(doc),false);
 doc.activeElement={matches:()=>true};assert.equal(protectedDOM(doc),true);
 doc.activeElement=null;doc.getSelection=()=>({isCollapsed:false});assert.equal(protectedDOM(doc),true);
 doc.getSelection=()=>({isCollapsed:true});doc.querySelector=()=>({});assert.equal(protectedDOM(doc),true);
 doc.querySelector=()=>null;doc.querySelectorAll=()=>[{value:"draft",defaultValue:"old"}];assert.equal(protectedDOM(doc),true);
});
test("offline, no version header, or same version never reload; mismatched clean page reloads only once",async()=>{
 let reply=()=>Promise.reject(Error("offline")),reloads=0;
 const controller=installVersionReload({version:"v0.1.2",protectedState:()=>false,doc:cleanDoc(),request:(...args)=>{assert.deepEqual(args,["/healthz",{cache:"no-store",credentials:"omit",redirect:"error"}]);return reply()},reload:()=>reloads++});
 await controller.check();
 for(const version of [null,"v0.1.2"]){
  reply=()=>Promise.resolve({ok:true,headers:{get:()=>version}});
  await controller.check();assert.equal(reloads,0);assert.equal(controller.pending(),false);
 }
 reply=()=>Promise.resolve({ok:true,headers:{get:()=>"v0.1.3"}});
 await controller.check();await controller.check();controller.tryReload();
 assert.equal(reloads,1);
});
test("mismatched protected page waits until safe",async()=>{
 const doc=cleanDoc(),node=()=>({setAttribute(){},addEventListener(){},append(){}});let notice;
 doc.getElementById=()=>notice;doc.createElement=node;doc.querySelector=()=>({after(n){notice=n}});
 let editing=true,reloads=0;
 const controller=installVersionReload({version:"old",protectedState:()=>editing,doc,request:async()=>({ok:true,headers:{get:()=>"new"}}),reload:()=>reloads++});
 await controller.check();
 assert.equal(controller.pending(),true);assert.ok(notice);assert.equal(reloads,0);
 controller.tryReload();assert.equal(reloads,0);
 editing=false;assert.equal(controller.tryReload(),true);assert.equal(reloads,1);
});

test("a cancelled manual reload can be attempted again without losing the pending notice",async t=>{
 t.mock.timers.enable({apis:["setTimeout","setInterval"]});
 const doc=cleanDoc();let notice,click,reloads=0,editing=true;
 const node=()=>({setAttribute(){},addEventListener(type,fn){if(type==="click")click=fn},append(){}});
 doc.getElementById=()=>notice;doc.createElement=node;doc.querySelector=()=>({after(n){notice=n}});
 const original=globalThis.confirm;globalThis.confirm=()=>true;
 try{
  const controller=installVersionReload({version:"old",protectedState:()=>editing,doc,request:async()=>({ok:true,headers:{get:()=>"new"}}),reload:()=>reloads++});
  await controller.check();
  assert.equal(controller.pending(),true);
  click();assert.equal(reloads,1);
  click();assert.equal(reloads,1,"double click should not request another reload");
  // The fake reload leaves this document alive, modeling cancellation of
  // the native beforeunload warning, and the draft remains protected.
  t.mock.timers.tick(1000);
  assert.equal(reloads,1);
  click();assert.equal(reloads,2,"cancelled reload must allow another attempt");
  t.mock.timers.tick(1000);
  editing=false;assert.equal(controller.tryReload(),true);assert.equal(reloads,3);
 }finally{globalThis.confirm=original;t.mock.timers.reset()}
});

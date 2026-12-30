import test from 'node:test';
import assert from 'node:assert/strict';
import {installShortcutEditor} from './templates/shortcut-editor.mjs';

// The native browser suite exercises the real DOM and real server. Keep a
// deterministic event-order regression here too, with a held async response
// and a simulated queued close from the previous modal session.
function fixture(){
 const handlers=new Map(),focused=[];
 const node=()=>({textContent:"",children:[],append(...nodes){this.children.push(...nodes)},replaceChildren(){this.children=[]},focus(){focused.push(this)}});
 const loadConfirm=node(),loadClose=node(),previewClose=node(),loadMessage=node(),loadRows=node(),previewMessage=node(),previewCards=node();
 const dialog=(id,fields)=>({id,open:false,showModal(){this.open=true},close(){this.open=false},querySelector(selector){return fields[selector]}});
 const load=dialog("shortcut-load-dialog",{"[data-load-message]":loadMessage,"[data-load-rows]":loadRows,"[data-load-confirm]":loadConfirm,"[data-load-close]":loadClose});
 const preview=dialog("shortcut-preview-dialog",{"[data-preview-message]":previewMessage,"[data-preview-cards]":previewCards,"[data-preview-close]":previewClose});
 const editor={dataset:{settingsPath:"/settings/queue",csrf:"fixture"}};
 const loadForm={matches:s=>s==="form[data-shortcut-load]",querySelector:()=>loadClose};
 const previewForm={isConnected:true,elements:{csrf:{value:"fixture"},query:{value:"query"}}};
 const button=(name,form)=>({name,closest(s){return s.includes("["+name+"]")?this:null},hasAttribute(s){return s===name},focus(){focused.push(this)}});
 const previewTrigger=button("data-shortcut-preview",previewForm);
 previewTrigger.closest=function(s){if(s==="form[data-shortcut-row]")return previewForm;return s.includes("[data-shortcut-preview]")?this:null};
 Object.assign(loadConfirm,button("data-load-confirm",loadForm));
 const doc={addEventListener(type,fn){const list=handlers.get(type)||[];list.push(fn);handlers.set(type,list)},querySelector(s){return {"#shortcut-editor":editor,"#shortcut-load-dialog":load,"#shortcut-preview-dialog":preview}[s]||null},createElement:node};
 installShortcutEditor(doc);
 const fire=(type,target,extra={})=>Promise.all((handlers.get(type)||[]).map(fn=>fn({target,preventDefault(){},stopImmediatePropagation(){},...extra})));
 return {fire,load,preview,loadForm,loadConfirm,loadClose,loadMessage,previewTrigger,previewCards,focused};
}
test("a late old close cannot invalidate a reopened search preview response",async()=>{
 const oldFetch=globalThis.fetch;
 const f=fixture();let resolve;
 globalThis.fetch=()=>new Promise(r=>{resolve=r});
 try{
  const first=f.fire("click",f.previewTrigger);resolve({ok:true,json:async()=>({Count:0,Cards:[]})});await first;
  f.preview.close();await f.fire("close",f.preview);
  const second=f.fire("click",f.previewTrigger);assert.equal(f.preview.open,true);
  await f.fire("close",f.preview); // queued event from previous close
  resolve({ok:true,json:async()=>({Count:1,Cards:[{Title:"new result",Status:"inbox"}]})});
  await second;
  assert.equal(f.previewCards.children.length,1);
  assert.equal(f.previewCards.children[0].textContent,"new result · inbox");
  f.preview.close();await f.fire("close",f.preview);
  assert.equal(f.focused.at(-1),f.previewTrigger);
 }finally{globalThis.fetch=oldFetch}
});
test("a stale old close cannot discard a newly confirmed load plan",async()=>{
 const oldFetch=globalThis.fetch,oldFormData=globalThis.FormData;
 const f=fixture();let previews=0,submitted=null;
 globalThis.FormData=class {get(name){return name==="source"?"pack":""}delete(){}set(){}};
 globalThis.fetch=async(url,options)=>{
  if(String(url).endsWith("/load/preview"))return {ok:true,json:async()=>({Mode:"replace",Token:"preview-"+(++previews),Rows:[{Name:"one",Position:1,Query:""}]})};
  submitted=options.body.get("plan");
  // No fake successful mutation: the browser fixture checks actual apply.
  return {ok:false,clone(){return {json:async()=>({error:"synthetic apply refusal"})}}};
 };
 try{
  await f.fire("submit",f.loadForm);
  f.load.close();await f.fire("close",f.load);
  await f.fire("submit",f.loadForm);
  assert.equal(f.load.open,true);assert.equal(f.loadConfirm.disabled,false);
  await f.fire("close",f.load);
  await f.fire("click",f.loadConfirm);
  assert.equal(submitted,"preview-2");
  assert.equal(f.loadMessage.textContent,"synthetic apply refusal");
 }finally{globalThis.fetch=oldFetch;globalThis.FormData=oldFormData}
});

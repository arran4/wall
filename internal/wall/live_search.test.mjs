import test from 'node:test';
import assert from 'node:assert/strict';
import {isCurrentSearch,isSearchFragment,searchQuery,restoreStartupSearch} from './templates/live-search.mjs';

function request(form,query,generation,from='/') {
 return {form,query:searchQuery(form),generation,from,path:'/?'+searchQuery(form),controller:new AbortController()};
}
test('old success/error, even ABA identical query, cannot qualify as latest search',()=>{
 const form={isConnected:true,elements:{q:{value:'alpha'}}};
 const a=request(form,'alpha',1);
 form.elements.q.value='beta';const b=request(form,'beta',2);
 assert.equal(isCurrentSearch(b,a,2,'/'),false);
 assert.equal(isSearchFragment(b,{generation:a.generation,path:a.path,type:'fragment_error'}),false);
 form.elements.q.value='alpha';const c=request(form,'alpha',3);
 assert.equal(a.path,c.path);
 assert.equal(isSearchFragment(c,{generation:a.generation,path:a.path,type:'fragment'}),false);
 assert.equal(isCurrentSearch(c,c,3,'/'),true);
 assert.equal(isSearchFragment(c,{generation:c.generation,path:c.path,type:'fragment'}),true);
});
test('generation changes immediately, routes, detached forms and cancelled requests are rejected',()=>{
 const form={isConnected:true,elements:{q:{value:'alpha'}}};
 const a=request(form,'alpha',1);
 assert.equal(isCurrentSearch(a,a,2,'/'),false);
 assert.equal(isCurrentSearch(a,a,1,'/groups/one'),false);
 assert.equal(isSearchFragment(a,{generation:1,path:'/groups/one?q=alpha'}),false);
 form.isConnected=false;
 assert.equal(isCurrentSearch(a,a,1,'/'),false);
 form.isConnected=true;a.controller.abort();
 assert.equal(isCurrentSearch(a,a,1,'/'),false);
});

test("all whitelisted fields participate in the same latest identity, not just q",()=>{
 const form={isConnected:true,dataset:{liveSearchFields:"q prefix"},elements:{q:{value:"alpha"},prefix:{value:"project:"},offset:{value:"9"}}};
 const a=request(form,"alpha",1,"/groups");
 assert.equal(searchQuery(form),"q=alpha&prefix=project%3A");
 form.elements.prefix.value="workflow:";
 assert.equal(isCurrentSearch(a,a,1,"/groups"),false);
 const b=request(form,"alpha",2,"/groups");
 assert.equal(isCurrentSearch(b,b,2,"/groups"),true);
 const evidence={isConnected:true,dataset:{liveSearchFields:"tab evidence_q"},elements:{tab:{value:"evidence"},evidence_q:{value:"receipt.pdf"}}};
 assert.equal(searchQuery(evidence),"tab=evidence&evidence_q=receipt.pdf");
 const settings={isConnected:true,dataset:{liveSearchFields:"query"},elements:{query:{value:"=Tag(project:a)"}}};
 const c=request(settings,"",3,"group-one");
 assert.equal(isCurrentSearch(c,c,3,"group-two"),false);
});

test("cold live search keeps actual early input and caret instead of restoring a stale draft",()=>{
 const input={type:"search",value:"Native supplier",defaultValue:"",selectionStart:1,selectionEnd:5};
 const prefix={type:"text",value:"workflow:",defaultValue:""};
 const form={matches:selector=>selector==="form[data-live-search-fields]",dataset:{liveSearchFields:"q prefix"},elements:{q:input,prefix}};
 const actions=[];
 const drafts={saveSearch:(f,route)=>actions.push([route,searchQuery(f)]),restoreSearch:()=>{input.value="stale";input.selectionStart=0}};
 assert.equal(restoreStartupSearch(form,"/groups",drafts),true);
 assert.deepEqual(actions,[["/groups","q=Native+supplier&prefix=workflow%3A"]]);
 assert.equal(input.value,"Native supplier");assert.equal(input.selectionStart,1);assert.equal(input.selectionEnd,5);
});
test("startup leaves untouched, hidden-context-only and unenhanced searches to normal draft restoration",()=>{
 const calls=[];
 const drafts={saveSearch:()=>{throw Error("unexpected early input")},restoreSearch:(f,route)=>calls.push(route)};
 const form={matches:()=>true,dataset:{liveSearchFields:"tab evidence_q"},elements:{tab:{type:"hidden",value:"evidence",defaultValue:"posts"},evidence_q:{type:"search",value:"receipt",defaultValue:"receipt"}}};
 assert.equal(restoreStartupSearch(form,"/cards/x",drafts),false);
 assert.equal(restoreStartupSearch({...form,matches:()=>false,elements:{...form.elements,evidence_q:{type:"search",value:"typed",defaultValue:""}}},"/settings",drafts),false);
 assert.equal(restoreStartupSearch(null,"/",drafts),false);
 assert.deepEqual(calls,["/cards/x","/settings"]);
});

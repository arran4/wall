import test from 'node:test';
import assert from 'node:assert/strict';
import {isCurrentSearch,isSearchFragment} from './templates/live-search.mjs';

function request(form,query,generation,from='/') {
 return {form,query,generation,from,path:'/?'+new URLSearchParams({q:query}),controller:new AbortController()};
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

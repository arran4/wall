import test from "node:test";
import assert from "node:assert/strict";
import {runInNewContext} from "node:vm";
import {nativeDOMCondition} from "../../scripts/native-browser-readiness.mjs";

function fixture() {
 const state={complete:false,controls:false,sockets:[],wall:true,authenticated:true,path:"/cards/a",predicateRuns:0};
 const context={
  document:{
   get readyState(){return state.complete?"complete":"interactive"},
   querySelector:selector=>selector.includes("script")?(state.wall?{}:null):{},
   documentElement:{classList:{contains:()=>state.controls}},
   getElementById:()=>state.authenticated?{}:null
  },
  location:{get pathname(){return state.path}},
  window:{get historyProofSockets(){return state.sockets}},
  markup:()=>{state.predicateRuns++;return true}
 };
 return {state,evaluate:expr=>runInNewContext(expr,context)};
}
test("parsed controls alone cannot pass an enhanced browser interaction predicate",()=>{
 const {state,evaluate}=fixture();
 // Old fixture evaluated only the supplied selector; simulated .click()
 // could target an uninitialized/hidden control before its module installed.
 assert.equal(evaluate("markup()"),true);
 assert.equal(evaluate(nativeDOMCondition("markup()")),false);
 state.complete=true;
 assert.equal(evaluate(nativeDOMCondition("markup()")),false);
 state.controls=true; // imported controls, but Wall origin hydration pending
 assert.equal(evaluate(nativeDOMCondition("markup()")),false);
 assert.equal(state.predicateRuns,1);
 state.sockets.push({readyState:0});
 assert.equal(evaluate(nativeDOMCondition("markup()")),true);
 assert.equal(state.predicateRuns,2);
});
test("native readiness permits non-Wall pages, sign-in, consent and reconnect without waiting for an open socket",()=>{
 const {state,evaluate}=fixture();
 state.complete=true;state.controls=true;state.authenticated=false;
 assert.equal(evaluate(nativeDOMCondition("markup()")),true);
 state.authenticated=true;state.path="/oauth/consent";
 assert.equal(evaluate(nativeDOMCondition("markup()")),true);
 state.path="/cards/a";state.sockets.push({readyState:3});
 assert.equal(evaluate(nativeDOMCondition("markup()")),true);
 state.wall=false;state.controls=false;state.sockets=[];
 assert.equal(evaluate(nativeDOMCondition("markup()")),true);
});
test("only intentional pre-module checks explicitly bypass the enhanced readiness barrier",()=>{
 const {state,evaluate}=fixture();
 assert.equal(evaluate(nativeDOMCondition("markup()",{beforeReady:true})),true);
 assert.equal(evaluate(nativeDOMCondition("markup()")),false);
 assert.equal(state.predicateRuns,1);
});

import test from "node:test";
import assert from "node:assert/strict";
import {rememberDiscussion, patchDiscussion} from "./templates/discussion-fragments.mjs";

// Minimal DOM abstraction to verify identity and placement, independent of
// clipboard, browser APIs and implementation-specific HTML serialization.
class Node {
 constructor(id,html,children=[],frame="") {
  this.id=id;this.html=html;this.children=[];this.dataset={wallFrame:frame};
  this.localState={};
  for (const c of children)this.insertBefore(c,null);
 }
 get outerHTML(){return this.html+this.children.map(c=>c.outerHTML).join("")}
 insertBefore(node,before){
  if(node.parent)node.remove();
  const at=before?this.children.indexOf(before):this.children.length;
  this.children.splice(at,0,node);node.parent=this;
 }
 remove(){if(this.parent){this.parent.children.splice(this.parent.children.indexOf(this),1);this.parent=null}}
 querySelector(selector){return selector==="[data-wall-frame=thread]"?this.children.find(c=>c.dataset.wallFrame==="thread"):null}
}
function card(posts,header="header") {
 const main=new Node("wall-card:a","main",[new Node("",header,[],"header"),new Node("","thread",posts,"thread"),new Node("reply","reply")]);
 main.dataset.card="a";main.dataset.title="Example";
 return main;
}
test("new posts append while unchanged post and reply nodes stay attached",()=>{
 const oldPost=new Node("post-1","server text"), old=card([oldPost]);
 rememberDiscussion(old);
 oldPost.localState={folded:false,wrap:true,copy:"Copied",focused:true};
 oldPost.html="client modified DOM";
 const oldThread=old.children[1],reply=old.children[2];
 const incoming=card([new Node("post-1","server text"),new Node("post-2","new post")],"changed header");
 assert.equal(patchDiscussion(old,incoming),true);
 assert.equal(old.children[1],oldThread);
 assert.equal(old.children[1].children[0],oldPost);
 assert.equal(old.children[1].children[1].id,"post-2");
 assert.equal(old.children[2],reply);
 assert.equal(old.children[0].html,"changed header");
 assert.deepEqual(oldPost.localState,{folded:false,wrap:true,copy:"Copied",focused:true});
});
test("changed posts replace only their own frame and reset the submitted form",()=>{
 const a=new Node("post-1","old"),b=new Node("post-2","unchanged"),old=card([a,b]);
 rememberDiscussion(old);const reply=old.children[2];
 const incoming=card([new Node("post-1","resolved"),new Node("post-2","unchanged")]);
 assert.equal(patchDiscussion(old,incoming,["reply"]),true);
 assert.notEqual(old.children[1].children[0],a);
 assert.equal(old.children[1].children[0].html,"resolved");
 assert.equal(old.children[1].children[1],b);
 assert.notEqual(old.children[2],reply);
});
test("invalid keys fail before modifying any existing nodes",()=>{
 const a=new Node("post-1","old"),old=card([a]);rememberDiscussion(old);
 const bad=card([new Node("post-1","changed"),new Node("post-1","duplicate")]);
 assert.equal(patchDiscussion(old,bad),false);
 assert.equal(old.children[1].children[0],a);
 assert.equal(a.html,"old");
});

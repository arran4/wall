import test from "node:test";
import assert from "node:assert/strict";
import {rememberDiscussion, patchDiscussion, sameServerFragment, patchQueue, patchCatalogue, liveFragmentImpact, protectedFragmentImpact, invalidateServerFragment} from "./templates/discussion-fragments.mjs";

// Minimal DOM abstraction to verify identity and placement, independent of
// clipboard, browser APIs and implementation-specific HTML serialization.
class Node {
 constructor(id,html,children=[],frame="") {
  this.id=id;this.html=html;this.children=[];this.dataset={wallFrame:frame};
  this.localState={};this.attrs=new Map();
  for (const c of children)this.insertBefore(c,null);
 }
 contains(node){return this===node||this.children.some(child=>child.contains(node))}
 get outerHTML(){return this.html+this.children.map(c=>c.outerHTML).join("")}
 get attributes(){return [...this.attrs].map(([name,value])=>({name,value}))}
 getAttribute(name){return this.attrs.get(name)??null}
 hasAttribute(name){return this.attrs.has(name)}
 setAttribute(name,value){this.attrs.set(name,value)}
 removeAttribute(name){this.attrs.delete(name)}
 insertBefore(node,before){
  if(node.parent)node.remove();
  const at=before?this.children.indexOf(before):this.children.length;
  this.children.splice(at,0,node);node.parent=this;
 }
 remove(){if(this.parent){this.parent.children.splice(this.parent.children.indexOf(this),1);this.parent=null}}
 querySelector(selector){if(selector==="[data-wall-frame=thread]")return this.children.find(c=>c.dataset.wallFrame==="thread");if(selector==="[data-wall-frame=queue] tbody")return this.children.find(c=>c.dataset.wallFrame==="queue")?.querySelector("tbody");if(selector==="tbody")return this.children[0];return null}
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

function queue(rows){
 const main=new Node("wall-list","main",[new Node("","search",[],"queue-search"),new Node("","table",[new Node("","tbody",rows)],"queue")]);
 main.dataset.card="";main.dataset.title="Wall";
 return main;
}
test("identical queue HTML compares against server snapshot, not local draft",()=>{
 const old=queue([new Node("row-a","card a")]);rememberDiscussion(old);
 old.children[0].html="local typed draft";
 assert.equal(sameServerFragment(old,queue([new Node("row-a","card a")])),true);
 assert.equal(sameServerFragment(old,queue([new Node("row-a","changed")])),false);
});
test("a changed queue row is replaced while unchanged selected row and search stay attached",()=>{
 const a=new Node("row-a","card a"),b=new Node("row-b","card b"),old=queue([a,b]);rememberDiscussion(old);
 const search=old.children[0],table=old.children[1],body=table.children[0];a.localState.selected=true;
 const fresh=queue([new Node("row-b","updated b"),new Node("row-a","card a")]);
 const same=queue([new Node("row-b","updated b"),new Node("row-a","card a")]);
 assert.equal(patchQueue(old,fresh),true);
 assert.equal(old.children[0],search);
 assert.equal(old.children[1],table);
 assert.equal(body.children[1],a);
 assert.equal(a.localState.selected,true);
 assert.notEqual(body.children[0],b);
 assert.equal(sameServerFragment(old,same),true);
});

test("changed folded comments preserve both explicit open and closed state",()=>{
 const details=(id,text,open=false)=>Object.assign(new Node(id,text),{tagName:"DETAILS",open});
 const a=details("post-1","initial a"),b=details("post-2","initial b"),old=card([a,b]);
 rememberDiscussion(old);a.open=true;b.open=false;
 const fresh=card([details("post-1","new a"),details("post-2","new b",true)]);
 assert.equal(patchDiscussion(old,fresh),true);
 assert.equal(old.children[1].children[0].open,true);
 assert.equal(old.children[1].children[1].open,false);
 assert.equal(sameServerFragment(old,card([details("post-1","new a"),details("post-2","new b",true)])),true);
 // A resolved-state transition, not just updated body, takes default fold.
 const article=Object.assign(new Node("post-1","reopened"),{tagName:"ARTICLE"});
 assert.equal(patchDiscussion(old,card([article,details("post-2","new b",true)])),true);
 assert.equal(old.children[1].children[0].tagName,"ARTICLE");
});

test("only hidden reply and rule event tokens are ignored, never displayed comment text",()=>{
 const tokenA="a".repeat(32),tokenB="b".repeat(32);
 for(const name of ["reply_event","rule_event"]){
  const body=t=>'name="'+name+'" value="'+t+'"';
  const input=t=>'<input type="hidden" '+body(t)+'>';
  const old=card([new Node("post-1",body(tokenA))]);old.children[2].html=input(tokenA);rememberDiscussion(old);
  const same=card([new Node("post-1",body(tokenA))]);same.children[2].html=input(tokenB);
  assert.equal(sameServerFragment(old,same),true);
  const changed=card([new Node("post-1",body(tokenB))]);changed.children[2].html=input(tokenB);
  assert.equal(sameServerFragment(old,changed),false);
 }
});

test("a historical user disclosure survives a temporary open exchange and explicit anchors",()=>{
 const details=(id,text,open=false)=>Object.assign(new Node(id,text),{tagName:"DETAILS",open});
 const article=(id,text)=>Object.assign(new Node(id,text),{tagName:"ARTICLE"});
 const a=details("post-1","historical user a"),b=details("post-2","historical user b"),old=card([a,b]);
 rememberDiscussion(old);a.open=true;
 assert.ok(patchDiscussion(old,card([article("post-1","unfolded a"),article("post-2","unfolded b")])));
 assert.ok(patchDiscussion(old,card([details("post-1","historical again a"),details("post-2","historical again b")])));
 assert.equal(old.children[1].children[0].open,true);
 assert.equal(old.children[1].children[1].open,false);
 assert.ok(patchDiscussion(old,card([article("post-1","unfolded a"),article("post-2","unfolded b")])));
 assert.ok(patchDiscussion(old,card([details("post-1","historical a"),details("post-2","historical b")]),[],"#post-2"));
 assert.equal(old.children[1].children[1].open,true);
});


test("local comment metadata refresh keeps the exact unsent reply and replaces only changed frames",()=>{
 const old=card([new Node("post-1","old")]);rememberDiscussion(old);
 const draft=old.children[2];draft.html="unsent body with original revision";
 const fresh=card([new Node("post-1","new labels")],"new revision");fresh.children[2].html="server reply with new revision";
 assert.ok(patchDiscussion(old,fresh,["post-1"],"",["reply"]));
 assert.equal(old.children[2],draft);assert.equal(draft.html,"unsent body with original revision");
 assert.equal(old.children[1].children[0].html,"new labels");
 assert.equal(old.children[0].html,"new revision");
});

function searchControl(value,defaultValue=value){
 return {value,defaultValue,type:"search",selectionStart:1,selectionEnd:2,selectionDirection:"backward",setSelectionRange(start,end,direction){this.selectionStart=start;this.selectionEnd=end;this.selectionDirection=direction}};
}
function searchFrame(id,query,fields="q"){
 const f=new Node("",query,[],id);f.dataset.liveSearchFields=fields;f.action="/groups";f.setAttribute("action","/groups");f.elements={q:searchControl(query)};return f;
}
test("live catalogue query keeps the exact input and group creation draft while replacing only results",()=>{
 const input=searchFrame("catalog-search","before"),create=new Node("","create",[],"catalog-create"),oldResult=new Node("","old result",[],"saved-group-results");
 const old=new Node("wall-groups","main",[input,create,oldResult]);rememberDiscussion(old);
 input.elements.q.value="new";create.localState.unsent="keep";
 input.action="https://wall.example.test/groups";
 const next=new Node("wall-groups","main",[searchFrame("catalog-search","new"),new Node("","create",[],"catalog-create"),new Node("","new result",[],"saved-group-results")]);
 assert.ok(patchCatalogue(old,next,[],true));
 assert.equal(old.children[0],input);assert.equal(input.elements.q.value,"new");assert.equal(input.elements.q.selectionStart,1);assert.equal(input.elements.q.selectionDirection,"backward");assert.equal(input.elements.q.defaultValue,"new");
 assert.equal(old.children[1],create);assert.equal(create.localState.unsent,"keep");assert.equal(old.children[2].html,"new result");
});

test("first visible presentation stays open across receipts and resolution",()=>{
 const fresh=Object.assign(new Node("post-1","new reply"),{tagName:"ARTICLE",hasAttribute:name=>name==="data-unseen-post"});
 const old=card([fresh]);rememberDiscussion(old);
 const received=Object.assign(new Node("post-1","receipt acknowledged"),{tagName:"ARTICLE"});
 assert.ok(patchDiscussion(old,card([received])));
 const resolved=Object.assign(new Node("post-1","now resolved"),{tagName:"DETAILS",open:false});
 assert.ok(patchDiscussion(old,card([resolved])));
 assert.equal(old.children[1].children[0].open,true);
 resolved.open=false;
 const changed=Object.assign(new Node("post-1","edited resolution metadata"),{tagName:"DETAILS",open:false});
 assert.ok(patchDiscussion(old,card([changed])));
 assert.equal(changed.open,false);
});

test("same-card origin hydration preserves manual and first-presentation disclosures",()=>{
 const a=Object.assign(new Node("post-1","folded"),{tagName:"DETAILS",open:false});
 const b=Object.assign(new Node("post-2","first seen"),{tagName:"ARTICLE",hasAttribute:name=>name==="data-unseen-post"});
 const old=card([a,b]);old.dataset.origin="default";old.dataset.queueReturn="/old";
 rememberDiscussion(old);a.open=true;
 const sameA=Object.assign(new Node("post-1","folded"),{tagName:"DETAILS",open:false});
 const firstB=Object.assign(new Node("post-2","now presented"),{tagName:"DETAILS",open:false});
 const incoming=card([sameA,firstB],"restored origin");
 incoming.dataset.origin="restored";incoming.dataset.queueReturn="/saved";
 assert.ok(patchDiscussion(old,incoming));
 assert.equal(old.dataset.origin,"restored");
 assert.equal(old.dataset.queueReturn,"/saved");
 assert.equal(old.children[1].children[0],a);
 assert.equal(old.children[1].children[0].open,true);
 assert.equal(old.children[1].children[1].open,true);
 assert.ok(sameServerFragment(old,card([Object.assign(new Node("post-1","folded"),{tagName:"DETAILS"}),Object.assign(new Node("post-2","now presented"),{tagName:"DETAILS"})],"restored origin")));
});

test("nested evidence search retains exact form across inert document URL bases and changed results",()=>{
 const evidenceForm=(value,resolved)=>{
  const form=new Node("",value,[],"evidence-search");
  form.dataset.liveSearchFields="tab evidence_q";form.setAttribute("action","/cards/a");
  form.action=resolved;form.elements={tab:{type:"hidden",value:"evidence",defaultValue:"evidence"},evidence_q:searchControl(value)};
  return form;
 };
 const make=(form,result)=>{
  const main=new Node("wall-card:a","main",[new Node("","header",[],"header"),new Node("","evidence",[new Node("","heading",[],"evidence-heading"),form,new Node("",result,[],"evidence-results"),new Node("","refs",[],"evidence-references")],"card-evidence")]);
  main.dataset.card="a";main.dataset.title="Example";return main;
 };
 const form=evidenceForm("old","https://wall.example.test/cards/a"),current=make(form,"old results");
 rememberDiscussion(current);form.elements.evidence_q.value="new";
 const incoming=make(evidenceForm("new","/cards/a"),"new results");
 assert.ok(patchDiscussion(current,incoming,[],"",[],true));
 assert.equal(current.children[1].children[1],form);
 assert.equal(form.elements.evidence_q.value,"new");assert.equal(form.elements.evidence_q.defaultValue,"new");
 assert.equal(form.elements.evidence_q.selectionStart,1);assert.equal(form.elements.evidence_q.selectionEnd,2);
 assert.equal(form.elements.evidence_q.selectionDirection,"backward");
 assert.equal(current.children[1].children[2].html,"new results");
});

test("live inspection exactly preserves unchanged drafts and selected posts, with no mutation",()=>{
 const edited=new Node("edit","server edit"),a=new Node("post-1","one",[edited]),b=new Node("post-2","old"),old=card([a,b]);
 rememberDiscussion(old);edited.html="locally typed";const reply=old.children[2];
 const incoming=card([new Node("post-1","one",[new Node("edit","server edit")]),new Node("post-2","new"),new Node("post-3","append")]);
 const impact=liveFragmentImpact(old,incoming);
 assert.deepEqual([...impact.changed],[b]);assert.equal(protectedFragmentImpact(impact,[edited,reply],null),false);
 const selection={isCollapsed:false,rangeCount:1,getRangeAt:()=>({intersectsNode:n=>n===a})};
 assert.equal(protectedFragmentImpact(impact,[],selection),false);
 assert.equal(a.children[0],edited);assert.equal(edited.html,"locally typed");assert.equal(old.children[1].children.length,2);
 assert.equal(patchDiscussion(old,incoming),true);assert.equal(old.children[1].children[0],a);
});
test("live impact flags a changed draft, replaced or reordered selection, and selected span insertion",()=>{
 const a=new Node("row-a","a"),b=new Node("row-b","b"),old=queue([a,b]);rememberDiscussion(old);
 const selectionFor=(...wanted)=>({isCollapsed:false,rangeCount:1,getRangeAt:()=>({intersectsNode:n=>wanted.includes(n)})});
 let impact=liveFragmentImpact(old,queue([new Node("row-a","a"),new Node("row-b","changed")]));
 assert.equal(protectedFragmentImpact(impact,[b],null),true);
 assert.equal(protectedFragmentImpact(impact,[],selectionFor(b)),true);
 assert.equal(protectedFragmentImpact(impact,[a],selectionFor(a)),false);
 impact=liveFragmentImpact(old,queue([new Node("row-b","b"),new Node("row-a","a")]));
 assert.equal(protectedFragmentImpact(impact,[],selectionFor(b)),true);
 impact=liveFragmentImpact(old,queue([new Node("row-a","a"),new Node("row-c","c"),new Node("row-b","b")]));
 assert.equal(protectedFragmentImpact(impact,[],selectionFor(a,b)),true);
 assert.equal(protectedFragmentImpact(impact,[],selectionFor(b)),false);
 assert.equal(protectedFragmentImpact(impact,[],null),false);
 assert.equal(protectedFragmentImpact(liveFragmentImpact(old,queue([new Node("row-a","a"),new Node("row-b","b")])),[a,b],selectionFor(a,b)),false);
 assert.deepEqual(old.children[1].children[0].children,[a,b]);
});
test("unrecognised fragments protect selected or edited descendants before full fallback",()=>{
 const input=new Node("edit","draft"),old=card([], "header");old.children[2].insertBefore(input,null);rememberDiscussion(old);
 const unknown=new Node("other","new");
 assert.equal(protectedFragmentImpact(liveFragmentImpact(old,unknown),[input],null),true);
 assert.equal(protectedFragmentImpact(liveFragmentImpact(old,unknown),[],null),false);
});

test("partial discussion displays new post while preserved footer remains pending",()=>{
 const make=(posts,revision)=>{const main=card(posts);const edit=new Node("reply","guard "+revision);main.children[2].remove();main.insertBefore(new Node("","footer",[edit],"card-footer"),null);return main};
 const old=make([new Node("post-1","existing")],1);rememberDiscussion(old);
 const footer=old.children[2],reply=footer.children[0];reply.localState={draft:"held",files:["file"]};
 const fresh=()=>make([new Node("post-1","existing"),new Node("post-2","new")],2);
 assert.equal(protectedFragmentImpact(liveFragmentImpact(old,fresh()),[reply],null),true);
 assert.equal(protectedFragmentImpact(liveFragmentImpact(old,fresh(),["card-footer"]),[reply],null),false);
 assert.ok(patchDiscussion(old,fresh(),[],"",["card-footer"]));invalidateServerFragment(old);
 assert.equal(old.children[1].children[1].id,"post-2");
 assert.equal(old.children[2],footer);assert.equal(footer.children[0],reply);
 assert.equal(reply.html,"guard 1");assert.deepEqual(reply.localState,{draft:"held",files:["file"]});
 assert.equal(sameServerFragment(old,fresh()),false,"partial snapshot must not swallow the pending full update");
 assert.equal(protectedFragmentImpact(liveFragmentImpact(old,fresh()),[reply],null),true);
 assert.ok(patchDiscussion(old,fresh()));
 assert.equal(old.children[1].children.length,2);assert.equal(old.children[2].children[0].html,"guard 2");
 assert.ok(sameServerFragment(old,fresh()));
});

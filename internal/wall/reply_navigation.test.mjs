import test from 'node:test';
import assert from 'node:assert/strict';
import {replySubmitLabel} from './templates/reply-navigation.mjs';

test("label describes reply disposition and independent navigation without promising unconfirmed schedule",()=>{
 assert.equal(replySubmitLabel("complete","next"),"Reply, close card & next");
 assert.equal(replySubmitLabel("queue_agent","next"),"Reply, send to agent & next");
 assert.equal(replySubmitLabel("unchanged","previous"),"Reply & previous");
 assert.equal(replySubmitLabel("unchanged","back"),"Reply & back to search");
 assert.equal(replySubmitLabel("schedule","next",false),"Preview exact wake time");
 assert.equal(replySubmitLabel("schedule","next",true),"Reply, snooze & next");
 assert.equal(replySubmitLabel("schedule","stay",true),"Post reply and schedule");
});

import {createFooterChoiceModel,optionSubmitLabel} from './templates/reply-navigation.mjs';
test('session choice is sticky; explicit override is independent and consumed',()=>{
 const none={disposition:'unchanged',agent:''},close={disposition:'complete',agent:''},snooze={disposition:'schedule',agent:''};
 const m=createFooterChoiceModel();assert.deepEqual(m.effective(none),none);
 m.choose(close);assert.deepEqual(m.snapshot().sticky,close);
 m.consume();assert.deepEqual(m.effective(none),close);
 m.override(close);m.choose(none);assert.deepEqual(m.effective(none),none);assert.deepEqual(m.snapshot().sticky,close);
 const r=createFooterChoiceModel(m.snapshot());assert.deepEqual(r.effective(none),none); // retry or same-card refresh
 r.consume();assert.deepEqual(r.effective(none),close);
 r.override(close);r.choose(none);r.cancelOverride();assert.deepEqual(r.effective(none),close);
 r.choose(snooze);assert.deepEqual(r.snapshot().once,snooze);assert.deepEqual(r.snapshot().sticky,close);
 r.consume();assert.deepEqual(r.effective(none),close);
 r.choose(none);r.consume();assert.deepEqual(r.effective(close),none);
});
test('remembered destination, override and separate direction survive restoration; legacy locks migrate',()=>{
 const m=createFooterChoiceModel({locked:{disposition:'queue_agent',agent:'writer-a'}});
 m.override({disposition:'queue_agent',agent:'writer-a'});m.choose({disposition:'queue_agent',agent:'writer-b'});m.direction('previous');
 const r=createFooterChoiceModel(m.snapshot());assert.equal(r.effective({disposition:'unchanged',agent:''}).agent,'writer-b');
 r.consume();assert.equal(r.effective({disposition:'unchanged',agent:''}).agent,'writer-a');assert.equal(r.snapshot().navigation,'previous');
 assert.equal(optionSubmitLabel('complete','next',false,false,true),'Close card & back to search');
 assert.equal(optionSubmitLabel('schedule','next'),'Preview exact wake time');
});

test('live search ends are independent of disposition and survive restoration',()=>{
 const m=createFooterChoiceModel();m.direction('bottom');
 assert.equal(createFooterChoiceModel(m.snapshot()).snapshot().navigation,'bottom');
 m.direction('top');
 assert.equal(createFooterChoiceModel(m.snapshot()).snapshot().navigation,'top');
 assert.equal(optionSubmitLabel('unchanged','top',false,false,false),'Top of search');
 assert.equal(optionSubmitLabel('complete','bottom',false,false,false),'Close card & bottom of search');
 assert.equal(replySubmitLabel('queue_agent','top'),'Reply, send to agent & top of search');
 assert.equal(replySubmitLabel('schedule','bottom',false),'Preview exact wake time');
 assert.equal(replySubmitLabel('schedule','bottom',true),'Reply, snooze & bottom of search');
});

import {resolveFooterAgent} from './templates/reply-navigation.mjs';
test('generic routing is card-relative and named destinations never silently change',()=>{
 const generic={disposition:'queue_agent',agent:'first_available'};
 const m=createFooterChoiceModel({locked:{disposition:'queue_agent',agent:''}});
 assert.deepEqual(m.effective(null),generic);
 for(const eligible of [['first_available','a'],['first_available','b','c']]){
   assert.deepEqual(resolveFooterAgent(m.effective(null),eligible),{agent:'first_available',error:''});
 }
 assert.match(resolveFooterAgent(generic,[]).error,/No eligible/);
 m.choose({disposition:'queue_agent',agent:'a'});
 assert.match(resolveFooterAgent(m.effective(null),['first_available','b']).error,/Saved recipient unavailable/);
 m.override(generic);
 assert.equal(resolveFooterAgent(m.effective(null),['first_available','b']).agent,'first_available');
 m.consume();
 assert.equal(m.effective(null).agent,'a');
});

test('contextual owner and no-pending routes preserve stable session values and temporary overrides',()=>{
 const mine={disposition:'queue_owner',agent:''},none={disposition:'queue_none',agent:''};
 const m=createFooterChoiceModel();m.choose(mine);m.override(none);
 assert.deepEqual(createFooterChoiceModel(m.snapshot()).effective(null),none);
 m.consume();assert.deepEqual(m.effective(null),mine);
 assert.deepEqual(resolveFooterAgent(mine,[]),{agent:'',error:''});
 assert.equal(replySubmitLabel('queue_owner','stay'),'Reply & move to my queue');
 assert.equal(replySubmitLabel('queue_owner','next'),'Reply, move to my queue & next');
 assert.equal(optionSubmitLabel('queue_owner','stay'),'Move to my queue');
 assert.equal(optionSubmitLabel('queue_none','next'),'No pending action & next');
});

test('composed snooze and route are independent and remembered route survives unavailable cards',()=>{
 const model=createFooterChoiceModel(), keep={disposition:'unchanged',agent:''}, named={disposition:'queue_agent',agent:'writer'};
 model.composeRoute(named);
 model.composeSnooze(true,model.effective(keep));
 assert.deepEqual(model.effective(keep),{disposition:'schedule',route:'queue_agent',agent:'writer'});
 assert.match(resolveFooterAgent(model.effective(keep),[]).error,/unavailable/);
 assert.deepEqual(model.snapshot().sticky,named);
 assert.equal(resolveFooterAgent(model.effective(keep),['writer']).agent,'writer');
 const restored=createFooterChoiceModel(model.snapshot());restored.consume();assert.deepEqual(restored.effective(keep),named);
 model.composeSnooze(false,model.effective(keep));assert.deepEqual(model.effective(keep),named);
 model.composeOverride(true,model.effective(keep));model.composeSnooze(true,model.effective(keep));model.composeRoute(keep);
 assert.deepEqual(model.snapshot().sticky,named);model.consume();assert.deepEqual(model.effective(keep),named);
});

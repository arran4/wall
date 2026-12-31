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
test('one-shot may disable or override a locked disposition without changing it',()=>{
 const none={disposition:'unchanged',agent:''},close={disposition:'complete',agent:''};
 const m=createFooterChoiceModel();assert.deepEqual(m.effective(none),none);
 m.choose(close);assert.deepEqual(m.effective(none),close);
 assert.equal(m.lock(close),true);assert.deepEqual(m.effective(none),close);
 m.choose(none);assert.deepEqual(m.effective(none),none);assert.deepEqual(m.snapshot().locked,close);
 m.consume();assert.deepEqual(m.effective(none),close);
 m.choose({disposition:'queue_agent',agent:'writer'});m.unlock();assert.equal(m.effective(none).agent,'writer');
 m.consume();assert.deepEqual(m.effective(none),none);
 assert.equal(m.lock({disposition:'schedule',agent:''}),false);
});
test('lock preserves explicit destination and separate direction on restoration',()=>{
 const m=createFooterChoiceModel();
 m.lock({disposition:'queue_agent',agent:'writer-a'});m.choose({disposition:'queue_agent',agent:'writer-b'});m.direction('previous');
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

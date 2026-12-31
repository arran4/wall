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

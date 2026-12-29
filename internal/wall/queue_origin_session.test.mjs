import test from 'node:test';
import assert from 'node:assert/strict';
import {splitCardOrigin,originHistory,historyOrigin,fragmentHeaders} from './templates/queue-origin.mjs';
import {validDraft} from './templates/session-drafts.mjs';
const base='https://example.test';
const card='/cards/'+'a'.repeat(32),token='YWJjZA';
test('context lives only in metadata, legacy origin is stripped and other parameters anchors survive',()=>{
 const raw=base+card+'?tab=links&origin='+token+'#post-1';
 const next=splitCardOrigin(raw,base);
 assert.equal(next.url,base+card+'?tab=links#post-1');
 assert.equal(next.origin,token);
 assert.deepEqual(fragmentHeaders(next.origin),{'X-Wall-Fragment':'1','X-Wall-Origin':token});
 assert.equal(splitCardOrigin('https://outside.test'+card+'?origin='+token,base).origin,'');
 assert.equal(splitCardOrigin(card+'?origin=%3Cbad%3E',base).origin,'');
});
test('history context is bound to authenticated scope and exact internal path, not a global cursor',()=>{
 const here=base+card+'?tab=links';
 const state=originHistory('session-one',here,base,token);
 assert.equal(historyOrigin(state,'session-one',here,base),token);
 assert.equal(historyOrigin(state,'session-two',here,base),'');
 assert.equal(historyOrigin(state,'session-one',base+card,base),'');
 assert.equal(historyOrigin({},'session-one',here,base),'');
});
test('draft allowlist excludes CSRF, origin, action and unsafe attempt revisions',()=>{
 const v={fields:{body:'unsent',post_labels:'a',reply_disposition:'unchanged'},files:[]};
 assert.ok(validDraft(v));assert.ok(validDraft({...v,attempt:{event:'b'.repeat(32),revision:'3'}}));
 for(const key of ['csrf','origin','reply_revision','action'])assert.equal(validDraft({...v,fields:{...v.fields,[key]:'x'}}),false);
 assert.equal(validDraft({...v,attempt:{event:'b'.repeat(32),revision:'0'}}),false);
});

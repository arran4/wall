import test from 'node:test';
import assert from 'node:assert/strict';
import {splitRuleText,joinRuleText,matchingRuleTemplate} from './templates/rule-editor.mjs';
test('group framing preserves nested source and target expressions, conjunction and quoted actions',()=>{
 const source='(Status(done) OR Status(failed)) AND Label("review")\nNOT Label("hold")';
 const target='Status(blocked) AND NOT Label("hold")';
 const actions='Target.SetStatus(inbox)\nTarget.StatusReason("A: B")';
 const value=joinRuleText(source,target,actions),parts=splitRuleText(value);
 assert.deepEqual(parts.source,source.split('\n'));
 assert.deepEqual(parts.target,[target]);
 assert.deepEqual(parts.actions,actions.split('\n'));
 assert.equal(joinRuleText(parts.source.join('\n'),parts.target.join('\n'),parts.actions.join('\n')),value);
 assert.equal(splitRuleText('bad raw syntax'),null);
});

test('template selection is exact by DSL and direction; custom expressions remain custom',()=>{
 const text='if\n - Source: Status(done)\nthen\n - Target.SetStatus(inbox)';
 const options=[{key:'outgoing:0',text,direction:'outgoing'},{key:'incoming:0',text,direction:'incoming'}];
 assert.equal(matchingRuleTemplate(options,text,'incoming').key,'incoming:0');
 assert.equal(matchingRuleTemplate(options,text,'outgoing').key,'outgoing:0');
 assert.equal(matchingRuleTemplate(options,text.replace('Status(done)','Status(done) OR Status(failed)'),'incoming'),null);
 assert.equal(matchingRuleTemplate(options,text,'unknown'),null);
});

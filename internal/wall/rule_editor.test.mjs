import test from 'node:test';
import assert from 'node:assert/strict';
import {splitRuleText,joinRuleText,matchingRuleTemplate,ruleInvalidationParts,withRuleInvalidation,withRuleTemplate} from './templates/rule-editor.mjs';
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

 test('optional invalidation is separate from template text and preserves custom DSL',()=>{
 const base='if\n - Source: Status(done)\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)';
 const modified=withRuleInvalidation(base,'Target.NoLongerMatches()');
 assert.equal(ruleInvalidationParts(modified).base,base);assert.equal(ruleInvalidationParts(modified).choice,'Target.NoLongerMatches()');
 const custom=base+'\ninvalidate\n - Source: Status(failed) OR Label("hold")\n - Target.NoLongerMatches()';
 assert.equal(ruleInvalidationParts(custom).choice,'custom');assert.equal(withRuleInvalidation(custom,'custom'),custom);assert.equal(withRuleInvalidation(custom,''),base);
 });

test('new preset lifetime is explicit; editing/default overrides retain current lifetime',()=>{
 const base='if\n - Source: Status(done)\n - Target: Status(blocked)\nthen\n - Target.SetStatus(inbox)';
 const preset=withRuleInvalidation(base,'AfterApplied()');
 assert.equal(ruleInvalidationParts(preset).choice,'AfterApplied()');
 assert.match(preset,/AppliedCount\(\) >= 1/);
 const count=withRuleInvalidation(base,'count','3');
 assert.equal(ruleInvalidationParts(count).choice,'count');
 assert.equal(ruleInvalidationParts(count).count,'3');
 assert.equal(withRuleTemplate(count,preset),count);
 assert.equal(withRuleTemplate(base,preset),base);
 const legacy=base+'\ninvalidate\n - AfterApplied()';
 assert.equal(withRuleTemplate(legacy,preset),legacy);
 const custom=count+'\n - Target.NoLongerMatches()';
 assert.equal(ruleInvalidationParts(custom).choice,'custom');
 assert.equal(withRuleTemplate(custom,preset),custom);
 assert.equal(matchingRuleTemplate([{text:preset,direction:'outgoing'}],base,'outgoing').text,preset);
});

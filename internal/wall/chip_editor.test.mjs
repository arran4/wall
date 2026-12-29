import test from 'node:test';
import assert from 'node:assert/strict';
import {parseChips,joinChips,chipCategory} from './templates/chip-editor.mjs';

test('exact names, order and case are retained and duplicates removed',()=>{
 assert.deepEqual(parseChips(' agent:Gemini,agent:gemini, ,project:one,agent:Gemini '),['agent:Gemini','agent:gemini','project:one']);
 assert.equal(joinChips(['agent:Gemini'],'agent:gemini, agent:Gemini'),'agent:Gemini, agent:gemini');
 assert.equal(joinChips([],''),'');
});

test('namespaced chips match the server palette',()=>{
 assert.equal(chipCategory('project:one'),'category-0');
 assert.equal(chipCategory('Agent:Gemini'),'category-1');
 assert.equal(chipCategory('review'),'');
 assert.equal(chipCategory('another:x'),chipCategory('another:y'));
});

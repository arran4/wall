import test from 'node:test';
import assert from 'node:assert/strict';
import {wordQuerySuggestions} from './templates/word-query.mjs';
test('word predicate completions preserve literal search and quoted operands',()=>{
 assert.deepEqual(wordQuerySuggestions('word',4),[]);
 assert.deepEqual(wordQuerySuggestions('=Word("w',8),[]);
 assert.deepEqual(wordQuerySuggestions('=Word(w',7),[]);
 assert.deepEqual(wordQuerySuggestions('=Text(foo w',11),[]);
 const all=wordQuerySuggestions('=',1);assert.deepEqual(all.map(v=>v.name),['Text','Word','ExactWord']);
 const result=wordQuerySuggestions('=AND(W)',6)[0];
 assert.equal(result.value,'=AND(Word(cat))');
 assert.equal(result.value.slice(result.start,result.end),'cat');
 assert.equal(wordQuerySuggestions('=ex',3)[0].value,'=ExactWord(cat)');
 assert.deepEqual(wordQuerySuggestions('=Word(cat)',5),[]);
});

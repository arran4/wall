import test from 'node:test';
import assert from 'node:assert/strict';
import { uniqueFileName, attachmentMarkdown } from './templates/attachment-editor.mjs';
test('duplicate attachment names have distinct deterministic references',()=>{
 const used=new Set(['report.txt','report (2).txt']);
 assert.equal(uniqueFileName('report.txt',used),'report (3).txt');
 assert.equal(attachmentMarkdown('report (3).txt','text/plain'),'[report (3).txt](attachment:report%20%283%29.txt)');
 assert.equal(attachmentMarkdown('photo.png','image/png'),'![photo.png](attachment:photo.png)');
 assert.equal(attachmentMarkdown('photo.svg','image/svg+xml'),'[photo.svg](attachment:photo.svg)');
});
test('names stay valid and references escape Markdown syntax',()=>{
 assert.equal(uniqueFileName('../foo\u0000.txt',new Set()),'.._foo_.txt');
 assert.equal(attachmentMarkdown('a[b].txt',''),'[a\\[b\\].txt](attachment:a%5Bb%5D.txt)');
 assert.ok(new TextEncoder().encode(uniqueFileName('🦘'.repeat(150)+'.png',new Set())).length<=255);
});

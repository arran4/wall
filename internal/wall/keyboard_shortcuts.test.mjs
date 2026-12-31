import test from "node:test";
import assert from "node:assert/strict";
import {shortcutIntent} from "./templates/keyboard-shortcuts.mjs";
test("keyboard shortcuts are narrowly scoped and ignore IME, repeated and already handled keys",()=>{
 const help={key:"?",shiftKey:true},reply={key:"Enter",ctrlKey:true};
 assert.equal(shortcutIntent(help),"help");
 assert.equal(shortcutIntent(help,{editing:true}),"");
 assert.equal(shortcutIntent(help,{dialogOpen:true}),"");
 assert.equal(shortcutIntent({...help,ctrlKey:true}),"");
 assert.equal(shortcutIntent(reply,{replyReady:true,editing:true}),"reply");
 assert.equal(shortcutIntent(reply,{replyReady:false}),"");
 assert.equal(shortcutIntent(reply,{replyReady:true,dialogOpen:true}),"");
 for(const flag of ["repeat","isComposing","defaultPrevented","altKey","metaKey","shiftKey"]){
  assert.equal(shortcutIntent({...reply,[flag]:true},{replyReady:true}),"",flag);
 }
 assert.equal(shortcutIntent({...reply,keyCode:229},{replyReady:true}),"");
 assert.equal(shortcutIntent({key:"Enter"},{replyReady:true}),"");
 for(const key of ["g","j","k","n","p","/","r"]){assert.equal(shortcutIntent({key}),"",key)}
});

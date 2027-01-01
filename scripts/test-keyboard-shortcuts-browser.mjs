import assert from "node:assert/strict";

export async function testKeyboardShortcutsBrowser({base,path,send,evaluate,waitDOM,submit}){
 const key=async (key,code,windowsVirtualKeyCode,modifiers=0,text)=>{
  await send("Input.dispatchKeyEvent",{type:"keyDown",key,code,windowsVirtualKeyCode,modifiers,...(text?{text,unmodifiedText:text}:{})});
  await send("Input.dispatchKeyEvent",{type:"keyUp",key,code,windowsVirtualKeyCode,modifiers});
 };
 const question=()=>key("?","Slash",191,8,"?");
 const controlEnter=()=>key("Enter","Enter",13,2);
 const escape=()=>key("Escape","Escape",27);
 const cards=[];
 for(const title of ["Shortcut fixture A","Shortcut fixture B"]){
  await send("Page.navigate",{url:base+"/"});
  await waitDOM(`document.readyState==="complete"&&document.querySelector('form[action="/cards"]')`,"shortcut fixture capture missing");
  await submit("/cards",{title,body:"Synthetic shortcut fixture",labels:"keyboard-shortcut-fixture",post_kind:"information"});
  await waitDOM("document.querySelector('h1')?.textContent==="+JSON.stringify(title),"shortcut fixture missing");
  cards.push(await evaluate("location.pathname"));
 }
 const [a,b]=cards;
 const q="=AND(Label(keyboard-shortcut-fixture) Status(inbox)) OrderBy(title,asc)";
 await send("Page.navigate",{url:base+"/?q="+encodeURIComponent(q)});
 await waitDOM("document.readyState==='complete'&&!document.querySelector('[data-keyboard-shortcuts-open]').hidden","keyboard shortcut help not enhanced");
 await evaluate("document.querySelector('header .brand').focus()");
 await question();
 await waitDOM("document.querySelector('#wall-keyboard-shortcuts:modal')&&document.querySelector('#wall-keyboard-shortcuts').textContent.includes('Ctrl')","? did not open help");
 await escape();
 await waitDOM("!document.querySelector('#wall-keyboard-shortcuts[open]')&&document.activeElement.matches('header .brand')","escape did not restore focus");
 await evaluate("document.querySelector('.account-menu').open=true;document.querySelector('[data-keyboard-shortcuts-open]').click()");
 await waitDOM("document.querySelector('#wall-keyboard-shortcuts:modal')","menu shortcut help missing");
 await evaluate("document.querySelector('#wall-keyboard-shortcuts button').click()");
 await waitDOM("!document.querySelector('#wall-keyboard-shortcuts[open]')","visible close button failed");
 await evaluate("document.querySelector('a[href="+JSON.stringify(a)+"]').click()");
 await waitDOM("location.pathname==="+JSON.stringify(a)+"&&document.querySelector('#reply[data-enhanced]')","shortcut card navigation failed");
 // Outside the message field Ctrl+Enter is not a post or an Options action.
 await evaluate("document.querySelector('[data-with-reply]').focus()");
 await controlEnter();
 assert.equal(await evaluate("document.querySelectorAll('.thread > [id^=post-]').length"),1);
 await evaluate("((t)=>{if(t.checked!==true)t.click()})(document.querySelector('[data-with-reply]'));const f=document.querySelector('#reply form');f.elements.body.focus()");
 await question();
 assert.equal(await evaluate("document.querySelector('#reply textarea[name=body]').value"),"?");
 assert.equal(await evaluate("Boolean(document.querySelector('#wall-keyboard-shortcuts[open]'))"),false);
 await evaluate("(()=>{const f=document.querySelector('#reply form');f.elements.body.value='Shortcut exact reply';f.elements.body.dispatchEvent(new Event('input',{bubbles:true}));f.elements.reply_disposition.value='complete';f.elements.reply_disposition.dispatchEvent(new Event('change',{bubbles:true}));f.elements.reply_navigation.value='next';f.elements.reply_navigation.dispatchEvent(new Event('change',{bubbles:true}));f.elements.body.focus();return true})()");
 await waitDOM("document.querySelector('[data-reply-submit]').textContent==='Reply, close card & next'","reply selection not set");
 // An ordinary Enter stays in the textarea; disabled submit and IME do not send.
 await key("Enter","Enter",13);
 assert.equal(await evaluate("document.querySelectorAll('.thread > [id^=post-]').length"),1);
 await evaluate("document.querySelector('[data-reply-submit]').disabled=true");
 await controlEnter();
 assert.equal(await evaluate("document.querySelectorAll('.thread > [id^=post-]').length"),1);
 await evaluate("document.querySelector('[data-reply-submit]').disabled=false;document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',ctrlKey:true,isComposing:true,bubbles:true,cancelable:true}));document.activeElement.dispatchEvent(new KeyboardEvent('keydown',{key:'Enter',ctrlKey:true,repeat:true,bubbles:true,cancelable:true}));true");
 assert.equal(await evaluate("document.querySelectorAll('.thread > [id^=post-]').length"),1);
 await controlEnter();
 await waitDOM("location.pathname==="+JSON.stringify(b)+"&&location.search===''","Ctrl+Enter did not perform the selected close-and-next");
 const receipt=await send("Runtime.evaluate",{expression:`fetch(${JSON.stringify(a)}).then(r=>r.text()).then(h=>{const d=new DOMParser().parseFromString(h,"text/html");return {closed:!!d.querySelector(".state-pill.done"),replies:[...d.querySelectorAll(".thread .markdown-body")].filter(x=>x.textContent.includes("Shortcut exact reply")).length}})`,awaitPromise:true,returnByValue:true});
 assert.deepEqual(receipt.result.value,{closed:true,replies:1},"shortcut did not commit exactly one reply/disposition");
 await send("Page.navigate",{url:base+path});
 await waitDOM("location.pathname==="+JSON.stringify(path)+"&&document.readyState==='complete'","shortcut fixture return failed");
 console.log("Native keyboard shortcut help, ordinary typing, disabled/IME/repeat guards, exact Ctrl+Enter reply and close-next passed");
}

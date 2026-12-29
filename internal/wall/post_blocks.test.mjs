import test from "node:test";
import assert from "node:assert/strict";
import { copyPostText, togglePostWrap, togglePostExpand, installPostBlockControls } from "./templates/post-blocks.mjs";

test("copy preserves literal displayed whitespace and HTML-looking text", async () => {
  const literal = "\n\tprintf '<script>'  \n\n";
  const copied = [];
  const result = await copyPostText({ textContent: literal }, {
    writeText: async text => copied.push(text),
  }, () => { throw new Error("unexpected fallback"); });
  assert.deepEqual(copied, [literal]);
  assert.equal(result, "Copied.");
});

test("denied and unsupported clipboard select only the intended source", async () => {
  const source = { textContent: "command\n" };
  for (const clipboard of [undefined, { writeText: async () => { throw new Error("denied"); } }]) {
    const selected = [];
    assert.equal(await copyPostText(source, clipboard, node => {
      selected.push(node); return true;
    }), "Clipboard unavailable. Text selected; press Ctrl+C or Cmd+C.");
    assert.deepEqual(selected, [source]);
  }
  assert.equal(await copyPostText(source, undefined, () => false), "Clipboard unavailable. Select the text to copy manually.");
});

test("wrap preserves text and updates native pressed state", () => {
  const calls = [];
  let pressed = "false";
  const button = { getAttribute: () => pressed, setAttribute: (key, value) => { assert.equal(key, "aria-pressed"); pressed = value; } };
  const block = { classList: { toggle: (key, state) => calls.push([key, state]) } };
  assert.equal(togglePostWrap(block, button), true);
  assert.equal(pressed, "true");
  assert.equal(togglePostWrap(block, button), false);
  assert.equal(pressed, "false");
  assert.deepEqual(calls, [["wrap-lines", true], ["wrap-lines", false]]);
});

test("delegated copy uses stable button feedback and restores after one minute", async () => {
  let listener, callback, delay;
  const copied = [];
  const doc = {
    documentElement: { classList: { add: key => assert.equal(key, "has-post-block-controls") } },
    addEventListener: (name, fn) => { assert.equal(name, "click"); listener = fn; },
  };
  installPostBlockControls(doc, {
    clipboard: () => ({writeText: async text => copied.push(text)}),
    selectText: () => false,
    schedule: (fn, ms) => {callback=fn;delay=ms;return 1},
    cancel: () => {},
  });
  for (const text of ["first\n", "\tsecond  \n"]) {
    const status = {textContent:""};
    const block = {querySelector: selector => selector === "[data-post-status]" ? status : {textContent:text}};
    let name = "Copy code block";
    const initial=text.startsWith("first")?"Copy":"Copy all";
    const button = {textContent:initial,dataset:{copyLabel:initial},closest:()=>block,hasAttribute:()=>false,getAttribute:()=>name,setAttribute:(_,value)=>{name=value}};
    await listener({target:{closest:()=>button}});
    assert.equal(button.textContent,"Copied");
    assert.equal(name,"Copied");
    assert.equal(status.textContent,"Copied.");
    assert.equal(delay,60_000);
    callback();
    assert.equal(button.textContent,initial);
    assert.equal(name,"Copy code block");
    assert.equal(status.textContent,"");
  }
  assert.deepEqual(copied,["first\n","\tsecond  \n"]);
});

import "./attachment_editor.test.mjs";

test("expand fallback toggles presentation without editing source", () => {
  let expanded="false";
  const block={classList:{toggle:(name,value)=>{assert.equal(name,"post-block-expanded");assert.equal(value,expanded!=="true")}}};
  const button={getAttribute:()=>expanded,setAttribute:(_,value)=>{expanded=value}};
  assert.equal(togglePostExpand(block,button),true);
  assert.equal(button.textContent,"Show less");
  assert.equal(togglePostExpand(block,button),false);
  assert.equal(button.textContent,"View full");
});
import "./discussion_fragments.test.mjs";

import "./image_viewer.test.mjs";
import "./chip_editor.test.mjs";


import {canonicalCardURL} from "./templates/card-copy.mjs";
test("canonical card link includes only the validated stable card path",()=>{
 const path="/cards/"+"a".repeat(32),origin="https://wall.example";
 assert.equal(canonicalCardURL(path,origin),origin+path);
 for(const invalid of [path+"?origin=private",path+"#post-1","//other.example"+path,"https://other.example"+path,"/cards/not-a-card"])assert.equal(canonicalCardURL(invalid,origin),"");
});

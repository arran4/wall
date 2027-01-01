import test from "node:test";
import assert from "node:assert/strict";
import {createCardTitleCounter} from "./templates/card-title-counter.mjs";

test("inactive whole-card count is delta, not id gap or unread state",()=>{
 const c=createCardTitleCounter();
 c.observe("a",99,false);
 assert.equal(c.title("Card A"),"Card A · Wall");
 c.observe("a",101,false); // reconnect or multiple rapid comments
 assert.equal(c.title("Card A"),"(2) Card A · Wall");
 c.observe("a",101,false); // repeat, edit or metadata
 c.observe("a",100,false); // stale or out of order
 assert.equal(c.title("Renamed A"),"(2) Renamed A · Wall");
 c.observe("a",103,false);
 assert.equal(c.title("Renamed A"),"(4) Renamed A · Wall");
 c.acknowledge();
 assert.equal(c.title("Renamed A"),"Renamed A · Wall");
 c.observe("a",101,false); // delayed stale snapshot cannot resurrect
 assert.equal(c.title("Renamed A"),"Renamed A · Wall");
 c.observe("a",104,true);
 assert.equal(c.title("Renamed A"),"Renamed A · Wall");
 c.observe("a",105,false);
 assert.equal(c.title("Renamed A"),"(1) Renamed A · Wall");
 c.observe("b",25,false);
 assert.equal(c.title("Card B"),"Card B · Wall");
 c.observe("b",26,false);
 assert.equal(c.title("Card B"),"(1) Card B · Wall");
 c.observe("",NaN,false);
 assert.equal(c.title("Queue"),"Queue · Wall");
});

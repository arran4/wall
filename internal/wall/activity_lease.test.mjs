import test from "node:test";
import assert from "node:assert/strict";
import {workingDelay} from "./templates/activity-lease.mjs";
test("expired or malformed Working timestamps are never presented as live",()=>{
 assert.equal(workingDelay("2000",1000),1000);
 assert.equal(workingDelay("2000",2000),0);
 assert.equal(workingDelay("2000",3000),0);
 assert.equal(workingDelay("bad",1000),0);
});

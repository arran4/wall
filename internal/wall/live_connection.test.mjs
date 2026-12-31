import test from "node:test";
import assert from "node:assert/strict";
import {createLiveConnection,LIVE_RETRY_DELAYS} from "./templates/live-connection.mjs";

function fixture({throwOpen=false,canConnect=()=>true}={}){
 let now=0,seq=0,throwNext=throwOpen;
 const timers=new Map(),sockets=[],states=[],messages=[],opened=[];
 let current,disconnects=0;
 const clock={
  setTimer(fn,ms){const id=++seq;timers.set(id,{fn,at:now+ms});return id},
  clearTimer(id){timers.delete(id)}
 };
 function advance(ms){
  const end=now+ms;
  for(;;){
   const next=[...timers].sort((a,b)=>a[1].at-b[1].at)[0];
   if(!next||next[1].at>end)break;
   now=next[1].at;timers.delete(next[0]);next[1].fn();
  }
  now=end;
 }
 class Socket{
  constructor(){this.readyState=0;this.sent=[];sockets.push(this)}
  open(){this.readyState=1;this.onopen?.()}
  message(event){this.onmessage?.({data:JSON.stringify(event)})}
  fail(){this.onerror?.();this.readyState=3;this.onclose?.()}
  close(){this.readyState=3;this.onclose?.()}
  send(data){this.sent.push(data)}
 }
 const c=createLiveConnection({
  ...clock,canConnect,openSocket:()=>{if(throwNext){throwNext=false;throw Error("network")}return new Socket},
  onSocket:socket=>{current=socket},onOpen:socket=>opened.push(socket),onMessage:(socket,event)=>messages.push({socket,event}),
  onDisconnect:()=>disconnects++,onState:state=>states.push(state)
 });
 return {c,sockets,states,messages,opened,timers,advance,current:()=>current,disconnects:()=>disconnects,phase:()=>states.at(-1)?.phase};
}
const snapshot={type:"fragment",path:"/",generation:1,html:"fixture"};

test("bounded exponential delays, no duplicate or stale active sockets, persistent exhaustion",()=>{
 const f=fixture();assert.equal(f.c.start(),true);assert.equal(f.c.start(),false);assert.equal(f.sockets.length,1);
 for(const [i,delay] of LIVE_RETRY_DELAYS.entries()){
  const previous=f.current();const stale=previous.onmessage;
  previous.open();previous.fail();
  assert.equal(f.current(),null);assert.equal(f.phase(),"retrying");
  assert.deepEqual(f.states.at(-1),{phase:"retrying",attempt:i+1,max:LIVE_RETRY_DELAYS.length,delay});
  stale({data:JSON.stringify(snapshot)});assert.equal(f.messages.length,0);
  assert.equal(f.timers.size,1);assert.equal(f.c.retry(),false);
  f.advance(delay-1);assert.equal(f.sockets.length,i+1);
  f.advance(1);assert.equal(f.sockets.length,i+2);
 }
 const final=f.current();final.fail();
 assert.equal(f.phase(),"disconnected");assert.equal(f.timers.size,0);assert.equal(f.disconnects(),LIVE_RETRY_DELAYS.length+1);
 f.advance(1000000);assert.equal(f.sockets.length,LIVE_RETRY_DELAYS.length+1);
 assert.equal(f.c.retry(),true);assert.equal(f.c.retry(),false);assert.equal(f.phase(),"retrying");
 f.current().open();f.current().message(snapshot);assert.equal(f.phase(),"live");assert.equal(f.states.at(-1).attempt,0);
 assert.equal(f.messages.length,1);
 f.c.stop();assert.equal(f.timers.size,0);
});

test("handshake flaps or malformed frames do not replenish budget; real event resets it",()=>{
 const f=fixture();f.c.start();f.current().open();f.current().message({type:"unrelated"});f.current().fail();
 f.advance(1000);f.current().open();f.current().message({type:"fragment",html:"missing subscription"});f.current().fail();
 assert.equal(f.states.at(-1).delay,2000);
 f.advance(2000);f.current().open();f.current().message(snapshot);
 assert.equal(f.phase(),"live");
 f.advance(20000);assert.deepEqual(f.current().sent,["ping"]);
 f.current().message({type:"heartbeat"});
 f.current().close();assert.equal(f.states.at(-1).delay,1000);
 assert.equal(f.timers.size,1);f.advance(1000);f.current().open();f.current().message({type:"fragment_error",path:"/",generation:2});
 assert.equal(f.phase(),"live");assert.equal(f.messages.at(-1).event.type,"fragment_error");
 f.c.stop();assert.equal(f.timers.size,0);
});

test("health watchdog detects stalled handshake/blackhole, constructor failures and stop/resume",()=>{
 const f=fixture({throwOpen:true});assert.equal(f.c.start(),false);assert.equal(f.phase(),"retrying");
 f.advance(1000);assert.equal(f.current().readyState,0);f.advance(11999);assert.ok(f.current());f.advance(1);assert.equal(f.current(),null);assert.equal(f.states.at(-1).delay,2000);
 f.advance(2000);f.current().open();f.current().message(snapshot);
 const socket=f.current();f.advance(69999);assert.equal(f.current(),socket);assert.equal(socket.sent.length,3);
 f.advance(1);assert.equal(f.current(),null);assert.equal(f.phase(),"retrying");assert.equal(f.states.at(-1).delay,1000);
 f.c.stop();assert.equal(f.timers.size,0);f.advance(10000);assert.equal(f.current(),null);
 assert.equal(f.c.start(),true);f.current().open();f.current().message(snapshot);assert.equal(f.phase(),"live");
 f.c.stop();assert.equal(f.timers.size,0);
});

test("version gate prevents a scheduled reconnect after a reload is required",()=>{
 let upgrade=false;const f=fixture({canConnect:()=>!upgrade});f.c.start();f.current().open();f.current().message(snapshot);f.current().close();upgrade=true;f.advance(1000);
 assert.equal(f.sockets.length,1);assert.equal(f.current(),null);assert.equal(f.phase(),"idle");assert.equal(f.timers.size,0);
 f.c.stop();
});

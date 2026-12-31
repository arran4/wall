// One read-only connection, one retry timer and a bounded recovery budget.
// A WebSocket handshake alone is not healthy: require an actual Wall event.
export const LIVE_RETRY_DELAYS = Object.freeze([1000, 2000, 4000, 8000]);
export function createLiveConnection({
 openSocket,onSocket=()=>{},onOpen=()=>{},onMessage=()=>{},onDisconnect=()=>{},onState=()=>{},canConnect=()=>true,
 delays=LIVE_RETRY_DELAYS,connectTimeout=12000,healthTimeout=70000,pingInterval=20000,
 setTimer=setTimeout,clearTimer=clearTimeout
}){
 let ws=null,retryTimer=null,watchTimer=null,pingTimer=null,attempt=0,running=false,recovering=false,phase="idle";
 const state=(next,delay=0)=>{
  phase=next;onState({phase,attempt,max:delays.length,delay});
 };
 function clear(name){
  const value=name==="retry"?retryTimer:name==="watch"?watchTimer:pingTimer;
  if(value!==null)clearTimer(value);
  if(name==="retry")retryTimer=null;else if(name==="watch")watchTimer=null;else pingTimer=null;
 }
 function detach(socket){
  if(!socket)return;
  socket.onopen=socket.onmessage=socket.onerror=socket.onclose=null;
  // A CLOSING transport has already stopped carrying useful messages.
  if(socket.readyState<2){try{socket.close()}catch{}}
 }
 function watch(socket,ms){
  clear("watch");
  watchTimer=setTimer(()=>{watchTimer=null;if(ws===socket)lost(socket)},ms);
 }
 function ping(socket){
  clear("ping");
  pingTimer=setTimer(()=>{
   pingTimer=null;if(ws!==socket)return;
   if(socket.readyState!==1){lost(socket);return}
   try{socket.send("ping")}catch{lost(socket);return}
   ping(socket);
  },pingInterval);
 }
 function backoff(){
  if(!running)return;
  if(attempt>=delays.length){state("disconnected");return}
  const delay=delays[attempt++];state("retrying",delay);
  retryTimer=setTimer(()=>{retryTimer=null;connect()},delay);
 }
 function lost(socket){
  if(socket!==ws||!running)return;
  clear("watch");clear("ping");clear("retry");
  ws=null;detach(socket);onSocket(null);recovering=true;onDisconnect();
  backoff();
 }
 function connect(){
  if(!running||ws||retryTimer!==null)return false;
  if(!canConnect()){state("idle");return false}
  state(recovering?"retrying":"connecting");
  let socket;
  try{socket=openSocket()}catch{lost(null);return false}
  ws=socket;onSocket(socket);
  watch(socket,connectTimeout);
  socket.onopen=()=>{
   if(socket!==ws||!running)return;
   watch(socket,healthTimeout);
   try{onOpen(socket)}catch{lost(socket);return}
   if(ws===socket&&running)ping(socket);
  };
  socket.onmessage=message=>{
   if(socket!==ws||!running)return;
   let event;try{event=JSON.parse(message.data)}catch{return}
   // fragment_error still proves server connectivity, but the application
   // separately reports the failed refresh and never replaces the view.
   if(!event||!(event.type==="heartbeat"||((event.type==="fragment_error"||event.type==="fragment"&&typeof event.html==="string")&&typeof event.path==="string"&&Number.isSafeInteger(event.generation))))return;
   if(phase!=="live"){
    attempt=0;recovering=false;state("live");
   }
   watch(socket,healthTimeout);
   onMessage(socket,event);
  };
  socket.onerror=()=>lost(socket);
  socket.onclose=()=>lost(socket);
  return true;
 }
 return {
  start(){
   if(running)return false;
   running=true;recovering=false;attempt=0;return connect();
  },
  retry(){
   // A button double-click or a late automatic callback cannot start a
   // second connection or reset the budget while recovery is in progress.
   if(!running||phase!=="disconnected"||ws||retryTimer!==null)return false;
   attempt=0;return connect();
  },
  stop(){
   running=false;recovering=false;clear("retry");clear("watch");clear("ping");
   const socket=ws;ws=null;detach(socket);onSocket(null);if(socket)onDisconnect();state("idle");
  }
 };
}

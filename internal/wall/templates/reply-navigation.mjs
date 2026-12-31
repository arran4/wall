// Presentation only; navigation is chosen by the server after its receipt.
export function replySubmitLabel(disposition,navigation,confirmed=false){
 if(disposition==="schedule"&&!confirmed)return "Preview exact wake time";
 const suffix={previous:" & previous",next:" & next",top:" & top of search",bottom:" & bottom of search",back:" & back to search"}[navigation]||"";
 if(!suffix)return disposition==="schedule"?"Post reply and schedule":disposition==="complete"?"Reply & close card":disposition==="queue_agent"?"Reply & send to agent":"Reply (keep current queue)";
 const prefix=disposition==="schedule"?"Reply, snooze":disposition==="complete"?"Reply, close card":disposition==="queue_agent"?"Reply, send to agent":"Reply";
 return prefix+suffix;
}

// One mutually exclusive disposition for the next successful action and an
// independent default. Snooze always needs a fresh preview and is never locked.
const picks=new Set(["unchanged","complete","queue_agent","schedule"]);
const directions=new Set(["stay","next","previous","top","bottom","back"]);
const validChoice=c=>c&&picks.has(c.disposition)&&typeof c.agent==="string"&&c.agent.length<=160;
const copy=c=>c&&{disposition:c.disposition,agent:c.agent};
export function createFooterChoiceModel(saved={}){
 let locked=validChoice(saved.locked)&&saved.locked.disposition!=="schedule"?copy(saved.locked):null;
 let once=validChoice(saved.once)?copy(saved.once):null;
 let navigation=directions.has(saved.navigation)?saved.navigation:null;
 return {
  snapshot:()=>({locked:copy(locked),once:copy(once),navigation}),
  effective:fallback=>copy(once||locked||fallback),
  choose(c){if(validChoice(c))once=copy(c)},
  lock(c){if(!validChoice(c)||c.disposition==="schedule")return false;locked=copy(c);once=null;return true},
  unlock(){locked=null},
  useLock(){once=null},
  direction(v){if(directions.has(v))navigation=v},
  consume(){once=null},
 }
}
export function optionSubmitLabel(disposition,navigation,confirmed=false,hasNext=true,hasPrevious=true){
 if(disposition==="schedule"&&!confirmed)return "Preview exact wake time";
 const action={complete:"Close card",queue_agent:"Send to agent",schedule:"Snooze",unchanged:""}[disposition]||"";
 const direction={next:hasNext?"next":"back to search",previous:hasPrevious?"previous":"stay here",top:"top of search",bottom:"bottom of search",back:"back to search",stay:""}[navigation]||"";
 if(!action)return direction?direction[0].toUpperCase()+direction.slice(1):"Stay here";
 return action+(direction?" & "+direction:"");
}

// Presentation only; navigation is chosen by the server after its receipt.
export function replySubmitLabel(disposition,navigation,confirmed=false){
 if(disposition==="schedule"&&!confirmed)return "Preview exact wake time";
 const suffix={previous:" & previous",next:" & next",top:" & top of search",bottom:" & bottom of search",back:" & back to search"}[navigation]||"";
 if(!suffix)return disposition==="schedule"?"Post reply and schedule":disposition==="complete"?"Reply & close card":disposition==="queue_agent"?"Reply & send to agent":disposition==="queue_owner"?"Reply & move to my queue":disposition==="queue_none"?"Reply & clear pending queue":"Reply (keep current queue)";
 const prefix=disposition==="schedule"?"Reply, snooze":disposition==="complete"?"Reply, close card":disposition==="queue_agent"?"Reply, send to agent":disposition==="queue_owner"?"Reply, move to my queue":disposition==="queue_none"?"Reply, clear pending queue":"Reply";
 return prefix+suffix;
}

// Explicit choices are remembered for this search session. A temporary
// override preserves the remembered choice and is consumed on success or
// departure from its card. Snooze is always temporary and requires a preview.
const picks=new Set(["unchanged","complete","queue_agent","queue_owner","queue_none","schedule"]);
const directions=new Set(["stay","next","previous","top","bottom","back"]);
const routes=new Set(["unchanged","queue_agent","queue_owner","queue_none"]);
const validChoice=c=>c&&picks.has(c.disposition)&&typeof c.agent==="string"&&c.agent.length<=160&&(!c.route||(c.disposition==="schedule"&&routes.has(c.route)));
const copy=c=>c&&{disposition:c.disposition,agent:(c.disposition==="queue_agent"||c.route==="queue_agent")&&!c.agent?"first_available":c.agent,...(c.route?{route:c.route}:{}),...(c.routeOnce?{routeOnce:true}:{})};
// Pure policy resolution: only explicitly selected named recipients are sticky identities.
export function resolveFooterAgent(choice,eligible){
 if(choice.disposition!=="queue_agent"&&choice.route!=="queue_agent")return {agent:"",error:""};
 const agent=choice.agent||"first_available";
 if(eligible.includes(agent))return {agent,error:""};
 return {agent:"",error:agent==="first_available"?"No eligible writing agent on this card. Choose another action.":"Saved recipient unavailable on this card. Choose an eligible recipient or another action."};
}
export function createFooterChoiceModel(saved={}){
 const remembered=saved.sticky??saved.locked;
 let sticky=validChoice(remembered)&&remembered.disposition!=="schedule"?copy(remembered):null;
 let once=validChoice(saved.once)?copy(saved.once):null;
 let navigation=directions.has(saved.navigation)?saved.navigation:null;
 return {
  snapshot:()=>({sticky:copy(sticky),once:copy(once),navigation}),
  effective:fallback=>copy(once||sticky||fallback),
  choose(c){if(!validChoice(c))return;if(once||c.disposition==="schedule")once=copy(c);else sticky=copy(c)},
  override(c){if(validChoice(c))once=copy(c)},
  cancelOverride(){once=null},
  // Snooze is a per-card action independent of the remembered route.
  composeSnooze(on,choice){
   if(on){const route=routes.has(choice.disposition)?choice.disposition:"unchanged";once=copy({disposition:"schedule",route,agent:route==="queue_agent"?choice.agent:"",routeOnce:Boolean(once&&once.disposition!=="schedule")})}
   else if(once?.disposition==="schedule"){const previous=once;once=previous.routeOnce?copy({disposition:previous.route||"unchanged",agent:previous.agent}):null}
  },
  composeRoute(choice){
   if(!validChoice(choice)||!routes.has(choice.disposition))return;
   if(once?.disposition==="schedule"){if(!once.routeOnce)sticky=copy(choice);once=copy({...once,route:choice.disposition,agent:choice.agent})}
   else if(once)once=copy(choice);else sticky=copy(choice);
  },
  composeOverride(on,current){
   if(once?.disposition==="schedule"){once=copy({...once,routeOnce:on});if(!on&&sticky&&routes.has(sticky.disposition))once=copy({...once,route:sticky.disposition,agent:sticky.agent});return;}
   if(on&&validChoice(current))once=copy(current);else if(!on)once=null;
  },
  direction(v){if(directions.has(v))navigation=v},
  consume(){once=null},
 }
}
export function optionSubmitLabel(disposition,navigation,confirmed=false,hasNext=true,hasPrevious=true){
 if(disposition==="schedule"&&!confirmed)return "Preview exact wake time";
 const action={complete:"Close card",queue_agent:"Send to agent",queue_owner:"Move to my queue",queue_none:"No pending action",schedule:"Snooze",unchanged:""}[disposition]||"";
 const direction={next:hasNext?"next":"back to search",previous:hasPrevious?"previous":"stay here",top:"top of search",bottom:"bottom of search",back:"back to search",stay:""}[navigation]||"";
 if(!action)return direction?direction[0].toUpperCase()+direction.slice(1):"Stay here";
 return action+(direction?" & "+direction:"");
}

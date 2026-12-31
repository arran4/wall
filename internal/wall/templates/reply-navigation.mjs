// Presentation only; navigation is chosen by the server after its receipt.
export function replySubmitLabel(disposition,navigation,confirmed=false){
 if(disposition==="schedule"&&!confirmed)return "Preview exact wake time";
 const suffix={previous:" & previous",next:" & next",back:" & back to search"}[navigation]||"";
 if(!suffix)return disposition==="schedule"?"Post reply and schedule":disposition==="complete"?"Reply & close card":disposition==="queue_agent"?"Reply & send to agent":"Reply (keep current queue)";
 const prefix=disposition==="schedule"?"Reply, snooze":disposition==="complete"?"Reply, close card":disposition==="queue_agent"?"Reply, send to agent":"Reply";
 return prefix+suffix;
}

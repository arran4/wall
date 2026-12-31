// Both standalone/row and reply schedules use this same progressively enhanced
// picker. No-JS forms retain all inputs and the server selects relevant values.
export function shortcutVisibleFields(kind) {
  return {amount:kind==="elapsed"||kind==="calendar",clock:kind!=="elapsed",weekday:kind==="weekday"};
}
function toggle(label,visible) {
  label.hidden=!visible;
  for(const input of label.querySelectorAll("input,select"))input.disabled=!visible;
}
export function installScheduleFields(root=document) {
  function sync() {
    for(const picker of root.querySelectorAll("[data-wake-picker]")){
      toggle(picker.querySelector("[data-custom-wake]"),picker.querySelector("[name=due_preset]").value==="custom");
    }
    for(const row of root.querySelectorAll("[data-schedule-shortcut]")){
      const kind=row.querySelector("[data-shortcut-kind]").value,fields=shortcutVisibleFields(kind);
      for(const label of row.querySelectorAll("[data-shortcut-field]"))toggle(label,fields[label.dataset.shortcutField]);
      const caption=row.querySelector("[data-shortcut-amount-label]"),text=kind==="calendar"?"Days":"Minutes";
      if(caption.textContent!==text)caption.textContent=text;
      const amount=row.querySelector("[data-shortcut-field=amount] input");
      amount.min="1";amount.max=kind==="calendar"?"365":"525600";
    }
  }
  root.addEventListener("change",event=>{if(event.target.closest("[data-wake-picker],[data-schedule-shortcut]"))sync()});
  root.addEventListener("reset",()=>queueMicrotask(sync));
  // Includes WSS fragment replacement and native modal content moving into
  // the dialog; retained input nodes keep their typed values across toggles.
  new MutationObserver(sync).observe(root.body,{childList:true,subtree:true});
  sync();
  return sync;
}

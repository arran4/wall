// Only the two explicitly enabled application accelerators. All posting
// goes through the actual form/submitter and its existing validation/receipt
// machinery, never through a separate HTTP request or a synthetic click.
export function shortcutIntent(e, {editing=false, dialogOpen=false, replyReady=false}={}){
 if(e.defaultPrevented||e.repeat||e.isComposing||e.keyCode===229||dialogOpen)return "";
 if(e.key==="?"&&!e.ctrlKey&&!e.metaKey&&!e.altKey&&!editing)return "help";
 if(e.key==="Enter"&&e.ctrlKey&&!e.metaKey&&!e.altKey&&!e.shiftKey&&replyReady)return "reply";
 return "";
}
export function installKeyboardShortcuts(doc=document){
 const help=doc.getElementById("wall-keyboard-shortcuts");
 const open=doc.querySelector("[data-keyboard-shortcuts-open]");
 if(!help||!open||typeof help.showModal!=="function")return;
 const show=()=>{
  if(doc.querySelector("dialog[open]"))return false;
  help.showModal();
  return true;
 };
 open.hidden=false;
 open.addEventListener("click",()=>{
  const menu=open.closest("details");
  if(menu){menu.open=false;menu.querySelector(":scope > summary")?.focus()}
  show();
 });
 doc.addEventListener("keydown",e=>{
  const target=e.target;
  const form=target?.closest?.("form[data-reply]");
  const composer=form?.closest("[data-disposition-controls]");
  const button=form?.closest("[data-wall-frame=card-footer]")?.querySelector("[data-reply-submit]");
  const replyReady=Boolean(form&&composer?.dataset.footerMode==="reply"&&
   target===form.elements.body&&button&&!button.hidden&&!button.matches(":disabled")&&
   !form.dataset.replySubmitting&&!form.dataset.optionSubmitting&&!form.dataset.replyPreviewing&&
   form.dataset.uploading!=="true");
  const editing=Boolean(target?.isContentEditable||target?.closest?.("input,textarea,select,[role=textbox],[role=combobox]"));
  const intent=shortcutIntent(e,{editing,dialogOpen:Boolean(doc.querySelector("dialog[open]")),replyReady});
  if(intent==="help"&&show())e.preventDefault();
  else if(intent==="reply"){
   e.preventDefault();
   form.requestSubmit(button);
  }
 });
}

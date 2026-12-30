// The field list is a template-defined whitelist, never a second query parser.
export function searchFields(form) {
 return (form.dataset?.liveSearchFields||"q").split(" ").filter(Boolean);
}
export function searchQuery(form) {
 const params=new URLSearchParams();
 for(const field of searchFields(form))if(form.elements[field])params.set(field,form.elements[field].value);
 return params.toString();
}
// Keep the query, source route, generation and live form identity together.
// Generation is allocated when the user edits, not at network dispatch.
export function isCurrentSearch(current, request, generation, route) {
 return current===request&&request.generation===generation&&request.from===route&&request.form.isConnected&&searchQuery(request.form)===request.query&&!request.controller.signal.aborted;
}
export function isSearchFragment(request,event) {
 return Boolean(request&&event.generation===request.generation&&event.path===request.path);
}

// A visible GET form can receive input before a deferred module is loaded.
// Prefer its actual value over an older session draft, then let the normal
// generation/debounce pipeline execute it once the listeners are installed.
// Hidden context fields and untouched server defaults never trigger a search.
export function restoreStartupSearch(form, route, drafts) {
 if (!form) return false;
 const edited = form.matches("form[data-live-search-fields]") && searchFields(form).some(name => {
  const field = form.elements[name];
  return field && field.type !== "hidden" && typeof field.defaultValue === "string" && field.value !== field.defaultValue;
 });
 if (edited) drafts.saveSearch(form, route);
 else drafts.restoreSearch(form, route);
 return edited;
}

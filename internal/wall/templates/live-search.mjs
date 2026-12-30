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

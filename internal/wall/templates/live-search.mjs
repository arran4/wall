// Keep the query, source route, generation and live form identity together.
// Generation is allocated when the user edits, not at network dispatch.
export function isCurrentSearch(current, request, generation, route) {
 return current===request&&request.generation===generation&&request.from===route&&request.form.isConnected&&request.form.elements.q.value===request.query&&!request.controller.signal.aborted;
}
export function isSearchFragment(request,event) {
 return Boolean(request&&event.generation===request.generation&&event.path===request.path);
}

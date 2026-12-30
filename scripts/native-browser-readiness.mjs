// Browser assertions which are followed by UI interactions must observe
// the document that is ready for those interactions, not just its parsed
// markup. Wall's imported post-block delegates install first; the socket
// constructor runs after SPA handlers and any initial origin hydration.
// A socket need not be OPEN here: offline/reconnect and fallback behavior
// are legitimate. Tests requiring a received frame assert that separately.
export const nativeDocumentReady = `document.readyState==="complete" &&
 (!document.querySelector('script[type="module"][src="/assets/wall.js"]') ||
  (document.documentElement.classList.contains("has-post-block-controls") &&
   (!document.getElementById("updates") || location.pathname==="/oauth/consent" ||
    window.historyProofSockets?.length>0)))`;

export function nativeDOMCondition(expression, {beforeReady=false}={}) {
 return beforeReady ? expression : `(${nativeDocumentReady}) && (${expression})`;
}

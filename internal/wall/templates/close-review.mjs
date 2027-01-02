// Explicit owner-reviewed closure; the server checks the complete snapshot
// and all dispositions in one transaction. Keep the current card/draft intact
// on any error, including ambiguous network results.
function sourceForm() {
 return document.querySelector('#reply form');
}
function reviewURL(trigger, dialog) {
 const url = new URL(trigger?.getAttribute('href') || dialog.dataset.url, location.href);
 const form = sourceForm();
 const origin = form?.elements.origin?.value;
 const navigation = form?.elements.reply_navigation?.value;
 if (origin) url.searchParams.set('origin', origin);
 if (navigation) url.searchParams.set('navigation', navigation);
 return url;
}
async function openReview(trigger) {
 const dialog = document.querySelector('[data-close-review-dialog]');
 if (!dialog || dialog.open) return;
 const url = reviewURL(trigger, dialog);
 const body = dialog.querySelector('[data-close-review-body]');
 body.textContent = 'Loading current unresolved comments…';
 dialog.showModal();
 try {
  const response = await fetch(url, {headers: {'X-Wall-Fragment':'1'}});
  if (!response.ok) throw new Error('Could not load current review. Reload the card and try again.');
  const parsed = new DOMParser().parseFromString(await response.text(), 'text/html');
  const content = parsed.querySelector('[data-close-review-content]');
  if (!content) throw new Error('Could not load this review. Reload the card and try again.');
  body.replaceChildren(content);
 } catch (error) {
  body.textContent = error.message;
 }
}
document.addEventListener('click', event => {
 const dismiss = event.target.closest('[data-close-review-dismiss]');
 if (dismiss) {
  const dialog = dismiss.closest('[data-close-review-dialog]');
  if (!dialog.dataset.submitting) dialog.close();
  return;
 }
 const change = event.target.closest('[data-status-change]');
 if (change?.form.elements.status?.value === 'done') {
  const link = change.form.querySelector('[data-open-close-review]');
  if (link) {
   event.preventDefault(); event.stopImmediatePropagation();
   if (document.querySelector('[data-close-review-dialog]')) openReview(link);
   else location.assign(link.href);
   return;
  }
 }
 const trigger = event.target.closest('[data-open-close-review]');
 if (!trigger || event.defaultPrevented || event.ctrlKey || event.metaKey || event.shiftKey || event.altKey) return;
 if (!document.querySelector('[data-close-review-dialog]')) return;
 event.preventDefault();
 openReview(trigger);
}, true);
document.addEventListener('click', event => {
 const link = event.target.closest('[data-close-review-cancel]');
 if (!link) return;
 const dialog = link.closest('[data-close-review-dialog]');
 if (!dialog || dialog.dataset.submitting) return;
 event.preventDefault(); dialog.close();
});
document.addEventListener('submit', async event => {
 const form = event.target;
 if (!form.matches('[data-close-review-form]')) {
  if (form.matches('[data-status-form]') && form.elements.status?.value === 'done' && document.querySelector('[data-close-review-dialog]')) {
   event.preventDefault(); event.stopImmediatePropagation(); openReview(form.querySelector('[data-open-close-review]'));
  }
  return;
 }
 const dialog = form.closest('[data-close-review-dialog]');
 if (!dialog) { event.stopImmediatePropagation(); return; } // ordinary fallback page submission
 event.preventDefault(); event.stopImmediatePropagation();
 if (dialog.dataset.submitting || !document.dispatchEvent(new CustomEvent('wall:close-review-before-submit',{cancelable:true}))) return;
 const submit = form.querySelector('[type=submit]');
 const error = form.querySelector('[data-close-review-error]');
 const fields = new URLSearchParams(new FormData(form));
 dialog.dataset.submitting = '1'; submit.disabled = true;
 const dismiss = dialog.querySelector('[data-close-review-dismiss]');
 if (dismiss) dismiss.disabled = true;
 error.hidden = true;
 try {
  const response = await fetch(form.action,{method:'POST',body:fields,headers:{'X-Wall-Close-Review':'1'}});
  if (response.status !== 204) throw new Error('Closure was not confirmed. Your choices are still here. For a stale review, cancel and reopen it; otherwise verify the fields and retry.');
  const destination = response.headers.get('X-Wall-Options-Location');
  if (!destination) throw new Error('Closure receipt is incomplete; retry the same review.');
  const detail = {destination,navigation:response.headers.get('X-Wall-Options-Navigation'),revision:response.headers.get('X-Wall-Options-Revision')};
  dialog.close();
  if (document.dispatchEvent(new CustomEvent('wall:close-review-completed',{cancelable:true,detail}))) location.assign(destination);
 } catch (err) { error.textContent = err.message; error.hidden = false; }
 finally { delete dialog.dataset.submitting; submit.disabled = false; if (dismiss) dismiss.disabled = false; }
}, true);
document.addEventListener('cancel',event=>{
 if (event.target.matches('[data-close-review-dialog][data-submitting]')) event.preventDefault();
},true);

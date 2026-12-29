// The visible author text is the only copy source. Do not use innerHTML,
// attributes containing duplicate post data, or a client-side markup parser.
export async function copyPostText(source, clipboard, selectText) {
  if (!source) return "Nothing to copy.";
  const text = source.textContent;
  try {
    if (typeof clipboard?.writeText === "function") {
      await clipboard.writeText(text);
      return "Copied.";
    }
  } catch {
    // Clipboard permissions can be denied even on a secure origin.
  }
  if (selectText(source)) return "Clipboard unavailable. Text selected; press Ctrl+C or Cmd+C.";
  return "Clipboard unavailable. Select the text to copy manually.";
}

export function togglePostWrap(block, button) {
  const wrapped = button.getAttribute("aria-pressed") !== "true";
  block.classList.toggle("wrap-lines", wrapped);
  button.setAttribute("aria-pressed", String(wrapped));
  return wrapped;
}

function selectPostText(source) {
  try {
    const disclosure=source.closest?.("details");if(disclosure)disclosure.open=true;
    const selection = window.getSelection();
    if (!selection) return false;
    const range = document.createRange();
    range.selectNodeContents(source);
    selection.removeAllRanges();
    selection.addRange(range);
    return true;
  } catch {
    return false;
  }
}

export function togglePostExpand(block, button) {
  const expanded = button.getAttribute("aria-expanded") !== "true";
  block.classList.toggle("post-block-expanded", expanded);
  button.setAttribute("aria-expanded", String(expanded));
  button.textContent = expanded ? "Show less" : "View full";
  return expanded;
}

function openPostBlock(doc, block, trigger) {
  const dialog = doc.createElement("dialog");
  if (typeof dialog.showModal !== "function") {
    togglePostExpand(block, trigger);
    return;
  }
  dialog.className = "post-block-dialog";
  dialog.setAttribute("aria-label", "Full text block");
  const heading = doc.createElement("div");
  heading.className = "post-block-dialog-heading";
  const title = doc.createElement("strong");
  title.textContent = "Full text block";
  const close = doc.createElement("button");
  close.type = "button";
  close.setAttribute("data-post-dialog-close", "");
  close.textContent = "Close";
  heading.append(title, close);
  const full = block.cloneNode(true);
  full.querySelector("[data-post-expand]")?.remove();
  const copy = full.querySelector("[data-post-copy]");
  if (copy) {
    copy.textContent = "Copy";
    copy.setAttribute("aria-label", "Copy full text");
    copy.title = "";
  }
  const status = full.querySelector("[data-post-status]");
  if (status) status.textContent = "";
  dialog.append(heading, full);
  doc.body.append(dialog);
  dialog.addEventListener("close", () => {
    dialog.remove();
    if (trigger.isConnected) trigger.focus();
    else (doc.querySelector(".card-tabs [aria-current=page]") || doc.querySelector("a.brand"))?.focus();
  }, { once: true });
  dialog.showModal();
  close.focus();
}

export function installPostBlockControls(doc, { clipboard = () => navigator.clipboard, selectText = selectPostText, schedule = setTimeout, cancel = clearTimeout } = {}) {
  doc.documentElement.classList.add("has-post-block-controls");
  const copyTimers = new WeakMap();
  const originalLabels = new WeakMap();
  const copyAttempts = new WeakMap();
  // Delegation deliberately survives server-rendered fragment replacements.
  doc.addEventListener("click", async event => {
    const button = event.target.closest?.("[data-post-copy], [data-post-wrap], [data-post-expand], [data-post-dialog-close]");
    if (!button) return;
    if (button.hasAttribute("data-post-dialog-close")) {
      button.closest("dialog")?.close();
      return;
    }
    const block = button.closest("[data-post-block]");
    if (!block) return;
    if (button.hasAttribute("data-post-expand")) {
      openPostBlock(doc, block, button);
      return;
    }
    if (button.hasAttribute("data-post-wrap")) {
      togglePostWrap(block, button);
      return;
    }
    const status = block.querySelector("[data-post-status]");
    const source = block.querySelector("[data-post-text]");
    if (!status) return;
    const prior = copyTimers.get(button);
    if (prior !== undefined) cancel(prior);
    if (!originalLabels.has(button)) originalLabels.set(button, button.getAttribute("aria-label"));
    const attempt = {};
    copyAttempts.set(button, attempt);
    const result = await copyPostText(source, clipboard(), selectText);
    if (copyAttempts.get(button) !== attempt) return;
    status.textContent = result; // Screen-reader announcement, not changing visible layout.
    const copied = result === "Copied.";
    button.textContent = copied ? "Copied" : result.includes("Text selected") ? "Selected" : "Copy";
    button.setAttribute("aria-label", copied ? "Copied" : result);
    button.title = copied ? "" : result;
    copyTimers.set(button, schedule(() => {
      if (copyAttempts.get(button) !== attempt) return;
      button.textContent = button.dataset?.copyLabel || "Copy";
      button.setAttribute("aria-label", originalLabels.get(button) || "Copy text");
      button.title = "";
      status.textContent = "";
      copyTimers.delete(button);
    }, 60_000));
  });
}

if (typeof document !== "undefined") installPostBlockControls(document);

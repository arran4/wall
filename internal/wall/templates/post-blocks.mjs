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

export function installPostBlockControls(doc, { clipboard = () => navigator.clipboard, selectText = selectPostText, schedule = setTimeout, cancel = clearTimeout } = {}) {
  doc.documentElement.classList.add("has-post-block-controls");
  const copyTimers = new WeakMap();
  const originalLabels = new WeakMap();
  const copyAttempts = new WeakMap();
  // Delegation deliberately survives server-rendered fragment replacements.
  doc.addEventListener("click", async event => {
    const button = event.target.closest?.("[data-post-copy], [data-post-wrap]");
    if (!button) return;
    const block = button.closest("[data-post-block]");
    if (!block) return;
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
      button.textContent = "Copy";
      button.setAttribute("aria-label", originalLabels.get(button) || "Copy text");
      button.title = "";
      status.textContent = "";
      copyTimers.delete(button);
    }, 60_000));
  });
}

if (typeof document !== "undefined") installPostBlockControls(document);

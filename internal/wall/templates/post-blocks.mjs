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

export function installPostBlockControls(doc, { clipboard = () => navigator.clipboard, selectText = selectPostText } = {}) {
  doc.documentElement.classList.add("has-post-block-controls");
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
    status.textContent = "";
    status.textContent = await copyPostText(source, clipboard(), selectText);
  });
}

if (typeof document !== "undefined") installPostBlockControls(document);

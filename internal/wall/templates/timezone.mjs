// Only initialize an unset server-side preference, once per page load. Never
// overwrite a manual choice (the server also enforces this atomically).
const page = document.querySelector("[data-wall][data-timezone-auto]");
if (page && !location.pathname.startsWith("/oauth/")) {
    let edited = false;
    document.addEventListener("input", () => { edited = true; }, {once: true});
    const start = location.href;
    try {
        const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
        if (timezone) {
            const result = await fetch("/settings/timezone/auto", {
                method: "POST", credentials: "same-origin",
                body: new URLSearchParams({csrf: page.dataset.timezoneAuto, timezone})
            });
            if (result.status === 204 && !edited && !document.querySelector("dialog[open]") && location.href === start) location.reload();
        }
    } catch {
        // UTC remains the functional fallback if detection fails.
    }
}

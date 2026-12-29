// Only initialize an unset server-side preference, once per page load. Never
// overwrite a manual choice (the server also enforces this atomically).
const page = document.querySelector("[data-wall][data-timezone-auto]");
if (page && !location.pathname.startsWith("/oauth/")) {
    try {
        const timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
        if (timezone) {
            // The server emits a scoped change and subscription snapshots use
            // the saved zone. Never reload the document: a late response can
            // otherwise interrupt authentication, capture, or navigation.
            await fetch("/settings/timezone/auto", {
                method: "POST", credentials: "same-origin",
                body: new URLSearchParams({csrf: page.dataset.timezoneAuto, timezone})
            });
        }
    } catch {
        // UTC remains the functional fallback if detection fails.
    }
}

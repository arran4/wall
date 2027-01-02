package wall

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

func safeWebhookEvidence(value string) bool {
	u, e := url.Parse(value)
	return e == nil && linkValid(value) && u.Scheme == "https" && u.RawQuery == "" && u.Fragment == "" && !strings.ContainsAny(value, "\r\n\x00")
}
func (a *App) actionWebhookURL(id string) string {
	return a.cfg.BaseURL + a.protocolPrefix() + webhookPath + id
}
func (a *App) webhookURLs(list []ActionWebhook) {
	for i := range list {
		list[i].URL = a.actionWebhookURL(list[i].HookID)
	}
}
func (a *App) actionWebhookDelivery(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	fail := func(code int, msg string) {
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(map[string]string{"error": msg})
	}
	id := r.PathValue("hook")
	if !tenantKeyPattern.MatchString(id) || r.URL.RawPath != "" || r.URL.RawQuery != "" {
		fail(401, "invalid_webhook")
		return
	}
	for _, h := range []string{"X-Wall-Timestamp", "X-Wall-Delivery", "X-Wall-Signature"} {
		if len(r.Header.Values(h)) != 1 {
			fail(401, "invalid_webhook")
			return
		}
	}
	body, e := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	if e != nil {
		fail(413, "request_too_large")
		return
	}
	var in ActionWebhookDelivery
	if !bytes.HasPrefix(bytes.TrimSpace(body), []byte("{")) {
		fail(400, "invalid_delivery")
		return
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.DisallowUnknownFields()
	if e = dec.Decode(&in); e != nil || dec.Decode(new(any)) != io.EOF {
		fail(400, "invalid_delivery")
		return
	}
	out, e := a.store.deliverActionWebhook(id, a.protocolPrefix()+webhookPath+id, r.Header.Get("X-Wall-Timestamp"), r.Header.Get("X-Wall-Delivery"), r.Header.Get("X-Wall-Signature"), body, in)
	switch {
	case errors.Is(e, ErrScope) || errors.Is(e, ErrNotFound):
		fail(401, "invalid_webhook")
	case errors.Is(e, ErrConflict):
		fail(409, "delivery_conflict")
	case errors.Is(e, ErrInvalid):
		fail(400, "invalid_delivery")
	case e != nil:
		fail(500, "delivery_failed")
	default:
		a.changed("")
		_ = json.NewEncoder(w).Encode(out)
	}
}
func (a *App) createWebhookBrowser(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"revision", "event_id", "label", "rule_text", "expires_hours", "issued_ms"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	rev, e := strconv.ParseInt(r.FormValue("revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	hours, e := strconv.ParseInt(r.FormValue("expires_hours"), 10, 64)
	if e != nil || hours < 1 || hours > 8760 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	// A native form retry must produce the original digest even as time passes.
	issued, e := strconv.ParseInt(r.FormValue("issued_ms"), 10, 64)
	if e != nil || issued < 1 || issued > a.store.stamp() {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	x, e := a.store.CreateActionWebhook(owner, ActionWebhookInput{CardID: r.PathValue("id"), ExpectedRevision: rev, EventID: r.FormValue("event_id"), Label: r.FormValue("label"), RuleText: r.FormValue("rule_text"), ExpiresMS: issued + hours*int64(time.Hour/time.Millisecond)})
	if e != nil {
		if errors.Is(e, ErrInvalid) {
			a.browserError(w, r, 400, e.Error())
			return
		}
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	fmt.Fprintf(w, `<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Action webhook created · Wall</title></head><body><h1>Action webhook created</h1><p>Callback URL: <code>%s</code></p><p>Hook ID: <code>%s</code></p>`, html.EscapeString(a.actionWebhookURL(x.HookID)), html.EscapeString(x.HookID))
	if x.SigningSecret != "" {
		fmt.Fprintf(w, `<p>Signing secret (shown once, hex encoded): <code>%s</code></p><p>Store it securely. Never put it in a URL, card comment, or log.</p>`, html.EscapeString(x.SigningSecret))
	} else {
		fmt.Fprint(w, `<p>The signing secret is not repeated. If it was lost, revoke this callback and create a replacement.</p>`)
	}
	fmt.Fprintf(w, `<p><a href="/cards/%s?tab=rules">Return to rules</a></p></body></html>`, html.EscapeString(x.CardID))
}
func (a *App) revokeWebhookBrowser(w http.ResponseWriter, r *http.Request, s Session) {
	if e := a.store.RevokeActionWebhook(owner, r.PathValue("id"), r.PathValue("hook")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, "/cards/"+r.PathValue("id")+"?tab=rules", 303)
}

func (a *App) updateWebhookBrowser(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"revision", "label", "issued_ms"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	if len(r.PostForm["expires_hours"]) > 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	rev, e := strconv.ParseInt(r.FormValue("revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	label := r.FormValue("label")
	in := ActionWebhookMetadataInput{CardID: r.PathValue("id"), HookID: r.PathValue("hook"), ExpectedRevision: rev, Label: &label}
	if raw := r.FormValue("expires_hours"); raw != "" {
		hours, e := strconv.ParseInt(raw, 10, 64)
		if e != nil || hours < 1 || hours > 8760 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		issued, e := strconv.ParseInt(r.FormValue("issued_ms"), 10, 64)
		if e != nil || issued < 1 || issued > a.store.stamp() {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		expiry := issued + hours*int64(time.Hour/time.Millisecond)
		in.ExpiresMS = &expiry
	}
	if _, e = a.store.UpdateActionWebhookMetadata(owner, in); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, "/cards/"+in.CardID+"?tab=rules", 303)
}

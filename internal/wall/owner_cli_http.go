package wall

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
)

// A CLI credential is never accepted via cookies, query parameters, or the
// standard MCP agent credential. Browser requests with Origin are excluded.
func cliBearer(r *http.Request) string {
	if r.Header.Get("Origin") != "" || len(r.Header.Values("Authorization")) != 1 {
		return ""
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(tok, cliTokenPrefix) {
		return ""
	}
	return tok
}

func (a *App) cliRoutes(m *http.ServeMux) {
	if !a.oauthEnabled() {
		return
	}
	a.cliDeviceRoutes(m)
	m.HandleFunc("POST /account/cli-tokens", a.action(a.createCLIToken))
	m.HandleFunc("POST /account/cli-tokens/revoke", a.action(a.revokeCLIToken))
	m.HandleFunc("GET /api/v1/cli/identity", a.cliIdentity)
	m.HandleFunc("POST /api/v1/cli/revoke", a.cliRevoke)
	m.HandleFunc("POST /api/v1/cli/cards/{id}/posts", a.cliPost)
	m.HandleFunc("GET /api/v1/cli/cards/{id}/attachments", a.cliAttachments)
	m.HandleFunc("GET /api/v1/cli/cards/{id}/attachments/{attachment}", a.cliDownload)
}

func (a *App) createCLIToken(w http.ResponseWriter, r *http.Request, s Session) {
	if !a.passkeyThrottle(w) {
		return
	}
	// Explicit selection is required for unrestricted card append permission.
	scope := r.PostForm.Get("scope")
	if scope != "card" && scope != "all" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	days, err := strconv.Atoi(r.PostForm.Get("days"))
	if err != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	_, token, err := a.store.issueCLI(s, r.PostForm.Get("current"), r.PostForm.Get("factor"), r.PostForm.Get("name"), strings.TrimSpace(r.PostForm.Get("card_id")), scope == "all", days, r.PostForm.Get("permission"))
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	a.draw(w, r, pageData{Title: "Account", View: "account", CSRF: s.CSRF, Token: token})
}

func (a *App) revokeCLIToken(w http.ResponseWriter, r *http.Request, s Session) {
	if err := a.store.revokeCLI(s, r.PostForm.Get("id")); err != nil {
		a.browserFail(w, r, err)
		return
	}
	http.Redirect(w, r, settingsAccountPath, http.StatusSeeOther)
}

func cliAPIError(w http.ResponseWriter, status int, code string) {
	oauthJSON(w, status, map[string]string{"error": code})
}

func cliAPIStoreError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, errAttachmentLimit):
		cliAPIError(w, 413, "request_too_large")
	case errors.Is(e, errAttachmentDisk):
		cliAPIError(w, 507, "insufficient_storage")
	case errors.Is(e, ErrScope):
		cliAPIError(w, 403, "scope_denied")
	case errors.Is(e, ErrNotFound):
		cliAPIError(w, 404, "card_not_found")
	case errors.Is(e, ErrConflict):
		cliAPIError(w, 409, "conflict")
	case errors.Is(e, ErrInvalid):
		cliAPIError(w, 400, "invalid_request")
	default:
		cliAPIError(w, 500, "server_error")
	}
}

func (a *App) cliAuthenticate(w http.ResponseWriter, r *http.Request) (string, cliGrant, bool) {
	tok := cliBearer(r)
	v, err := a.store.authenticateCLI(tok)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Wall CLI"`)
		cliAPIError(w, 401, "invalid_cli_token")
		return "", cliGrant{}, false
	}
	return tok, v, true
}

func (a *App) cliIdentity(w http.ResponseWriter, r *http.Request) {
	_, v, ok := a.cliAuthenticate(w, r)
	if !ok {
		return
	}
	oauthJSON(w, 200, map[string]any{"origin": a.cfg.BaseURL, "tenant_id": a.cfg.TenantID, "account": a.store.AccountName(), "scope": v.scopes(), "credential": v})
}

func (a *App) cliRevoke(w http.ResponseWriter, r *http.Request) {
	tok, _, ok := a.cliAuthenticate(w, r)
	if !ok {
		return
	}
	if err := a.store.revokeCLISelf(tok); err != nil {
		cliAPIStoreError(w, err)
		return
	}
	oauthJSON(w, 200, map[string]bool{"revoked": true})
}

func (a *App) cliPost(w http.ResponseWriter, r *http.Request) {
	tok, v, ok := a.cliAuthenticate(w, r)
	if !ok {
		return
	}
	card := r.PathValue("id")
	if !v.canAppend() || (v.CardID != "" && v.CardID != card) {
		cliAPIError(w, 403, "scope_denied")
		return
	}
	a.withResultMultipart(w, r, map[string]bool{"body": true, "event_id": true}, func(files []FileInput, limits AttachmentLimits) {
		// Use only parsed multipart values; never pull token/event IDs out of URLs.
		out, err := a.store.appendCLI(tok, card, firstCLIValue(r, "body"), firstCLIValue(r, "event_id"), files, limits)
		if err != nil {
			cliAPIStoreError(w, err)
			return
		}
		out.CardURL = a.cfg.BaseURL + "/cards/" + card
		out.PostURL = a.cfg.BaseURL + postURL(card, out.ID)
		for i := range out.Attachments {
			out.Attachments[i].URL = a.cfg.BaseURL + out.Attachments[i].URL
		}
		if !out.Replayed {
			a.changed(card)
		}
		status := 201
		if out.Replayed {
			status = 200
		}
		oauthJSON(w, status, out)
	})
}

func firstCLIValue(r *http.Request, name string) string {
	vs := r.MultipartForm.Value[name]
	if len(vs) == 1 {
		return vs[0]
	}
	return ""
}

// Shared bounded multipart spool for owner CLI and one-job result uploads.
// Each caller authenticates before streaming and rechecks at commit.
func (a *App) withResultMultipart(w http.ResponseWriter, r *http.Request, allowed map[string]bool, commit func([]FileInput, AttachmentLimits)) {
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "multipart/form-data") {
		cliAPIError(w, 415, "multipart_required")
		return
	}
	limits := mcpDirectLimits(a.cfg.Attachments)
	requestLimit := limits.MaxTotalBytes + (1 << 20)
	expected := r.ContentLength
	if expected < 0 {
		expected = requestLimit
	}
	if expected > requestLimit {
		cliAPIError(w, 413, "request_too_large")
		return
	}
	// Reserve temporary and final bytes, using the same bounded browser spool
	// and fixed-size attachment insertion code. Recheck credential under lock.
	release, err := a.store.reserveAttachmentDisk(expected, expected)
	if err != nil {
		cliAPIError(w, 507, "insufficient_storage")
		return
	}
	defer release()
	setAttachmentDeadline(w, a.cfg.Attachments.Timeout)
	r.Body = http.MaxBytesReader(w, r.Body, requestLimit)
	err = r.ParseMultipartForm(1 << 20)
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}
	if err != nil {
		var capErr *http.MaxBytesError
		if errors.As(err, &capErr) {
			cliAPIError(w, 413, "request_too_large")
		} else {
			cliAPIError(w, 400, "invalid_multipart")
		}
		return
	}
	for name, vs := range r.MultipartForm.Value {
		if !allowed[name] || len(vs) != 1 {
			cliAPIError(w, 400, "invalid_request")
			return
		}
	}
	for name := range r.MultipartForm.File {
		if name != "files" {
			cliAPIError(w, 400, "invalid_request")
			return
		}
	}
	headers := r.MultipartForm.File["files"]
	if err = validateAttachmentFiles(headers, limits); err != nil {
		cliAPIStoreError(w, err)
		return
	}
	var files []FileInput
	for _, fh := range headers {
		f, e := fh.Open()
		if e != nil {
			cliAPIStoreError(w, e)
			return
		}
		defer f.Close()
		h := sha256.New()
		n, e := io.Copy(h, f)
		if e != nil || n != fh.Size {
			cliAPIStoreError(w, ErrInvalid)
			return
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			cliAPIStoreError(w, e)
			return
		}
		files = append(files, FileInput{Name: fh.Filename, Size: n, SHA256: hex.EncodeToString(h.Sum(nil)), Reader: f})
	}
	commit(files, limits)
}

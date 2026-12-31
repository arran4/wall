package wall

import (
	"net/http"
	"strings"
)

// The secret is accepted only in Authorization, never a query/path/cookie.
// The returned URL uses a client-only fragment; send its secret as the header.
func jobUploadBearer(r *http.Request) string {
	if r.Header.Get("Origin") != "" || len(r.Header.Values("Authorization")) != 1 || r.URL.RawQuery != "" {
		return ""
	}
	tok, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || !strings.HasPrefix(tok, jobUploadPrefix) {
		return ""
	}
	return tok
}

func (a *App) jobUploadRoutes(m *http.ServeMux) {
	if !a.oauthEnabled() {
		return
	}
	m.HandleFunc("POST /api/v1/job-results/{id}", a.jobUploadPost)
	m.HandleFunc("POST /account/job-uploads/revoke", a.action(a.ownerRevokeJobUpload))
}

func (a *App) jobUploadPost(w http.ResponseWriter, r *http.Request) {
	id, token := r.PathValue("id"), jobUploadBearer(r)
	v, err := a.store.authenticateJobUpload(id, token)
	if err != nil {
		w.Header().Set("WWW-Authenticate", `Bearer realm="Wall job result"`)
		cliAPIError(w, http.StatusUnauthorized, "invalid_job_upload")
		return
	}
	a.withResultMultipart(w, r, map[string]bool{"body": true}, func(files []FileInput, limits AttachmentLimits) {
		out, err := a.store.submitJobUpload(id, token, firstCLIValue(r, "body"), files, limits)
		if err != nil {
			cliAPIStoreError(w, err)
			return
		}
		out.CardURL = a.cardCanonicalURL(v.CardID)
		out.PostURL = a.postCanonicalURL(v.CardID, out.ID)
		for i := range out.Attachments {
			out.Attachments[i].URL = a.cfg.BaseURL + out.Attachments[i].URL
		}
		status := http.StatusCreated
		if out.Replayed {
			status = http.StatusOK
		} else {
			a.changed(v.CardID)
		}
		oauthJSON(w, status, out)
	})
}

func (a *App) ownerRevokeJobUpload(w http.ResponseWriter, r *http.Request, s Session) {
	if err := a.store.revokeJobUpload(owner, s, JobUploadSelector{ID: r.PostForm.Get("id")}); err != nil {
		a.browserFail(w, r, err)
		return
	}
	http.Redirect(w, r, settingsAccountPath, http.StatusSeeOther)
}

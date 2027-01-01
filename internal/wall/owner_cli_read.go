package wall

import (
	"crypto/sha256"
	"encoding/hex"
	"io"
	"mime"
	"net/http"
	"strconv"
	"time"
)

func (s *Store) cliReadGrantLocked(token, card string) error {
	v, e := cliGrantTx(s.db, token, s.stamp())
	if e != nil {
		return e
	}
	if !v.canRead() || (v.CardID != "" && v.CardID != card) {
		return ErrScope
	}
	_, e = getCard(s.db, owner, card)
	return e
}
func (s *Store) listCLIAttachments(token string, filter CardEvidenceFilter) (CardEvidencePage, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.cliReadGrantLocked(token, filter.ID); e != nil {
		return CardEvidencePage{}, e
	}
	return s.listCardEvidenceLocked(owner, filter)
}
func (s *Store) spoolCLI(token, card, id string) (AttachmentRef, *attachmentSpool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if e := s.cliReadGrantLocked(token, card); e != nil {
		return AttachmentRef{}, nil, e
	}
	return s.spoolAttachmentLocked(owner, id, card)
}
func (a *App) cliAttachments(w http.ResponseWriter, r *http.Request) {
	token, v, ok := a.cliAuthenticate(w, r)
	if !ok {
		return
	}
	if !v.canRead() {
		cliAPIError(w, 403, "scope_denied")
		return
	}
	filter := CardEvidenceFilter{ID: r.PathValue("id"), Search: r.URL.Query().Get("search")}
	for key, target := range map[string]*int{"limit": &filter.Limit, "offset": &filter.Offset} {
		if raw := r.URL.Query().Get(key); raw != "" {
			val, e := strconv.Atoi(raw)
			if e != nil {
				cliAPIError(w, 400, "invalid_request")
				return
			}
			*target = val
		}
	}
	out, e := a.store.listCLIAttachments(token, filter)
	if e != nil {
		cliAPIStoreError(w, e)
		return
	}
	oauthJSON(w, 200, out)
}
func (a *App) cliDownload(w http.ResponseWriter, r *http.Request) {
	tok, v, ok := a.cliAuthenticate(w, r)
	if !ok {
		return
	}
	if !v.canRead() {
		cliAPIError(w, 403, "scope_denied")
		return
	}
	setAttachmentDeadline(w, a.cfg.Attachments.Timeout)
	// Only complete downloads: the client verifies length and digest before
	// making the destination visible. No partial payloads or attachment URL redirects.
	if r.Header.Get("Range") != "" {
		cliAPIError(w, 400, "invalid_request")
		return
	}
	ref, f, e := a.store.spoolCLI(tok, r.PathValue("id"), r.PathValue("attachment"))
	if e != nil {
		cliAPIStoreError(w, e)
		return
	}
	defer f.Close()
	h := sha256.New()
	n, e := io.Copy(h, f)
	if e != nil || n != ref.Size {
		cliAPIError(w, 500, "server_error")
		return
	}
	if _, e = f.Seek(0, io.SeekStart); e != nil {
		cliAPIError(w, 500, "server_error")
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": ref.Name}))
	w.Header().Set("X-Wall-Content-SHA256", hex.EncodeToString(h.Sum(nil)))
	http.ServeContent(w, r, ref.Name, time.Time{}, f)
}

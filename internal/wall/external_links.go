package wall

import (
	"database/sql"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

const (
	externalLinksExisting = "existing"
	externalLinksNewTab   = "new-tab"
	externalLinksSameTab  = "same-tab"
)

func validExternalLinkMode(mode string) bool {
	switch mode {
	case externalLinksExisting, externalLinksNewTab, externalLinksSameTab:
		return true
	default:
		return false
	}
}

// Use the stored per-principal preference in each account's independent Store.
// Existing databases already contain user_preferences; no migration or
// preference initialization is required.
func (s *Store) externalLinkMode(p Principal) (string, error) {
	if !p.Owner {
		return externalLinksExisting, ErrScope
	}
	var mode string
	err := s.db.QueryRow("SELECT value FROM user_preferences WHERE principal=? AND name='external_links'", p.ID).Scan(&mode)
	if errors.Is(err, sql.ErrNoRows) {
		return externalLinksExisting, nil
	}
	if err != nil {
		return externalLinksExisting, err
	}
	if !validExternalLinkMode(mode) {
		return externalLinksExisting, ErrInvalid
	}
	return mode, nil
}

func (s *Store) setExternalLinkMode(p Principal, mode string) error {
	if !p.Owner {
		return ErrScope
	}
	if !validExternalLinkMode(mode) {
		return ErrInvalid
	}
	_, err := s.db.Exec("INSERT INTO user_preferences(principal,name,value) VALUES(?,'external_links',?) ON CONFLICT(principal,name) DO UPDATE SET value=excluded.value", p.ID, mode)
	return err
}

func (a *App) externalLinksPage(w http.ResponseWriter, r *http.Request, s Session) {
	a.draw(w, r, pageData{Title: "External links", View: "external-links-settings", CSRF: s.CSRF})
}

func (a *App) saveExternalLinks(w http.ResponseWriter, r *http.Request, s Session) {
	values := r.PostForm["external_links"]
	if len(values) != 1 || !validExternalLinkMode(values[0]) {
		a.browserError(w, r, http.StatusBadRequest, "Choose a valid external link-opening preference.")
		return
	}
	if err := a.store.setExternalLinkMode(owner, values[0]); err != nil {
		a.fail(w, err)
		return
	}
	a.changed("")
	http.Redirect(w, r, settingsExternalLinksPath, http.StatusSeeOther)
}

func (a *App) readExternalLinkMode() string {
	mode, err := a.store.externalLinkMode(owner)
	if err != nil {
		slog.Error("external links preference", "error", err)
	}
	return mode
}

// Only absolute and scheme-relative HTTP(S) destinations on a different
// origin are affected. Relative and fragment-only links, same-origin links,
// mailto and other non-web schemes retain their existing presentation.
// The preference is not a URL sanitizer: renderers retain their existing URL
// validation and HTML escaping.
func isExternalWebLink(origin, destination string) bool {
	u, err := url.Parse(destination)
	if err != nil || u.Hostname() == "" {
		return false
	}
	base, err := url.Parse(origin)
	if err != nil || base.Hostname() == "" {
		return false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme == "" {
		scheme = strings.ToLower(base.Scheme)
	}
	if scheme != "http" && scheme != "https" {
		return false
	}
	baseScheme := strings.ToLower(base.Scheme)
	port := func(u *url.URL, scheme string) string {
		if p := u.Port(); p != "" {
			return p
		}
		if scheme == "https" {
			return "443"
		}
		return "80"
	}
	return scheme != baseScheme || !strings.EqualFold(u.Hostname(), base.Hostname()) || port(u, scheme) != port(base, baseScheme)
}

// The historical target differs by surface (Markdown uses the same tab,
// typed external references use a new tab). Preserve it in the existing mode
// and for internal links, regardless of the configured preference.
func externalLinkNewTab(origin, destination, mode string, existing bool) bool {
	if isExternalWebLink(origin, destination) {
		switch mode {
		case externalLinksNewTab:
			return true
		case externalLinksSameTab:
			return false
		}
	}
	return existing
}

package wall

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
)

var tenantKeyPattern = regexp.MustCompile("^[a-f0-9]{32}$")

// tenantBoundary selects a completely independent App and Store before
// entering a handler. A locator is never proof of authorization. This
// boundary intentionally does not expose account creation yet.
type tenantBoundary struct {
	first    *App
	apps     map[string]*App
	handlers map[*App]http.Handler
}

func newTenantBoundary(first *App, others map[string]*App) (*tenantBoundary, error) {
	if first == nil || first.cfg.TenantID != "" {
		return nil, ErrInvalid
	}
	b := &tenantBoundary{first: first, apps: make(map[string]*App), handlers: map[*App]http.Handler{first: first.Handler()}}
	names := map[string]bool{strings.ToLower(first.store.AccountName()): true}
	for id, app := range others {
		if !tenantKeyPattern.MatchString(id) || app == nil || app == first || app.cfg.BaseURL != first.cfg.BaseURL || app.cfg.TenantID != id {
			return nil, ErrInvalid
		}
		name := app.store.AccountName()
		if name == "" || names[strings.ToLower(name)] {
			return nil, ErrConflict
		}
		for previous := range b.handlers {
			if previous.store == app.store {
				return nil, ErrConflict
			}
		}
		names[strings.ToLower(name)] = true
		b.apps[id] = app
		b.handlers[app] = app.Handler()
	}
	return b, nil
}

// selectSession rejects ambiguity rather than choosing a different tenant.
// The existing random opaque cookie continues to work on the original DB.
func (b *tenantBoundary) selectSession(r *http.Request) (*App, error) {
	c, e := r.Cookie("wall_session")
	if e != nil {
		return nil, ErrScope
	}
	var match *App
	for app := range b.handlers {
		if _, e = app.store.Session(c.Value); e == nil {
			if match != nil {
				return nil, ErrConflict
			}
			match = app
		}
	}
	if match == nil {
		return nil, ErrScope
	}
	return match, nil
}

func (b *tenantBoundary) selectBearer(r *http.Request) (*App, error) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok {
		return nil, ErrScope
	}
	var match *App
	for app := range b.handlers {
		if _, _, e := app.authenticateMCP(token); e == nil {
			if match != nil {
				return nil, ErrConflict
			}
			match = app
		}
	}
	if match == nil {
		return nil, ErrScope
	}
	return match, nil
}

// serveAuthenticated selects the tenant for ordinary browser routes and
// authenticated media retrieval. OAuth and login routes require their own
// explicit routing, so this method is not yet a production handler.
func (b *tenantBoundary) serveAuthenticated(w http.ResponseWriter, r *http.Request) {
	app, e := b.selectSession(r)
	if e == nil {
		b.handlers[app].ServeHTTP(w, r)
		return
	}
	if errors.Is(e, ErrConflict) {
		http.Error(w, "invalid session", http.StatusUnauthorized)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/attachments/") || strings.HasPrefix(r.URL.Path, "/images/") {
		if app, e = b.selectBearer(r); e == nil {
			b.handlers[app].ServeHTTP(w, r)
			return
		}
		http.NotFound(w, r)
		return
	}
	http.Error(w, "sign in required", http.StatusUnauthorized)
}

// serveProtocol routes an explicit tenant protocol endpoint. The locator
// selects only an app, and the app still authenticates cookies or tokens.
func (b *tenantBoundary) serveProtocol(w http.ResponseWriter, r *http.Request) {
	path := r.URL.Path
	var key, rest string
	if strings.HasPrefix(path, "/t/") {
		key, rest, _ = strings.Cut(strings.TrimPrefix(path, "/t/"), "/")
		rest = "/" + rest
		if !strings.HasPrefix(rest, webhookPath) && rest != "/cli-login" && !strings.HasPrefix(rest, "/api/v1/cli/device/") && rest != "/mcp" && rest != "/login" && !passkeyLoginRoute(rest) && !strings.HasPrefix(rest, "/oauth/") {
			http.NotFound(w, r)
			return
		}
	} else {
		for _, prefix := range []string{"/.well-known/oauth-protected-resource/t/", "/.well-known/oauth-authorization-server/t/"} {
			if strings.HasPrefix(path, prefix) {
				key, rest, _ = strings.Cut(strings.TrimPrefix(path, prefix), "/")
				if prefix == "/.well-known/oauth-protected-resource/t/" && rest == "mcp" {
					rest = "/.well-known/oauth-protected-resource/mcp"
				} else if prefix == "/.well-known/oauth-authorization-server/t/" && rest == "" {
					rest = "/.well-known/oauth-authorization-server"
				} else {
					http.NotFound(w, r)
					return
				}
				break
			}
		}
	}
	app := b.apps[key]
	if app == nil || r.URL.RawPath != "" {
		http.NotFound(w, r)
		return
	}
	// The routing prefix is removed only from the internal routing path.
	next := r.Clone(r.Context())
	next.URL.Path = rest
	next.URL.RawPath = ""
	b.handlers[app].ServeHTTP(w, next)
}

// CLI tokens are independent from both session and agent bearer routing.
func (b *tenantBoundary) selectCLI(r *http.Request) (*App, error) {
	token := cliBearer(r)
	if token == "" {
		return nil, ErrScope
	}
	var match *App
	for app := range b.handlers {
		if !app.oauthEnabled() {
			continue
		}
		if _, err := app.store.authenticateCLI(token); err == nil {
			if match != nil {
				return nil, ErrConflict
			}
			match = app
		}
	}
	if match == nil {
		return nil, ErrScope
	}
	return match, nil
}

// A result capability belongs to one independent tenant. No other tenant or
// credential kind is selected by a card/job ID or a browser session.
func (b *tenantBoundary) selectJobUpload(r *http.Request) (*App, error) {
	token := jobUploadBearer(r)
	id := strings.TrimPrefix(r.URL.Path, "/api/v1/job-results/")
	if token == "" || !tenantKeyPattern.MatchString(id) {
		return nil, ErrScope
	}
	var match *App
	for app := range b.handlers {
		if !app.oauthEnabled() {
			continue
		}
		if _, err := app.store.authenticateJobUpload(id, token); err == nil {
			if match != nil {
				return nil, ErrConflict
			}
			match = app
		}
	}
	if match == nil {
		return nil, ErrScope
	}
	return match, nil
}

func (b *tenantBoundary) selectAgentCLI(r *http.Request) (*App, error) {
	if agentCLIBearer(r) == "" {
		return nil, ErrScope
	}
	var match *App
	for app := range b.handlers {
		if !app.oauthEnabled() {
			continue
		}
		if _, _, e := app.agentCLIAuth(r); e == nil {
			if match != nil {
				return nil, ErrConflict
			}
			match = app
		}
	}
	if match == nil {
		return nil, ErrScope
	}
	return match, nil
}

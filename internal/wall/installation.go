package wall

import (
	"crypto/subtle"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Installation owns the immutable routing snapshot and installation-only
// invitation catalog. An account's Store/App, including WSS hub, is never
// shared with another account. The original database remains in place.
type Installation struct {
	mu        sync.Mutex
	registry  *tenantRegistry
	first     *App
	boundary  *tenantBoundary
	nextLogin time.Time
}

func NewInstallation(firstStore *Store, cfg Config, dir string) (*Installation, error) {
	first, e := NewApp(firstStore, cfg)
	if e != nil {
		return nil, e
	}
	reg, e := openTenantRegistry(dir)
	if e != nil {
		return nil, e
	}
	i := &Installation{first: first, registry: reg}
	apps := map[string]*App{}
	fail := func(e error) (*Installation, error) {
		for _, a := range apps {
			a.store.Close()
		}
		reg.close()
		return nil, e
	}
	rows, e := reg.db.Query("SELECT id FROM tenants ORDER BY id")
	if e != nil {
		return fail(e)
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			return fail(e)
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return fail(e)
	}
	if len(ids) > 0 && (!firstStore.HasOwner() || firstStore.AccountName() == "") {
		return fail(fmt.Errorf("existing installation owner account is missing"))
	}
	for _, id := range ids {
		if !tenantKeyPattern.MatchString(id) {
			return fail(ErrInvalid)
		}
		tenantDir := filepath.Join(dir, "tenant-"+id)
		for _, path := range []string{tenantDir, filepath.Join(tenantDir, "wall.sqlite")} {
			info, e := os.Lstat(path)
			if e != nil || info.Mode()&os.ModeSymlink != 0 {
				return fail(fmt.Errorf("missing or unsafe tenant storage"))
			}
			if path == tenantDir && !info.IsDir() || path != tenantDir && !info.Mode().IsRegular() {
				return fail(ErrInvalid)
			}
		}
		store, e := openTenantStore(tenantDir)
		if e != nil {
			return fail(e)
		}
		store.disk = firstStore.disk
		tcfg := cfg
		tcfg.TenantID = id
		tcfg.BootstrapToken = ""
		app, e := NewApp(store, tcfg)
		if e != nil {
			store.Close()
			return fail(e)
		}
		apps[id] = app
	}
	first.installation = i
	i.boundary, e = newTenantBoundary(first, apps)
	if e != nil {
		return fail(e)
	}
	// A real runtime version is supplied by the installed binary. Apply each
	// tenant-local invalidation before exposing any web or protocol route.
	for a := range i.boundary.handlers {
		if e = a.store.prepareBrowserSessions(cfg.Version); e != nil {
			return fail(e)
		}
	}
	return i, nil
}
func (i *Installation) Close() error {
	i.mu.Lock()
	defer i.mu.Unlock()
	var e error
	for _, a := range i.boundary.apps {
		e = errors.Join(e, a.store.Close())
	}
	return errors.Join(e, i.registry.close())
}
func (i *Installation) PruneExpiredUploads() error {
	i.mu.Lock()
	b := i.boundary
	i.mu.Unlock()
	var e error
	for a := range b.handlers {
		e = errors.Join(e, a.store.PruneExpiredUploads())
	}
	return e
}
func (i *Installation) available(username string, except *App) bool {
	for a := range i.boundary.handlers {
		if a != except && strings.EqualFold(a.store.AccountName(), username) {
			return false
		}
	}
	return true
}
func (i *Installation) loginAllowed(w http.ResponseWriter) bool {
	now := time.Now()
	if now.Before(i.nextLogin) {
		w.Header().Set("Retry-After", "1")
		http.Error(w, "Try again shortly", 429)
		return false
	}
	i.nextLogin = now.Add(time.Second)
	return true
}
func (i *Installation) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		i.mu.Lock()
		b := i.boundary
		// Only potentially identity-changing operations hold the routing lock.
		// Browser/WSS and arbitrary attachment streams never hold it.
		path := r.URL.Path
		if r.Method == "POST" && (path == "/login" || passkeyLoginRoute(path) || tenantPasskeyLoginRoute(path) || path == "/account" || path == "/bootstrap" || path == "/invite" || strings.HasPrefix(path, "/invitations") || strings.HasPrefix(path, "/t/") && strings.HasSuffix(path, "/login")) {
			defer i.mu.Unlock()
			if path == "/login" || strings.HasSuffix(path, "/login") || passkeyLoginRoute(path) || tenantPasskeyLoginRoute(path) || path == "/invite" {
				if !i.loginAllowed(w) {
					return
				}
			}
			if path == "/login" || path == "/login/passkey/begin" {
				if !i.first.sameOrigin(r) {
					http.Error(w, "Invalid origin", 403)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, 8192)
				if e := r.ParseForm(); e != nil {
					http.Error(w, "Invalid form", 400)
					return
				}
				app := i.first
				for a := range b.handlers {
					if r.PostForm.Get("oauth") == "" && r.PostForm.Get("next") != "/cli-login" && a.store.AccountName() == r.PostForm.Get("username") {
						app = a
						break
					}
				}
				b.handlers[app].ServeHTTP(w, r)
				return
			}
			if path == "/account" {
				app, e := b.selectSession(r)
				if e != nil {
					http.Error(w, "Sign in required", 401)
					return
				}
				if !app.sameOrigin(r) {
					http.Error(w, "Invalid origin", 403)
					return
				}
				r.Body = http.MaxBytesReader(w, r.Body, 8192)
				if e = r.ParseForm(); e != nil {
					http.Error(w, "Invalid form", 400)
					return
				}
				// Verify CSRF before consulting global account names.
				s, _ := app.session(r)
				if subtle.ConstantTimeCompare([]byte(s.CSRF), []byte(r.PostForm.Get("csrf"))) != 1 {
					http.Error(w, "Invalid form", 403)
					return
				}
				if !i.available(r.PostForm.Get("username"), app) {
					app.browserError(w, r, 400, "Username unavailable.")
					return
				}
				b.handlers[app].ServeHTTP(w, r)
				return
			}
		} else {
			i.mu.Unlock()
		}
		switch {
		case strings.HasPrefix(path, "/api/v1/agent-cli/"):
			app, e := b.selectAgentCLI(r)
			if e != nil {
				invalidAgentCLI(w)
				return
			}
			b.handlers[app].ServeHTTP(w, r)
		case strings.HasPrefix(path, "/api/v1/job-results/"):
			app, e := b.selectJobUpload(r)
			if e != nil {
				w.Header().Set("WWW-Authenticate", `Bearer realm="Wall job result"`)
				cliAPIError(w, 401, "invalid_job_upload")
				return
			}
			b.handlers[app].ServeHTTP(w, r)
		case strings.HasPrefix(path, "/api/v1/cli/device/"), path == "/cli-login":
			b.handlers[i.first].ServeHTTP(w, r)
		case strings.HasPrefix(path, "/api/v1/cli/"):
			app, e := b.selectCLI(r)
			if e != nil {
				w.Header().Set("WWW-Authenticate", `Bearer realm="Wall CLI"`)
				cliAPIError(w, 401, "invalid_cli_token")
				return
			}
			b.handlers[app].ServeHTTP(w, r)
		case strings.HasPrefix(path, "/t/"), strings.HasPrefix(path, "/.well-known/oauth-protected-resource/t/"), strings.HasPrefix(path, "/.well-known/oauth-authorization-server/t/"):
			b.serveProtocol(w, r)
		case strings.HasPrefix(path, webhookPath):
			b.handlers[i.first].ServeHTTP(w, r)
		case path == "/login", passkeyLoginRoute(path), path == "/bootstrap", path == "/mcp", path == "/invite", strings.HasPrefix(path, "/invitations"), strings.HasPrefix(path, "/oauth/"), strings.HasPrefix(path, "/.well-known/"), strings.HasPrefix(path, "/assets/"), path == "/healthz":
			if path == "/login" && r.Method == "GET" && r.URL.Query().Get("oauth") == "" && r.URL.Query().Get("next") != "/cli-login" {
				if app, e := b.selectSession(r); e == nil {
					b.handlers[app].ServeHTTP(w, r)
					return
				}
			}
			b.handlers[i.first].ServeHTTP(w, r)
		default:
			if app, e := b.selectSession(r); e == nil {
				b.handlers[app].ServeHTTP(w, r)
				return
			} else if errors.Is(e, ErrConflict) {
				http.Error(w, "Invalid session", 401)
				return
			}
			if strings.HasPrefix(path, "/images/") || strings.HasPrefix(path, "/attachments/") {
				b.serveAuthenticated(w, r)
				return
			}
			// The first App provides the existing unauthenticated sign-in
			// redirect/error, never content without its own valid cookie.
			b.handlers[i.first].ServeHTTP(w, r)
		}
	})
}

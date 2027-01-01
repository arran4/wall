package wall

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strings"
)

var pkceVerifier = regexp.MustCompile("^[A-Za-z0-9._~-]{43,128}$")
var googleCallbackPath = regexp.MustCompile("^/[ra]/[A-Za-z0-9._~-]{1,512}$")
var legacyCallback = regexp.MustCompile("^/connector/oauth/[A-Za-z0-9_-]{1,200}$")

func (a *App) protocolPrefix() string {
	if a.cfg.TenantID == "" {
		return ""
	}
	return "/t/" + a.cfg.TenantID
}
func (a *App) issuerURL() string   { return a.cfg.BaseURL + a.protocolPrefix() }
func (a *App) resourceURL() string { return a.issuerURL() + "/mcp" }
func (a *App) resourceMetadataURL() string {
	return a.cfg.BaseURL + "/.well-known/oauth-protected-resource" + a.protocolPrefix() + "/mcp"
}
func (a *App) oauthEnabled() bool {
	u, e := url.Parse(a.cfg.BaseURL)
	return e == nil && (u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1")))
}
func (a *App) oauthRoutes(m *http.ServeMux) {
	if !a.oauthEnabled() {
		return
	}
	m.HandleFunc("GET /.well-known/oauth-protected-resource", a.resourceMetadata)
	m.HandleFunc("GET /.well-known/oauth-protected-resource/mcp", a.resourceMetadata)
	m.HandleFunc("GET /.well-known/oauth-authorization-server", a.authorizationMetadata)
	m.HandleFunc("POST /oauth/register", a.registerOAuth)
	m.HandleFunc("GET /oauth/authorize", a.authorizeOAuth)
	m.HandleFunc("GET /oauth/consent", a.consentOAuthPage)
	m.HandleFunc("POST /oauth/consent", a.action(a.consentOAuth))
	m.HandleFunc("POST /oauth/token", a.tokenOAuth)
	m.HandleFunc("POST /oauth/revoke", a.revokeOAuth)
}
func oauthJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
func oauthError(w http.ResponseWriter, status int, code string) {
	slog.Warn("OAuth request rejected", "request_id", w.Header().Get("X-Request-ID"), "reason", code, "status", status)
	oauthJSON(w, status, map[string]string{"error": code})
}
func (a *App) resourceMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	oauthJSON(w, 200, map[string]any{"resource": a.resourceURL(), "authorization_servers": []string{a.issuerURL()}, "scopes_supported": []string{oauthRead, oauthWrite}, "bearer_methods_supported": []string{"header"}})
}
func (a *App) authorizationMetadata(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	b := a.issuerURL()
	oauthJSON(w, 200, map[string]any{"issuer": b, "authorization_endpoint": b + "/oauth/authorize", "token_endpoint": b + "/oauth/token", "registration_endpoint": b + "/oauth/register", "revocation_endpoint": b + "/oauth/revoke", "scopes_supported": []string{oauthRead, oauthWrite}, "response_types_supported": []string{"code"}, "grant_types_supported": []string{"authorization_code", "refresh_token"}, "code_challenge_methods_supported": []string{"S256"}, "token_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"}, "revocation_endpoint_auth_methods_supported": []string{"none", "client_secret_post", "client_secret_basic"}, "authorization_response_iss_parameter_supported": true})
}
func googleOAuthRedirect(raw string) bool {
	u, e := url.Parse(raw)
	if e != nil || u.Scheme != "https" || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.RawPath != "" || u.Opaque != "" {
		return false
	}
	switch u.Host {
	case "oauth-redirect.googleusercontent.com", "oauth-redirect-sandbox.googleusercontent.com", "oauth-redirect-test.googleusercontent.com":
		return googleCallbackPath.MatchString(u.Path)
	}
	return false
}

func chatGPTOAuthRedirect(raw string) bool {
	u, e := url.Parse(raw)
	return e == nil && u.Scheme == "https" && u.Host == "chatgpt.com" && u.User == nil && u.Fragment == "" && u.RawQuery == "" && u.RawPath == "" && u.Opaque == "" && (u.Path == "/connector_platform_oauth_redirect" || legacyCallback.MatchString(u.Path))
}

const (
	museCallback    = "https://agent.meta.ai/connect/hatch/oauth/callback"
	museAPICallback = "https://agent.meta.ai/api/hatch/oauth/callback"
)

func museOAuthRedirect(raw string) bool { return raw == museCallback || raw == museAPICallback }

func oauthRedirectProvider(raw string) string {
	switch {
	case googleOAuthRedirect(raw):
		return "gemini"
	case museOAuthRedirect(raw):
		return "muse"
	default:
		return "legacy"
	}
}

func (a *App) validOAuthRedirect(raw string) bool {
	if googleOAuthRedirect(raw) || museOAuthRedirect(raw) {
		return true
	}
	u, e := url.Parse(raw)
	if e != nil || u.User != nil || u.Fragment != "" || u.RawQuery != "" || u.RawPath != "" || u.Opaque != "" {
		return false
	}
	if chatGPTOAuthRedirect(raw) {
		return true
	}
	b, e := url.Parse(a.cfg.BaseURL)
	return e == nil && b.Scheme == "http" && (b.Hostname() == "localhost" || b.Hostname() == "127.0.0.1" || b.Hostname() == "::1") && u.Scheme == "http" && (u.Hostname() == "localhost" || u.Hostname() == "127.0.0.1" || u.Hostname() == "::1") && u.Port() != "" && u.Path != ""
}

type oauthRegistration struct {
	Name       string   `json:"client_name"`
	Redirects  []string `json:"redirect_uris"`
	AuthMethod string   `json:"token_endpoint_auth_method"`
	Grants     []string `json:"grant_types"`
	Responses  []string `json:"response_types"`
	Scope      string   `json:"scope"`
}

func (a *App) registerOAuth(w http.ResponseWriter, r *http.Request) {
	var c oauthRegistration
	var submitted oauthRegistration
	reject := func(status int, code, detail string) {
		a.logRegistrationRejection(w, submitted, status, code, detail)
		oauthJSON(w, status, map[string]string{"error": code})
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	d := json.NewDecoder(r.Body)
	if e := d.Decode(&c); e != nil || d.Decode(new(any)) != io.EOF {
		reject(400, "invalid_client_metadata", "malformed_json")
		return
	}
	submitted = c
	c.Name = strings.TrimSpace(c.Name)
	if len(c.Name) > 65 {
		reject(400, "invalid_client_metadata", "client_name_too_long")
		return
	}
	if len(c.Redirects) == 0 || len(c.Redirects) > 8 {
		reject(400, "invalid_client_metadata", "redirect_count")
		return
	}
	if registrationAuthMethod(c.AuthMethod) == "unsupported" {
		reject(400, "invalid_client_metadata", "auth_method")
		return
	}
	provider := oauthRedirectProvider(c.Redirects[0])
	if c.Name == "" {
		c.Name = "OAuth client"
		if provider == "gemini" {
			c.Name = "Gemini"
		} else if provider == "muse" {
			c.Name = "Muse"
		}
	}
	if c.AuthMethod == "" {
		c.AuthMethod = "none"
		if provider == "gemini" {
			// RFC 7591 defaults omitted client authentication to Basic.
			c.AuthMethod = "client_secret_basic"
		}
	}
	for _, u := range c.Redirects {
		if !a.validOAuthRedirect(u) || oauthRedirectProvider(u) != provider {
			reason := "mixed_callback_families"
			if !a.validOAuthRedirect(u) {
				reason = "callback_not_allowed"
			}
			a.logRegistrationRejection(w, submitted, 400, "invalid_redirect_uri", reason)
			oauthJSON(w, 400, map[string]string{"error": "invalid_redirect_uri", "error_description": "Register only a supported callback family: ChatGPT connector callbacks, Gemini Google redirect callbacks, or either exact Muse callback " + museCallback + " or " + museAPICallback + ". HTTP loopback callbacks are allowed only on loopback HTTP Wall installations. Do not mix callback families."})
			return
		}
	}
	for _, g := range c.Grants {
		if g != "authorization_code" && g != "refresh_token" {
			reject(400, "invalid_client_metadata", "grant_type")
			return
		}
	}
	for _, v := range c.Responses {
		if v != "code" {
			reject(400, "invalid_client_metadata", "response_type")
			return
		}
	}
	if c.Scope != "" {
		if _, e := validScope(c.Scope); e != nil {
			reject(400, "invalid_scope", "scope")
			return
		}
	}
	var secret, secretHash string
	if c.AuthMethod == "client_secret_post" || c.AuthMethod == "client_secret_basic" {
		var e error
		secret, e = randomID(32)
		if e != nil {
			reject(500, "server_error", "secret_generation")
			return
		}
		secretHash = hash(secret)
	}
	id, e := a.store.oauthRegister(c.Name, c.Redirects, provider, c.AuthMethod, secretHash)
	if e != nil {
		if errors.Is(e, ErrConflict) {
			reject(429, "temporarily_unavailable", "registration_rate_limit")
		} else {
			reject(500, "server_error", "storage")
		}
		return
	}
	response := map[string]any{"client_id": id, "client_name": c.Name, "redirect_uris": c.Redirects, "token_endpoint_auth_method": c.AuthMethod, "grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"}, "scope": oauthScope}
	if secret != "" {
		response["client_secret"] = secret
		response["client_secret_expires_at"] = 0
	}
	slog.Info("OAuth client registered", "request_id", w.Header().Get("X-Request-ID"), "client_id", id, "provider", provider, "redirect_count", len(c.Redirects), "auth_method", c.AuthMethod)
	oauthJSON(w, 201, response)
}
func (a *App) oauthCallback(w http.ResponseWriter, r *http.Request, v oauthRequest, code, err string) {
	u, _ := url.Parse(v.Redirect)
	q := u.Query()
	q.Set("iss", a.issuerURL())
	if v.State != "" {
		q.Set("state", v.State)
	}
	if err != "" {
		oauthAuthorizationLog(w, v, err)
		q.Set("error", err)
	} else {
		q.Set("code", code)
	}
	u.RawQuery = q.Encode()
	http.Redirect(w, r, u.String(), 303)
}
func (a *App) authorizeOAuth(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	for _, k := range []string{"client_id", "redirect_uri", "resource", "response_type", "code_challenge", "code_challenge_method", "scope", "state"} {
		if len(q[k]) > 1 {
			a.browserError(w, r, 400, "Invalid authorization request.")
			return
		}
	}
	v := oauthRequest{Client: q.Get("client_id"), Redirect: q.Get("redirect_uri"), Challenge: q.Get("code_challenge"), State: q.Get("state"), Resource: q.Get("resource")}
	if !a.validOAuthRedirect(v.Redirect) {
		oauthAuthorizationLog(w, v, "redirect_not_allowed")
		a.browserError(w, r, 400, "Invalid authorization redirect.")
		return
	}
	var e error
	v.Name, e = a.store.oauthClient(v.Client, v.Redirect)
	if e != nil {
		oauthAuthorizationLog(w, v, "redirect_not_registered")
		a.browserError(w, r, 400, "Unknown OAuth client or redirect.")
		return
	}
	if len(v.State) > 1024 {
		a.browserError(w, r, 400, "Invalid authorization state.")
		return
	}
	// Google linking omits resource in its documented authorization request.
	// The only audience is still the configured MCP endpoint; explicit mismatches fail.
	if googleOAuthRedirect(v.Redirect) && v.Resource == "" && !q.Has("resource") {
		v.Resource = a.resourceURL()
	}
	v.Scope, e = validScope(q.Get("scope"))
	if e != nil {
		a.oauthCallback(w, r, v, "", "invalid_scope")
		return
	}
	challenge, e := base64.RawURLEncoding.DecodeString(v.Challenge)
	if q.Get("response_type") != "code" || q.Get("code_challenge_method") != "S256" || len(challenge) != 32 || e != nil || base64.RawURLEncoding.EncodeToString(challenge) != v.Challenge || v.Resource != a.resourceURL() {
		a.oauthCallback(w, r, v, "", "invalid_request")
		return
	}
	id, e := a.store.oauthRequest(v)
	if e != nil {
		a.oauthCallback(w, r, v, "", "temporarily_unavailable")
		return
	}
	http.Redirect(w, r, a.protocolPrefix()+"/oauth/consent?request="+id, 303)
}
func (a *App) consentOAuthPage(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("request")
	v, e := getOAuthRequest(a.store.db, id, a.store.stamp())
	if e != nil {
		a.browserError(w, r, 400, "Authorization request expired or invalid. Start again from your client.")
		return
	}
	s, e := a.session(r)
	if e != nil {
		http.Redirect(w, r, a.protocolPrefix()+"/login?oauth="+id, 303)
		return
	}
	a.drawOAuthConsent(w, r, s, v, "")
}
func (p pageData) OAuthSelectedTag(tag string) bool {
	return contains(p.OAuth.ConsentTags, tag)
}

func (p pageData) OAuthDefaultAccess() string {
	if contains(p.OAuthTags, p.OAuth.DefaultTag()) {
		return "default_existing"
	}
	return "default_new"
}

func (a *App) drawOAuthConsent(w http.ResponseWriter, r *http.Request, s Session, v oauthRequest, message string) {
	tags, e := a.store.oauthTags()
	if e != nil {
		a.browserError(w, r, 500, "Unable to load access tags.")
		return
	}
	u, _ := url.Parse(v.Redirect)
	// Native form POST redirects to the exact registered callback origin.
	w.Header().Set("Content-Security-Policy", strings.Replace(w.Header().Get("Content-Security-Policy"), "form-action 'self'", "form-action 'self' "+u.Scheme+"://"+u.Host, 1))
	a.draw(w, r, pageData{Title: "Authorize client", View: "oauth", CSRF: s.CSRF, OAuth: v, OAuthTags: tags, Error: message})
}
func (a *App) consentOAuth(w http.ResponseWriter, r *http.Request, s Session) {
	decision := r.PostForm.Get("decision")
	id := r.PostForm.Get("request")
	tags, newTag := r.PostForm["tag"], r.PostForm.Get("new_tag")
	create := decision == "allow_new"
	if decision == "authorize" {
		v, e := getOAuthRequest(a.store.db, id, a.store.stamp())
		if e != nil {
			a.browserError(w, r, 400, "Authorization request expired or invalid.")
			return
		}
		switch r.PostForm.Get("access") {
		case "default_new", "default_existing":
			tag := v.DefaultTag()
			if tag == "" {
				a.drawOAuthConsent(w, r, s, v, "Choose access tags for this client.")
				return
			}
			create = r.PostForm.Get("access") == "default_new"
			tags, newTag = nil, ""
			if create {
				newTag = tag
			} else {
				tags = []string{tag}
			}
		case "existing":
			newTag = ""
		case "new":
			create, tags = true, nil
		default:
			a.drawOAuthConsent(w, r, s, v, "Choose an access option.")
			return
		}
	} else if decision != "allow" && decision != "allow_new" && decision != "deny" {
		a.browserError(w, r, 400, "Choose authorize or deny.")
		return
	}
	v, code, e := a.store.oauthConsent(id, tags, newTag, create, r.PostForm.Get("write") == "1", decision == "deny")
	if e != nil {
		if e == ErrInvalid && v.ID != "" {
			v.ConsentAccess = r.PostForm.Get("access")
			v.ConsentNewTag = r.PostForm.Get("new_tag")
			v.ConsentTags = r.PostForm["tag"]
			v.ConsentWrite = r.PostForm.Get("write") == "1" && v.Scope == oauthScope
			message := "Choose at least one existing access tag and a valid permission."
			if create {
				message = "Enter a valid, unused access tag and permission. To grant an existing tag, review the updated choices."
			}
			a.drawOAuthConsent(w, r, s, v, message)
			return
		}
		a.browserError(w, r, 400, "Authorization request expired or invalid.")
		return
	}
	if code == "" {
		a.oauthCallback(w, r, v, "", "access_denied")
		return
	}
	a.oauthCallback(w, r, v, code, "")
}

func oauthForm(w http.ResponseWriter, r *http.Request) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	if e := r.ParseForm(); e != nil || r.URL.RawQuery != "" {
		oauthError(w, 400, "invalid_request")
		return false
	}
	for _, values := range r.PostForm {
		if len(values) != 1 {
			oauthError(w, 400, "invalid_request")
			return false
		}
	}
	if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/x-www-form-urlencoded") {
		oauthError(w, 400, "invalid_request")
		return false
	}
	return true
}

// Accept only the client's registered transport. Mixed body and header
// credentials are ambiguous and must never be accepted.
func (a *App) oauthFormClient(r *http.Request) (client, provider, method string, e error) {
	form := r.PostForm
	client, secret := form.Get("client_id"), form.Get("client_secret")
	method = "none"
	if r.Header.Get("Authorization") != "" {
		if len(r.Header.Values("Authorization")) != 1 || form.Has("client_id") || form.Has("client_secret") {
			return "", "", "", ErrInvalid
		}
		var ok bool
		client, secret, ok = r.BasicAuth()
		if !ok {
			return "", "", "", ErrInvalid
		}
		client, e = url.QueryUnescape(client)
		if e != nil {
			return "", "", "", ErrInvalid
		}
		secret, e = url.QueryUnescape(secret)
		if e != nil {
			return "", "", "", ErrInvalid
		}
		method = "client_secret_basic"
	} else if form.Has("client_secret") {
		method = "client_secret_post"
	}
	provider, e = a.store.oauthClientAuth(client, secret, method)
	return
}

func (a *App) tokenOAuth(w http.ResponseWriter, r *http.Request) {
	if !oauthForm(w, r) {
		return
	}
	form := r.PostForm
	resource := form.Get("resource")
	client, provider, method, authErr := a.oauthFormClient(r)
	if authErr != nil {
		oauthError(w, 400, "invalid_client")
		return
	}
	var t oauthTokens
	var e error
	switch form.Get("grant_type") {
	case "authorization_code":
		if provider == "gemini" && resource == "" && !form.Has("resource") {
			resource = a.resourceURL()
		}
		if resource != a.resourceURL() || !pkceVerifier.MatchString(form.Get("code_verifier")) {
			oauthError(w, 400, "invalid_grant")
			return
		}
		t, e = a.store.exchangeOAuth(form.Get("code"), client, form.Get("redirect_uri"), form.Get("code_verifier"), resource)
	case "refresh_token":
		if resource != "" && resource != a.resourceURL() {
			oauthError(w, 400, "invalid_target")
			return
		}
		// Refresh keeps the original audience and scope; no expansion.
		requested := form.Get("scope")
		if requested != "" {
			requested, e = validScope(requested)
			if e != nil {
				oauthError(w, 400, "invalid_scope")
				return
			}
		}
		t, e = a.store.refreshOAuth(form.Get("refresh_token"), client, a.resourceURL(), requested, provider == "gemini" && method != "none")
	default:
		oauthError(w, 400, "unsupported_grant_type")
		return
	}
	if e != nil {
		if errors.Is(e, ErrScope) {
			oauthError(w, 400, "invalid_scope")
		} else if errors.Is(e, ErrInvalid) {
			oauthError(w, 400, "invalid_grant")
		} else {
			oauthError(w, 500, "server_error")
		}
		return
	}
	oauthJSON(w, 200, t)
}
func (a *App) revokeOAuth(w http.ResponseWriter, r *http.Request) {
	if !oauthForm(w, r) {
		return
	}
	client, _, _, e := a.oauthFormClient(r)
	if e != nil {
		oauthError(w, 400, "invalid_client")
		return
	}
	if e := a.store.revokeOAuth(r.PostForm.Get("token"), client, a.resourceURL()); e != nil {
		oauthError(w, 500, "server_error")
		return
	}
	w.WriteHeader(200)
}
func (a *App) authenticateMCP(token string) (Principal, bool, error) {
	if strings.HasPrefix(token, "wall_at_") {
		if !a.oauthEnabled() {
			return Principal{}, false, ErrScope
		}
		return a.store.authenticateOAuth(token, a.resourceURL())
	}
	return a.store.authenticateDirect(token)
}
func (a *App) oauthLoginRequest(id string) string {
	if _, e := getOAuthRequest(a.store.db, id, a.store.stamp()); e == nil {
		return id
	}
	return ""
}

// Do not log a raw redirect URI, state, verifier, or query. The full redirect
// fingerprint is sufficient to correlate registration and authorization.
func oauthAuthorizationLog(w http.ResponseWriter, v oauthRequest, reason string) {
	client := ""
	if len(v.Client) == 64 && regexp.MustCompile("^[a-f0-9]{64}$").MatchString(v.Client) {
		client = v.Client
	}
	slog.Warn("OAuth authorization rejected", "request_id", w.Header().Get("X-Request-ID"), "client_id", client, "redirect_fingerprint", hash(v.Redirect), "reason", reason)
}

package wall

import (
	"log/slog"
	"net/http"
	"net/url"
	"strings"
)

func registrationAuthMethod(value string) string {
	switch value {
	case "":
		return "omitted"
	case "none", "client_secret_basic", "client_secret_post":
		return value
	default:
		return "unsupported"
	}
}

// Only finite classifications are logged. Even an arbitrary hostname, path,
// query, client name or unrecognized OAuth metadata may contain credentials.
func (a *App) registrationRedirectClass(raw string) string {
	if a.validOAuthRedirect(raw) {
		switch {
		case raw == museAPICallback:
			return "muse_api_exact"
		case museOAuthRedirect(raw):
			return "muse_exact"
		case googleOAuthRedirect(raw):
			return "gemini_allowed"
		case chatGPTOAuthRedirect(raw):
			return "chatgpt_allowed"
		default:
			return "loopback_allowed"
		}
	}
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return "malformed"
	}
	switch u.Hostname() {
	case "agent.meta.ai":
		// Keep the enum finite. Compare only to the known literal paths;
		// never emit an untrusted path, query value, or other URL component.
		if u.Path == "/api/hatch/oauth/callback" {
			return "muse_api_path_not_exact"
		}
		if u.Path == "/connect/hatch/oauth/callback" {
			return "muse_legacy_path_not_exact"
		}
		return "muse_not_exact"
	case "chatgpt.com":
		return "chatgpt_not_allowed"
	case "oauth-redirect.googleusercontent.com", "oauth-redirect-sandbox.googleusercontent.com", "oauth-redirect-test.googleusercontent.com":
		return "gemini_not_allowed"
	case "localhost", "127.0.0.1", "::1":
		return "loopback_not_allowed"
	default:
		return "other_host"
	}
}

func (a *App) logRegistrationRejection(w http.ResponseWriter, c oauthRegistration, status int, code, detail string) {
	classes := make([]string, 0, 8)
	seen := map[string]bool{}
	duplicates := 0
	for i, raw := range c.Redirects {
		if i >= 8 {
			break
		}
		classes = append(classes, a.registrationRedirectClass(raw))
		if seen[raw] {
			duplicates++
		}
		seen[raw] = true
	}
	scopeRead, scopeWrite, scopeOffline, scopeMCP, scopeOther := false, false, false, false, false
	for _, scope := range strings.Fields(c.Scope) {
		switch scope {
		case oauthRead:
			scopeRead = true
		case oauthWrite:
			scopeWrite = true
		case "offline_access":
			scopeOffline = true
		case "mcp":
			scopeMCP = true
		default:
			scopeOther = true
		}
	}
	slog.Warn("OAuth registration rejected", "request_id", w.Header().Get("X-Request-ID"),
		"reason", code, "detail", detail, "status", status,
		"redirect_count", len(c.Redirects), "redirect_classes", classes, "duplicate_count_first8", duplicates,
		"auth_method", registrationAuthMethod(c.AuthMethod), "client_name_length", len(c.Name),
		"grant_count", len(c.Grants), "response_count", len(c.Responses),
		"scope_read", scopeRead, "scope_write", scopeWrite, "scope_offline", scopeOffline,
		"scope_mcp", scopeMCP, "scope_other", scopeOther)
}

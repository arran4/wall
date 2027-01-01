package wall

import (
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestOAuthRegistrationDiagnostics(t *testing.T) {
	s, _ := newStore(t)
	if err := s.Bootstrap("synthetic-password"); err != nil {
		t.Fatal(err)
	}
	a, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	var logs lockedLogBuffer
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewJSONHandler(&logs, nil)))
	defer slog.SetDefault(previous)
	h := a.Handler()
	callback := "https://chatgpt.com/connector_platform_oauth_redirect"
	for _, test := range []struct {
		name          string
		metadata      map[string]any
		status        int
		detail, class string
	}{
		{"exact", map[string]any{"redirect_uris": []string{museCallback}}, 201, "", ""},
		{"api exact", map[string]any{"redirect_uris": []string{museAPICallback}}, 201, "", ""},
		{"both exact", map[string]any{"redirect_uris": []string{museCallback, museAPICallback}}, 201, "", ""},
		{"duplicate", map[string]any{"redirect_uris": []string{museCallback, museCallback}}, 201, "", ""},
		{"same family", map[string]any{"redirect_uris": []string{callback, "https://chatgpt.com/connector/oauth/PRIVATE-PATH"}}, 201, "", ""},
		{"mixed", map[string]any{"redirect_uris": []string{museCallback, callback}}, 400, "mixed_callback_families", "chatgpt_allowed"},
		{"extra", map[string]any{"redirect_uris": []string{museCallback, "https://PRIVATE-HOST.example/PRIVATE-PATH?secret=PRIVATE-QUERY#PRIVATE-FRAGMENT"}}, 400, "callback_not_allowed", "other_host"},
		{"near", map[string]any{"redirect_uris": []string{museCallback + "?secret=PRIVATE-QUERY"}}, 400, "callback_not_allowed", "muse_legacy_path_not_exact"},
		{"api near", map[string]any{"redirect_uris": []string{museAPICallback + "?secret=PRIVATE-QUERY"}}, 400, "callback_not_allowed", "muse_api_path_not_exact"},
		{"bad method", map[string]any{"redirect_uris": []string{museCallback}, "token_endpoint_auth_method": "PRIVATE-METHOD"}, 400, "auth_method", "muse_exact"},
		{"api bad method", map[string]any{"redirect_uris": []string{museAPICallback}, "token_endpoint_auth_method": "PRIVATE-METHOD"}, 400, "auth_method", "muse_api_exact"},
		{"unknown muse path", map[string]any{"redirect_uris": []string{"https://agent.meta.ai/PRIVATE-PATH?secret=PRIVATE-QUERY"}}, 400, "callback_not_allowed", "muse_not_exact"},
		{"bad scope", map[string]any{"redirect_uris": []string{museCallback}, "scope": "wall:read offline_access PRIVATE-SCOPE"}, 400, "scope", "muse_exact"},
		{"bad grant", map[string]any{"redirect_uris": []string{museCallback}, "grant_types": []string{"PRIVATE-GRANT"}}, 400, "grant_type", "muse_exact"},
		{"bad response", map[string]any{"redirect_uris": []string{museCallback}, "response_types": []string{"PRIVATE-RESPONSE"}}, 400, "response_type", "muse_exact"},
	} {
		t.Run(test.name, func(t *testing.T) {
			test.metadata["client_name"] = "PRIVATE-NAME"
			raw, _ := json.Marshal(test.metadata)
			r := httptest.NewRequest("POST", "https://example.test/oauth/register", strings.NewReader(string(raw)))
			r.Header.Set("Content-Type", "application/json")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != test.status {
				t.Fatal(w.Code, w.Body.String())
			}
			if test.status != 201 {
				requestID := w.Header().Get("X-Request-ID")
				if requestID == "" {
					t.Fatal("missing request ID")
				}
				found := false
				for _, line := range strings.Split(logs.String(), "\n") {
					var record map[string]any
					if json.Unmarshal([]byte(line), &record) == nil && record["request_id"] == requestID && record["msg"] == "OAuth registration rejected" {
						found = record["detail"] == test.detail && strings.Contains(line, test.class)
					}
				}
				if !found {
					t.Fatalf("missing bounded diagnosis: %s", test.detail)
				}
			}
		})
	}
	for _, secret := range []string{"PRIVATE-NAME", "PRIVATE-HOST", "PRIVATE-PATH", "PRIVATE-QUERY", "PRIVATE-FRAGMENT", "PRIVATE-METHOD", "PRIVATE-SCOPE", "PRIVATE-GRANT", "PRIVATE-RESPONSE"} {
		if strings.Contains(logs.String(), secret) {
			t.Fatalf("private field leaked: %s", secret)
		}
	}
}

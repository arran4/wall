package wall

import (
	"context"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestTenantBoundarySelectsOnlyAuthenticatedStore(t *testing.T) {
	s1, _ := newStore(t)
	s2, _ := newStore(t)
	for i, s := range []*Store{s1, s2} {
		if e := s.BootstrapAccount([]string{"alice", "bob"}[i], "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	a1, e := NewApp(s1, Config{BaseURL: "http://localhost"})
	if e != nil {
		t.Fatal(e)
	}
	a2, e := NewApp(s2, Config{BaseURL: "http://localhost", TenantID: strings.Repeat("a", 32)})
	if e != nil {
		t.Fatal(e)
	}
	b, e := newTenantBoundary(a1, map[string]*App{strings.Repeat("a", 32): a2})
	if e != nil {
		t.Fatal(e)
	}
	card1 := relationPut(t, s1, "first tenant secret", "inbox", "project:alpha")
	card2 := relationPut(t, s2, "second tenant secret", "inbox", "project:alpha")
	tok1, _, e := s1.LoginAccount("alice", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	tok2, _, e := s2.LoginAccount("bob", "synthetic-password-123")
	if e != nil {
		t.Fatal(e)
	}
	read := func(tok, path string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		w := httptest.NewRecorder()
		b.serveAuthenticated(w, r)
		return w
	}
	for _, tc := range []struct{ tok, own, other, secret string }{
		{tok1, card1.ID, card2.ID, "second tenant secret"},
		{tok2, card2.ID, card1.ID, "first tenant secret"},
	} {
		if w := read(tc.tok, "/cards/"+tc.own); w.Code != 200 || strings.Contains(w.Body.String(), tc.secret) {
			t.Fatal("own card unavailable or cross-tenant leak", w.Code)
		}
		if w := read(tc.tok, "/cards/"+tc.other); w.Code == 200 || strings.Contains(w.Body.String(), tc.secret) {
			t.Fatal("cross-tenant card visible", w.Code)
		}
		if w := read(tc.tok, "/"); w.Code != 200 || strings.Contains(w.Body.String(), tc.secret) {
			t.Fatal("cross-tenant list visible", w.Code)
		}
	}
	if w := read(strings.Repeat("b", 64), "/cards/"+card1.ID); w.Code != 401 {
		t.Fatal("unauthenticated request accepted", w.Code)
	}
	_, agent1 := agent(t, s1, "same name", "project:alpha")
	_, agent2 := agent(t, s2, "same name", "project:alpha")
	for _, x := range []struct {
		token string
		want  *App
	}{{agent1, a1}, {agent2, a2}} {
		r := httptest.NewRequest("GET", "/images/nonexistent", nil)
		r.Header.Set("Authorization", "Bearer "+x.token)
		if got, e := b.selectBearer(r); e != nil || got != x.want {
			t.Fatal("bearer routed to incorrect tenant", e)
		}
	}
}

func TestTenantProtocolBoundary(t *testing.T) {
	s1, _ := newStore(t)
	s2, _ := newStore(t)
	for i, s := range []*Store{s1, s2} {
		if e := s.BootstrapAccount([]string{"alice", "bob"}[i], "synthetic-password-123"); e != nil {
			t.Fatal(e)
		}
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	key := strings.Repeat("b", 32)
	a1, e := NewApp(s1, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	a2, e := NewApp(s2, Config{BaseURL: base, TenantID: key})
	if e != nil {
		t.Fatal(e)
	}
	b, e := newTenantBoundary(a1, map[string]*App{key: a2})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/t/") || strings.HasPrefix(r.URL.Path, "/.well-known/") {
			b.serveProtocol(w, r)
			return
		}
		a1.Handler().ServeHTTP(w, r)
	})
	server.Start()
	defer server.Close()
	_, tok1 := agent(t, s1, "same", "project:alpha")
	_, tok2 := agent(t, s2, "same", "project:alpha")
	c1 := relationPut(t, s1, "one secret", "inbox", "project:alpha")
	c2 := relationPut(t, s2, "two secret", "inbox", "project:alpha")
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	connect := func(endpoint, tok string) (*mcp.ClientSession, error) {
		c := mcp.NewClient(&mcp.Implementation{Name: "test", Version: "1"}, nil)
		return c.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: endpoint, HTTPClient: &http.Client{Transport: bearerTransport{tok}}, DisableStandaloneSSE: true}, nil)
	}
	for _, tc := range []struct{ endpoint, tok, own, other string }{
		{base + "/mcp", tok1, c1.ID, c2.ID},
		{base + "/t/" + key + "/mcp", tok2, c2.ID, c1.ID},
	} {
		s, e := connect(tc.endpoint, tc.tok)
		if e != nil {
			t.Fatal(e)
		}
		defer s.Close()
		got, e := s.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_card", Arguments: map[string]any{"id": tc.own}})
		if e != nil || got.IsError {
			t.Fatal("own card rejected")
		}
		got, e = s.CallTool(ctx, &mcp.CallToolParams{Name: "wall_get_card", Arguments: map[string]any{"id": tc.other}})
		if e == nil && !got.IsError {
			t.Fatal("cross-tenant card accepted")
		}
	}
	if s, e := connect(base+"/t/"+key+"/mcp", tok1); e == nil {
		s.Close()
		t.Fatal("wrong tenant token accepted")
	}
	if s, e := connect(base+"/mcp", tok2); e == nil {
		s.Close()
		t.Fatal("wrong root token accepted")
	}
	r := httptest.NewRequest("GET", "/.well-known/oauth-protected-resource/t/"+key+"/mcp", nil)
	w := httptest.NewRecorder()
	b.serveProtocol(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), base+"/t/"+key+"/mcp") {
		t.Fatal("invalid resource metadata", w.Code, w.Body.String())
	}
}

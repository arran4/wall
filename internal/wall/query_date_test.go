package wall

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestDateQueriesAbsoluteAndLocal(t *testing.T) {
	s, now := newStore(t)
	if e := s.Bootstrap("synthetic-query-sdk-password"); e != nil {
		t.Fatal(e)
	}
	*now = time.Date(2026, 12, 29, 0, 0, 0, 0, time.UTC)
	p, token := agent(t, s, "date-reader", "project:date")
	first, e := s.Put(owner, Put{Title: "First", Tags: []string{"project:date"}})
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Hour)
	_, e = s.Put(owner, Put{Title: "Equal", Tags: []string{"project:date"}})
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Hour)
	_, e = s.Put(owner, Put{Title: "Hidden", Tags: []string{"other"}})
	if e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Hour)
	if _, e = s.Append(owner, first.ID, "Updated", false, nil); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ q, title string }{
		{`=Created.before("2026-12-29T01:00:00Z")`, "First"},
		{`=Updated.after("2026-12-29T01:00:00Z")`, "First"},
		{`Created.before("2026-12-29T12:00:00+11:00")`, "First"},
		{`=Unread.before("2026-12-29T14:00:00.001+11:00")`, "First"},
		{`=Unread.after("2026-12-29T02:59:59.999Z")`, "First"},
	} {
		page, e := s.List(p, Filter{Status: "all", Search: tc.q})
		if e != nil || len(page.Cards) != 1 || page.Cards[0].Title != tc.title {
			t.Fatal(tc, page, e)
		}
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(app.Handler())
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "synthetic-date", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: server.URL + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	result, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_list_cards", Arguments: Filter{Status: "all", Search: `=Updated.after("2026-12-29T01:00:00Z")`}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	data, e := json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var page Page
	if e = json.Unmarshal(data, &page); e != nil || len(page.Cards) != 1 || page.Cards[0].ID != first.ID {
		t.Fatal(page, e)
	}
	result, e = client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_list_cards", Arguments: Filter{Status: "all", Search: `=Unread.after("2026-12-29T02:59:59.999Z")`}})
	if e != nil || result.IsError {
		t.Fatal(result, e)
	}
	data, e = json.Marshal(result.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	if e = json.Unmarshal(data, &page); e != nil || len(page.Cards) != 1 || page.Cards[0].ID != first.ID || page.Cards[0].ReadStateSince == nil || *page.Cards[0].ReadStateSince != now.UnixMilli() {
		t.Fatal(page, e)
	}
	list, e := client.ListTools(ctx, nil)
	if e != nil {
		t.Fatal(e)
	}
	for _, tool := range list.Tools {
		if tool.Name == "wall_list_cards" && !strings.Contains(tool.Description, "Unread.before/after") {
			t.Fatal("missing advertised unread date query")
		}
	}
	for _, bad := range []string{"2026-12-29", "2026-12-29T00:00:00", "2026-12-29T00:00:00.0001Z", "2026-12-29T00:00:00+24:00", "2026-02-30T00:00:00Z", "2026-12-29T00:00:00Z' OR 1=1"} {
		for _, field := range []string{"Updated.before", "Unread.before", "Unread.after"} {
			if _, _, e = compileCardSearch(owner, "="+field+"("+"\x22"+bad+"\x22)", 0); !errors.Is(e, ErrInvalid) {
				t.Fatal(field, bad, e)
			}
		}
	}
	if _, e = s.setUserTimezone(owner, "Australia/Melbourne", false); e != nil {
		t.Fatal(e)
	}
	for _, tc := range []struct{ local, utc string }{{"2026-12-29", "2026-12-28T13:00:00Z"}, {"2026-12-29T12:00", "2026-12-29T01:00:00Z"}} {
		for _, field := range []string{"updated.before", "unread.before", "unread.after"} {
			got, e := s.queryOperand(field, tc.local)
			if e != nil || got != tc.utc {
				t.Fatal(field, tc, got, e)
			}
		}
	}
	for _, bad := range []string{"2026-10-04T02:30", "2026-04-05T02:30", ""} {
		if _, e = s.queryOperand("created.after", bad); !errors.Is(e, ErrInvalid) {
			t.Fatal(bad, e)
		}
	}
	q, e := s.addQueryOperand(`=Status(inbox) OrderBy(title,asc)`, "created.before", "2026-12-29T12:00", true)
	if e != nil || !strings.Contains(q, `NOT(created.before("2026-12-29T01:00:00Z"))`) || !strings.HasSuffix(q, "OrderBy(title,asc)") {
		t.Fatal(q, e)
	}
}

func TestQueryComposerHTTPAndGroupSuggestions(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-query-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-query-password")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.setUserTimezone(owner, "Australia/Melbourne", false); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Put(owner, Put{Title: "Member", Tags: []string{"group-tag"}, Labels: []string{"group-label"}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Put(owner, Put{Title: "Outside", Tags: []string{"out-tag"}, Labels: []string{"out-label"}}); e != nil {
		t.Fatal(e)
	}
	g, e := s.saveGroup(owner, CardGroup{Name: "Scoped", Query: "=Label(group-label)"})
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	do := func(method, path string, v url.Values, logged bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(v.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if logged {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	w := do("GET", g.URL(), nil, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), `id="formula-access-tags"><option value="group-tag"`) || strings.Contains(w.Body.String(), `id="formula-access-tags"><option value="out-tag"`) {
		t.Fatal(w.Code, w.Body.String())
	}
	v := url.Values{"csrf": {session.CSRF}, "op": {"and"}, "field": {"created.after"}, "value": {"2026-12-29"}, "query": {"=OrderBy(title,asc)"}}
	w = do("POST", "/settings/queue/compose", v, true)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "2026-12-28T13:00:00Z") {
		t.Fatal(w.Code, w.Body.String())
	}
	for _, field := range []string{"unread.before", "unread.after"} {
		v.Set("field", field)
		w = do("POST", "/settings/queue/compose", v, true)
		if w.Code != 200 || !strings.Contains(w.Body.String(), field) || !strings.Contains(w.Body.String(), "2026-12-28T13:00:00Z") {
			t.Fatal(field, w.Code, w.Body.String())
		}
	}
	w = do("POST", "/settings/queue/compose", v, false)
	if w.Code != 401 {
		t.Fatal(w.Code)
	}
	v.Set("csrf", "bad")
	w = do("POST", "/settings/queue/compose", v, true)
	if w.Code != 403 {
		t.Fatal(w.Code)
	}
	path := g.URL() + "?" + url.Values{"q": {"=OrderBy(title,asc)"}, "field": {"created.after"}, "value": {"2026-12-29"}, "add": {"include"}}.Encode()
	w = do("GET", path, nil, true)
	if w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), g.URL()+"?") || !strings.Contains(w.Header().Get("Location"), "2026-12-28T13") {
		t.Fatal(w.Code, w.Header())
	}
}

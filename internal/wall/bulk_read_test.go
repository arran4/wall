package wall

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBulkReadCapturedWatermarkAndScope(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "bulk-reader", "bulk:tag")
	peer, _ := agent(t, s, "other-reader", "bulk:tag")
	a, e := s.Put(owner, Put{Title: "First", Tags: []string{"bulk:tag"}})
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Put(owner, Put{Title: "Second", Tags: []string{"bulk:tag"}})
	if e != nil {
		t.Fatal(e)
	}
	old, e := s.AppendEventWithMetadata(p, a.ID, "First report", false, nil, "bulk-first", PostMetadata{Kind: CommentInformation})
	if e != nil {
		t.Fatal(e)
	}
	notice, e := s.AppendEventWithMetadata(p, b.ID, "Directed report", false, nil, "bulk-second", PostMetadata{Kind: CommentInformation, OwnerAttention: true})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.MarkUnread(peer, a.ID); e != nil {
		t.Fatal(e)
	}
	page, e := s.List(owner, Filter{Status: "all", Search: "=Tag(bulk:tag)"})
	if e != nil || len(page.Cards) != 2 {
		t.Fatal(page, e)
	}
	tokens, e := s.bulkReadTokens(owner, page.ReadThrough)
	if e != nil || len(tokens) != 2 {
		t.Fatal(tokens, e)
	}
	if page.ReadThrough[a.ID] != old.ID || page.ReadThrough[b.ID] != notice.ID {
		t.Fatal(page.ReadThrough)
	}
	// The selected watermark is frozen before later agent activity.
	later, e := s.AppendEventWithMetadata(p, a.ID, "Late report", false, nil, "bulk-later", PostMetadata{Kind: CommentInformation})
	if e != nil {
		t.Fatal(e)
	}
	if later.ID <= old.ID {
		t.Fatal(later)
	}
	for _, bad := range [][]string{{tokens[a.ID], tokens[a.ID]}, {tokens[a.ID], tokens[b.ID] + "x"}, {}, make([]string, maxBulkRead+1)} {
		if _, e = s.bulkRead(owner, "read", bad); !errors.Is(e, ErrInvalid) {
			t.Fatal("accepted invalid selection", e)
		}
	}
	if _, e = s.bulkRead(p, "read", []string{tokens[a.ID]}); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	s2, _ := newStore(t)
	if _, e = s2.bulkRead(owner, "read", []string{tokens[a.ID]}); !errors.Is(e, ErrInvalid) {
		t.Fatal("cross tenant token accepted", e)
	}
	result, e := s.bulkRead(owner, "read", []string{tokens[a.ID], tokens[b.ID]})
	if e != nil || result.Processed != 2 || result.StillUnread != 1 || result.StillAttention != 1 {
		t.Fatal(result, e)
	}
	aThread, e := s.Get(owner, a.ID, 0, 100)
	if e != nil || !aThread.Card.Unread {
		t.Fatal(aThread, e)
	}
	var last int64
	if e = s.db.QueryRow("SELECT last_post FROM reads WHERE card_id=? AND actor=?", a.ID, owner.ID).Scan(&last); e != nil || last != old.ID {
		t.Fatal(last, e)
	}
	bThread, e := s.Get(owner, b.ID, 0, 100)
	if e != nil || bThread.Card.Unread || !bThread.Card.OwnerAttention {
		t.Fatal(bThread, e)
	}
	peerThread, e := s.Get(peer, a.ID, 0, 100)
	if e != nil || !peerThread.Card.Unread {
		t.Fatal(peerThread, e)
	}
	result, e = s.bulkRead(owner, "read", []string{tokens[a.ID]})
	if e != nil || result.StillUnread != 1 {
		t.Fatal(result, e)
	}
	result, e = s.bulkRead(owner, "unread", []string{tokens[b.ID]})
	if e != nil || result.StillUnread != 1 {
		t.Fatal(result, e)
	}
}
func TestBulkReadHTTPOwnerAndCSRF(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-bulk-read-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-bulk-read-password")
	if e != nil {
		t.Fatal(e)
	}
	c, e := s.Put(owner, Put{Title: "Bulk fixture"})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.MarkUnread(owner, c.ID); e != nil {
		t.Fatal(e)
	}
	page, e := s.List(owner, Filter{Status: "all"})
	if e != nil {
		t.Fatal(e)
	}
	tokens, e := s.bulkReadTokens(owner, page.ReadThrough)
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	do := func(v url.Values, auth bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", "/queue/read-batch", strings.NewReader(v.Encode()))
		r.Header.Set("Origin", "http://example.test")
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		if auth {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	form := url.Values{"csrf": {"bad"}, "read_action": {"read"}, "selection": {tokens[c.ID]}}
	if w := do(form, true); w.Code != 403 {
		t.Fatal(w.Code)
	}
	form.Set("csrf", session.CSRF)
	if w := do(form, false); w.Code != 401 {
		t.Fatal(w.Code)
	}
	w := do(form, true)
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	var result bulkReadResult
	if e = json.Unmarshal(w.Body.Bytes(), &result); e != nil || result.Processed != 1 || result.StillUnread != 0 {
		t.Fatal(result, e)
	}
}

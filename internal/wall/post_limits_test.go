package wall

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestConfiguredUnicodePostLimitAndBoundedPages(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:long")
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, MaxPostBytes: 100000})
	if e != nil {
		t.Fatal(e)
	}
	guidance, e := s.GetGuidance(p)
	if e != nil || guidance.MaxPostBytes != 100000 {
		t.Fatal(guidance, e)
	}
	body := "Context\n\n" + strings.Repeat("漢", 24000) + "\n\n```copy\necho exact-proof\n```"
	if len(body) <= 24000 || len(body) > 100000 {
		t.Fatal(len(body))
	}
	card, e := s.PutWithInitialPostKind(p, Put{Title: "Long Unicode comment proof", Namespace: "project:long", ExternalID: "long", Tags: []string{"project:long"}, NextActor: NextAssignedAgent}, body, CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	for i := 0; i < 4; i++ {
		if _, e = s.AppendEventWithMetadata(p, card.ID, body, false, nil, fmt.Sprint("long-", i), PostMetadata{Kind: CommentInformation, Labels: []string{"report"}}); e != nil {
			t.Fatal(e)
		}
	}
	first, e := s.Get(owner, card.ID, 0, 100)
	if e != nil || first.NextAfter == 0 || len(first.Posts) != 3 || first.Posts[0].Body != body {
		t.Fatal(len(first.Posts), first.NextAfter, e)
	}
	next, e := s.Get(owner, card.ID, first.NextAfter, 100)
	if e != nil || len(next.Posts) != 2 || next.NextAfter != 0 || next.Posts[0].ID != first.NextAfter+1 || next.Posts[1].Body != body {
		t.Fatal(len(next.Posts), next.NextAfter, e)
	}
	bad := strings.Repeat("漢", 33334) // 100002 bytes, not characters
	if _, e = s.AppendEventWithMetadata(p, card.ID, bad, false, nil, "reject", PostMetadata{Kind: CommentInformation}); !errors.Is(e, ErrPostBodyLimit) {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithMetadata(p, card.ID, "\xff", false, nil, "bad-utf8", PostMetadata{Kind: CommentInformation}); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	r := httptest.NewRequest("GET", "https://example.test/cards/"+card.ID, nil)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	if w.Code != 200 || !strings.Contains(w.Body.String(), "echo exact-proof") || !strings.Contains(w.Body.String(), `maxlength="100000"`) {
		t.Fatal(w.Code)
	}
	form := url.Values{"csrf": {session.CSRF}, "reply_event": {"overlimit"}, "reply_revision": {fmt.Sprint(card.Revision)}, "reply_disposition": {"unchanged"}, "post_kind": {"information"}, "body": {bad}, "post_labels": {"report"}}
	r = httptest.NewRequest("POST", "https://example.test/cards/"+card.ID+"/posts", strings.NewReader(form.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	r.Header.Set("Origin", "https://example.test")
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w = httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	if w.Code != 413 || !strings.Contains(w.Body.String(), "100000 UTF-8 bytes") || !strings.Contains(w.Body.String(), bad) || !strings.Contains(w.Body.String(), `name="post_labels"`) {
		t.Fatal(w.Code, len(w.Body.String()))
	}
}

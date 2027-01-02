package wall

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestRapidFooterNativeFormOverridesRememberedAction(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "http://example.test"})
	if e != nil {
		t.Fatal(e)
	}
	a, e := s.Put(owner, Put{Title: "A", NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	b, e := s.Put(owner, Put{Title: "B", NextActor: NextOwner})
	if e != nil {
		t.Fatal(e)
	}
	origin := queueOrigin{Search: "=Status(inbox) OrderBy(title,asc)", Name: "Inbox by title", Path: "/", Opened: 100}
	input := url.Values{
		"csrf": {session.CSRF}, "option_event": {"native-nav"}, "option_revision": {fmt.Sprint(a.Revision)}, "origin": {origin.forCard(a).token()},
		"reply_disposition": {ReplyComplete}, "reply_navigation": {navStay}, "option_shortcut": {"nav:next"}, "body": {"Unsent draft"},
	}
	request := httptest.NewRequest("POST", "/cards/"+a.ID+"/options", strings.NewReader(input.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Origin", "http://example.test")
	request.AddCookie(&http.Cookie{Name: "wall_session", Value: token})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, request)
	loc, e := url.Parse(w.Header().Get("Location"))
	if e != nil || w.Code != http.StatusSeeOther || loc.Path != "/cards/"+b.ID {
		t.Fatal(w.Code, loc, e, w.Body.String())
	}
	after, e := s.Get(owner, a.ID, 0, 100)
	if e != nil || after.Card.Status != "inbox" || after.Card.NextActor != NextOwner || len(after.Posts) != 0 || after.Card.Revision != a.Revision {
		t.Fatal(after, e)
	}
}

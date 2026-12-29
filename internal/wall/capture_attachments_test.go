package wall

import (
	"bytes"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCaptureAttachmentsAtomic(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	tok, sess, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	agent, token, e := s.AddAgent("Reviewer", []string{"agent:review"})
	if e != nil {
		t.Fatal(e)
	}
	p, e := s.Authenticate(token)
	if e != nil {
		t.Fatal(e)
	}
	_, outsideToken, e := s.AddAgent("Outside", []string{"agent:outside"})
	if e != nil {
		t.Fatal(e)
	}
	outside, e := s.Authenticate(outsideToken)
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, Attachments: AttachmentLimits{MaxFiles: 2, MaxFileBytes: 6 << 20, MaxTotalBytes: 7 << 20}})
	if e != nil {
		t.Fatal(e)
	}
	submit := func(csrf, assignment, body string, data []byte) *httptest.ResponseRecorder {
		var b bytes.Buffer
		m := multipart.NewWriter(&b)
		for k, v := range map[string]string{"csrf": csrf, "assignment": assignment, "body": body, "post_done": "1", "labels": "needs-review"} {
			if e := m.WriteField(k, v); e != nil {
				t.Fatal(e)
			}
		}
		w, e := m.CreateFormFile("attachment", "sample.log")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = w.Write(data); e != nil {
			t.Fatal(e)
		}
		if e = m.Close(); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("POST", "https://example.test/cards", &b)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("Origin", "https://example.test")
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		resp := httptest.NewRecorder()
		app.Handler().ServeHTTP(resp, r)
		return resp
	}
	choice := agent.ID + "|agent:review"
	log := bytes.Repeat([]byte("0123456789abcdef"), (5<<20)/16)
	if w := submit("wrong", choice, "Capture log", log); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := submit(sess.CSRF, agent.ID+"|agent:outside", "Capture log", log); w.Code != 409 {
		t.Fatal(w.Code, w.Body)
	}
	if w := submit(sess.CSRF, choice, "Capture log", make([]byte, (6<<20)+1)); w.Code != 413 {
		t.Fatal(w.Code, w.Body)
	}
	if pg, e := s.List(owner, Filter{Status: "all"}); e != nil || len(pg.Cards) != 0 {
		t.Fatal(pg, e)
	}
	w := submit(sess.CSRF, choice, "Capture log\n[sample](attachment:sample.log)", log)
	if w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	id := strings.TrimPrefix(w.Header().Get("Location"), "/cards/")
	thread, e := s.Get(p, id, 0, 10)
	if e != nil || thread.Card.Title != "Capture log" || thread.Card.Assignment == nil || len(thread.Posts) != 1 || !thread.Posts[0].Done || len(thread.Posts[0].Attachments) != 1 || thread.Posts[0].Attachments[0].Size != int64(len(log)) {
		t.Fatal(thread, e)
	}
	if _, e = s.Get(outside, id, 0, 10); e == nil {
		t.Fatal("outside agent gained scope")
	}
	if w := submit(sess.CSRF, "", "", []byte("native file selection")); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
}

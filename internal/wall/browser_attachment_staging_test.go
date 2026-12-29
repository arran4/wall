package wall

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
)

func TestBrowserStagedCaptureReplyEvidence(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-owner-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-owner-password")
	if e != nil {
		t.Fatal(e)
	}
	otherToken, otherSession, e := s.Login("synthetic-owner-password")
	if e != nil {
		t.Fatal(e)
	}
	l := DefaultAttachmentLimits()
	l.BrowserTransferLimit = 64 << 10
	app, e := NewApp(s, Config{BaseURL: "https://wall.example.test", CookieSecure: true, Attachments: l})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	request := func(path, auth, csrf, ct string, body []byte, hash string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest("POST", "https://wall.example.test"+path, bytes.NewReader(body))
		r.Header.Set("Origin", "https://wall.example.test")
		r.Header.Set("X-Wall-CSRF", csrf)
		r.Header.Set("Content-Type", ct)
		r.Header.Set("X-Wall-Chunk-SHA256", hash)
		r.Header.Set("X-Wall-Staged", "1")
		r.Header.Set("X-Wall-Reply", "1")
		if auth != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: auth})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	raw := bytes.Repeat([]byte("synthetic exact data"), 5000)
	stage := func(card, event string) stageStatus {
		b, _ := json.Marshal(stageBeginArgs{CardID: card, EventID: event, Name: event + ".log", Size: int64(len(raw))})
		w := request("/attachment-staging/begin", token, session.CSRF, "application/json", b, "")
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		var v stageStatus
		if e = json.Unmarshal(w.Body.Bytes(), &v); e != nil {
			t.Fatal(e)
		}
		w = request("/attachment-staging/"+v.ID+"/status", otherToken, otherSession.CSRF, "", nil, "")
		if w.Code != 404 {
			t.Fatal("foreign session", w.Code)
		}
		w = request("/attachment-staging/"+v.ID+"/status", token, "wrong", "", nil, "")
		if w.Code != 403 {
			t.Fatal(w.Code)
		}
		digest := sha256.Sum256(raw)
		path := "/attachment-staging/" + v.ID + "/chunk?offset=0"
		w = request(path, token, session.CSRF, "application/octet-stream", raw, "wrong")
		if w.Code != 409 {
			t.Fatal(w.Code)
		}
		for i := 0; i < 2; i++ {
			w = request(path, token, session.CSRF, "application/octet-stream", raw, hex.EncodeToString(digest[:]))
			if w.Code != 200 {
				t.Fatal(w.Code, w.Body)
			}
		}
		if e = json.Unmarshal(w.Body.Bytes(), &v); e != nil || v.Received != int64(len(raw)) || v.SHA256 != hex.EncodeToString(digest[:]) {
			t.Fatal(v, e)
		}
		return v
	}
	submit := func(path string, values url.Values) *httptest.ResponseRecorder {
		values.Set("csrf", session.CSRF)
		return request(path, token, session.CSRF, "application/x-www-form-urlencoded", []byte(values.Encode()), "")
	}
	a, b := stage("", "one"), stage("", "two")
	if len(raw)*2 <= int(l.BrowserTransferLimit) {
		t.Fatal("fixture too small")
	}
	values := url.Values{"title": {"staged capture"}, "body": {"capture context"}, "capture_event": {"capture-1"}, "upload_id": {a.ID, b.ID}}
	w := submit("/cards", values)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
	cardURL := w.Header().Get("X-Wall-Staged-Location")
	id := strings.TrimPrefix(cardURL, "/cards/")
	w = submit("/cards", values)
	if w.Code != 204 || w.Header().Get("X-Wall-Staged-Location") != cardURL {
		t.Fatal(w.Code, w.Body)
	}
	thread, e := s.Get(owner, id, 0, 20)
	if e != nil || len(thread.Posts) != 1 || len(thread.Posts[0].Attachments) != 2 {
		t.Fatal(thread, e)
	}
	verify := func(a AttachmentRef) {
		_, data, e := s.attachmentRange(owner, attachmentReadArgs{ID: a.ID})
		if e != nil || !bytes.Equal(data, raw) {
			t.Fatal(a, e)
		}
	}
	for _, f := range thread.Posts[0].Attachments {
		verify(f)
	}
	c := stage(id, "reply")
	values = url.Values{"body": {"staged reply"}, "reply_event": {"reply-1"}, "reply_revision": {fmt.Sprint(thread.Card.Revision)}, "reply_disposition": {ReplyUnchanged}, "upload_id": {c.ID}}
	w = submit("/cards/"+id+"/posts", values)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
	receipt := w.Header().Get("X-Wall-Reply-Post")
	w = submit("/cards/"+id+"/posts", values)
	if w.Code != 204 || w.Header().Get("X-Wall-Reply-Post") != receipt {
		t.Fatal(w.Code, w.Body)
	}
	d := stage(id, "evidence")
	values = url.Values{"event_id": {"evidence-1"}, "upload_id": {d.ID}}
	w = submit("/cards/"+id+"/evidence", values)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
	w = submit("/cards/"+id+"/evidence", values)
	if w.Code != 204 {
		t.Fatal(w.Code, w.Body)
	}
	cancelled := stage(id, "cancel")
	w = request("/attachment-staging/"+cancelled.ID+"/abort", token, session.CSRF, "", nil, "")
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	w = request("/attachment-staging/"+cancelled.ID+"/status", token, session.CSRF, "", nil, "")
	if w.Code != 404 {
		t.Fatal(w.Code)
	}
}

func TestDiskGateRejectsConcurrentVolumeAdmission(t *testing.T) {
	g := newDiskGate()
	g.probe = func(string) (string, int64, error) { return "same-volume", attachmentDiskHeadroom + 100, nil }
	release, e := g.reserve("db", 70)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = g.reserve("tmp", 31); e == nil {
		t.Fatal("overcommitted shared volume")
	}
	release()
	release()
	release, e = g.reserve("tmp", 100)
	if e != nil {
		t.Fatal(e)
	}
	release()
}

func TestDiskAdmissionRejectsBeforeStage(t *testing.T) {
	s, _ := newStore(t)
	s.diskPath = "synthetic-database"
	s.disk.probe = func(string) (string, int64, error) { return "simulated-volume", attachmentDiskHeadroom, nil }
	p := browserUploadPrincipal(Session{CSRF: "synthetic"})
	_, e := s.beginStage(p, stageBeginArgs{EventID: "low-space", Name: "fixture", Size: 1}, DefaultAttachmentLimits())
	if !errors.Is(e, errAttachmentDisk) {
		t.Fatal(e)
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM staged_attachments").Scan(&count); e != nil || count != 0 {
		t.Fatal(count, e)
	}
}

package wall

import (
	"bytes"
	"image"
	"image/png"
	"io"
	"mime"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestBrowserAttachments(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	token, session, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	card, e := s.Put(owner, Put{Title: "Upload test", Tags: []string{"project:test"}})
	if e != nil {
		t.Fatal(e)
	}
	_, allowed, e := s.AddAgent("Allowed", []string{"project:test"})
	if e != nil {
		t.Fatal(e)
	}
	_, outside, e := s.AddAgent("Outside", []string{"project:other"})
	if e != nil {
		t.Fatal(e)
	}
	const maxFile = 6 << 20
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true, Attachments: AttachmentLimits{MaxFiles: 2, MaxFileBytes: maxFile, MaxTotalBytes: 7 << 20}})
	if e != nil {
		t.Fatal(e)
	}
	h := app.Handler()
	type file struct {
		name string
		data []byte
	}
	submit := func(auth, csrf string, files ...file) *httptest.ResponseRecorder {
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		if e := m.WriteField("csrf", csrf); e != nil {
			t.Fatal(e)
		}
		if e := m.WriteField("post_kind", "action"); e != nil {
			t.Fatal(e)
		}
		if e := m.WriteField("post_done", "1"); e != nil {
			t.Fatal(e)
		}
		if e := m.WriteField("body", "Browser post"); e != nil {
			t.Fatal(e)
		}
		for _, v := range files {
			w, e := m.CreateFormFile("attachment", v.name)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = w.Write(v.data); e != nil {
				t.Fatal(e)
			}
		}
		if e := m.Close(); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("POST", "https://example.test/cards/"+card.ID+"/posts", &body)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("Origin", "https://example.test")
		if auth != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: auth})
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	log := bytes.Repeat([]byte("0123456789abcdef"), (5<<20)/16)
	large := file{"sample.log", log}
	svg := file{"active.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"></svg>`)}
	if w := submit("", session.CSRF, large); w.Code != 401 {
		t.Fatal(w.Code)
	}
	if w := submit(token, "wrong", large); w.Code != 403 {
		t.Fatal(w.Code)
	}
	if w := submit(token, session.CSRF, large, large); w.Code != 413 {
		t.Fatal("total", w.Code)
	}
	if w := submit(token, session.CSRF, large, svg, svg); w.Code != 413 {
		t.Fatal("count", w.Code)
	}
	if w := submit(token, session.CSRF, file{"huge.bin", make([]byte, maxFile+1)}); w.Code != 413 {
		t.Fatal("file", w.Code)
	}
	if w := submit(token, session.CSRF, large, svg); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	thread, e := s.Get(owner, card.ID, 0, 10)
	if e != nil || len(thread.Posts) != 1 || len(thread.Posts[0].Attachments) != 2 || !thread.Posts[0].Done || thread.Card.Status != "inbox" || thread.Card.NextActor != NextOwner {
		t.Fatal(thread, e)
	}
	lookup := map[string]AttachmentRef{}
	for _, a := range thread.Posts[0].Attachments {
		lookup[a.Name] = a
	}
	if lookup[large.name].Size != int64(len(log)) {
		t.Fatal(lookup)
	}
	get := func(path, session, bearer, rangeValue string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("GET", "https://example.test"+path, nil)
		if session != "" {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: session})
		}
		if bearer != "" {
			r.Header.Set("Authorization", "Bearer "+bearer)
		}
		if rangeValue != "" {
			r.Header.Set("Range", rangeValue)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	ref := lookup[large.name]
	if w := get(ref.URL, "", "", ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	if w := get(ref.URL, "", outside, ""); w.Code != 404 {
		t.Fatal(w.Code)
	}
	w := get(ref.URL, "", allowed, "")
	if w.Code != 200 || !bytes.Equal(w.Body.Bytes(), log) || w.Header().Get("Content-Type") != "application/octet-stream" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal(w.Code, w.Header(), w.Body.Len())
	}
	disp, params, e := mime.ParseMediaType(w.Header().Get("Content-Disposition"))
	if e != nil || disp != "attachment" || params["filename"] != large.name {
		t.Fatal(disp, params, e)
	}
	if w = get(ref.URL, token, "", "bytes=5-15"); w.Code != 206 || !bytes.Equal(w.Body.Bytes(), log[5:16]) {
		t.Fatal(w.Code, w.Body.Len())
	}
	w = get(lookup[svg.name].URL, token, "", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Code, w.Header())
	}
	var imageData bytes.Buffer
	if e = png.Encode(&imageData, image.NewRGBA(image.Rect(0, 0, 2, 2))); e != nil {
		t.Fatal(e)
	}
	if w = submit(token, session.CSRF, file{"preview.png", imageData.Bytes()}); w.Code != 303 {
		t.Fatal(w.Code, w.Body)
	}
	thread, e = s.Get(owner, card.ID, 0, 10)
	if e != nil || len(thread.Posts) != 2 {
		t.Fatal(thread, e)
	}
	img := thread.Posts[1].Attachments[0]
	w = get(img.URL, token, "", "")
	if w.Code != 200 || w.Header().Get("Content-Type") != "image/png" || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "inline") {
		t.Fatal(w.Code, w.Header())
	}
	p, e := s.Authenticate(allowed)
	if e != nil {
		t.Fatal(e)
	}
	_, b, e := s.Image(p, img.ID)
	if e != nil || !bytes.Equal(b, imageData.Bytes()) {
		t.Fatal(e)
	}
	if _, _, e = s.Image(p, ref.ID); e == nil {
		t.Fatal("large log materialized through MCP image storage")
	}
	if w = get(img.URL+"?download=1", token, "", ""); w.Code != 200 || !strings.HasPrefix(w.Header().Get("Content-Disposition"), "attachment") {
		t.Fatal(w.Code, w.Header())
	}
	if _, e = s.Append(p, card.ID, "Legacy image", false, []ImageInput{{Name: "legacy.png", Data: imageData.Bytes()}}); e != nil {
		t.Fatal(e)
	}
	thread, e = s.Get(owner, card.ID, 0, 10)
	if e != nil || len(thread.Posts[2].Images) != 1 {
		t.Fatal(thread, e)
	}
	old := thread.Posts[2].Images[0]
	if w = get(old.URL, token, "", ""); w.Code != 200 || !bytes.Equal(w.Body.Bytes(), imageData.Bytes()) {
		t.Fatal(w.Code)
	}
	var chunks int
	if e = s.db.QueryRow("SELECT count(*) FROM attachment_chunks WHERE attachment_id=?", ref.ID).Scan(&chunks); e != nil || chunks != 5 {
		t.Fatal(chunks, e)
	}
	if w = get("/cards/"+card.ID, token, "", ""); w.Code != 200 || !strings.Contains(w.Body.String(), "6 MiB per file, 7 MiB total") || !strings.Contains(w.Body.String(), ref.URL+"?download=1") {
		t.Fatal(w.Code, w.Body)
	}
}

func TestAttachmentSettings(t *testing.T) {
	d, e := (AttachmentLimits{}).normalized()
	if e != nil || d != DefaultAttachmentLimits() {
		t.Fatal(d, e)
	}
	for _, v := range []AttachmentLimits{{MaxFileBytes: -1}, {MaxFileBytes: 10, MaxTotalBytes: 9}, {MaxTotalBytes: -1}, {MaxFiles: -1}, {MaxStagedBytes: 1}, {Timeout: 1}} {
		if _, e = v.normalized(); e == nil {
			t.Fatal(v)
		}
	}
	if got := attachmentMIME(io.Reader(strings.NewReader("<html>test</html>"))); got != "application/octet-stream" {
		t.Fatal(got)
	}
}

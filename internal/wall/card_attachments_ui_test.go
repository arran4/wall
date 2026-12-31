package wall

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAttachmentTabAllVisibleFilesAndPagination(t *testing.T) {
	s, now := newStore(t)
	if err := s.Bootstrap("synthetic-owner-password"); err != nil {
		t.Fatal(err)
	}
	cookie, _, err := s.Login("synthetic-owner-password")
	if err != nil {
		t.Fatal(err)
	}
	author, _ := agent(t, s, "file-author", "project:attachment")
	peer, _ := agent(t, s, "file-peer", "project:attachment")
	outsider, _ := agent(t, s, "outsider", "project:elsewhere")
	card, err := s.Put(owner, Put{Title: "Fixture", Status: "inbox", Tags: []string{"project:attachment"}, Link: "https://example.invalid/external-reference"})
	if err != nil {
		t.Fatal(err)
	}
	raster, err := s.AppendEvent(author, card.ID, "Legacy image", false, []ImageInput{{Name: "legacy-image.png", Data: evidencePNG(t)}}, "legacy")
	if err != nil {
		t.Fatal(err)
	}
	comment, err := s.appendEventMetadataFiles(author, card.ID, "Ordinary comment file", false, nil, []FileInput{evidenceFile("comment-log.txt", []byte("comment bytes"))}, "comment", nil, DefaultAttachmentLimits(), PostMetadata{})
	if err != nil {
		t.Fatal(err)
	}
	private, err := s.appendEventMetadataFiles(author, card.ID, "Private comment file", true, nil, []FileInput{evidenceFile("private-log.txt", []byte("private bytes"))}, "private", nil, DefaultAttachmentLimits(), PostMetadata{})
	if err != nil {
		t.Fatal(err)
	}
	*now = now.Add(time.Second)
	var files []FileInput
	for j := 0; j < 52; j++ {
		files = append(files, evidenceFile(fmt.Sprintf("direct-%02d.txt", j), []byte("direct")))
	}
	if _, err = s.AddCardEvidence(author, card.ID, "direct-many", files, nil, DefaultAttachmentLimits()); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		p    Principal
		want int
	}{{owner, 55}, {author, 55}, {peer, 54}} {
		count, err := s.countCardEvidence(tc.p, card.ID)
		if err != nil || count != tc.want {
			t.Fatal(count, err)
		}
		page, err := s.ListCardEvidence(tc.p, CardEvidenceFilter{ID: card.ID, Offset: 50})
		if err != nil || page.TotalCount != tc.want || page.MatchCount != tc.want || page.First() != 51 || page.Last() != tc.want || page.PreviousOffset == nil || *page.PreviousOffset != 0 {
			t.Fatal(page, err)
		}
		found := map[string]CardEvidence{}
		for _, f := range page.Evidence {
			found[f.Name] = f
		}
		if found["legacy-image.png"].PostURL != postURL(card.ID, raster.ID) || found["comment-log.txt"].PostURL != postURL(card.ID, comment.ID) {
			t.Fatal("missing exact source comment anchors", found)
		}
		if tc.p.ID == peer.ID {
			if _, ok := found["private-log.txt"]; ok {
				t.Fatal("private note leaked")
			}
		} else if found["private-log.txt"].PostURL != postURL(card.ID, private.ID) {
			t.Fatal("owner/author private source missing")
		}
		match, err := s.ListCardEvidence(tc.p, CardEvidenceFilter{ID: card.ID, Search: "private-log", Limit: 1})
		if err != nil || match.TotalCount != tc.want || match.MatchCount != tc.want-54 {
			t.Fatal(match, err)
		}
	}
	if _, err = s.countCardEvidence(outsider, card.ID); !errors.Is(err, ErrNotFound) {
		t.Fatal("out of scope count", err)
	}
	if _, _, err = s.attachmentRange(peer, attachmentReadArgs{ID: private.Attachments[0].ID}); !errors.Is(err, ErrNotFound) {
		t.Fatal("private attachment exposed", err)
	}
	app, err := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if err != nil {
		t.Fatal(err)
	}
	get := func(query string, fragment bool) string {
		t.Helper()
		r := httptest.NewRequest("GET", "https://example.test/cards/"+card.ID+query, nil)
		r.AddCookie(&http.Cookie{Name: "wall_session", Value: cookie})
		if fragment {
			r.Header.Set("X-Wall-Fragment", "1")
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		return w.Body.String()
	}
	first := get("?tab=evidence", false)
	for _, want := range []string{"Attachments (55)", "Showing 1–50 of 55", "Upload attachments", "More attachments", "Direct card attachment"} {
		if !strings.Contains(first, want) {
			t.Fatal("missing", want)
		}
	}
	if strings.Contains(first, "Add evidence link") || strings.Contains(first, `data-wall-frame="evidence-references"`) {
		t.Fatal("duplicate external reference section")
	}
	second := get("?tab=evidence&evidence_offset=50", false)
	for _, want := range []string{"Attachments (55)", "Showing 51–55 of 55", "Previous attachments", "legacy-image.png", "comment-log.txt", "private-log.txt", fmt.Sprintf("Source comment #%d", comment.ID), fmt.Sprintf("Source comment #%d", raster.ID), fmt.Sprintf("Source comment #%d", private.ID)} {
		if !strings.Contains(second, want) {
			t.Fatal("missing", want)
		}
	}
	filtered := get("?tab=evidence&evidence_q=comment-log", true)
	for _, want := range []string{"Attachments (55)", "Showing 1–1 of 1 matching of 55 total", "comment-log.txt", "evidence-results", "evidence-search"} {
		if !strings.Contains(filtered, want) {
			t.Fatal("missing partial search result", want)
		}
	}
	if strings.Contains(filtered, "private-log.txt") {
		t.Fatal("filter returned unrelated private attachment")
	}
	links := get("?tab=links", false)
	if !strings.Contains(links, "https://example.invalid/external-reference") || !strings.Contains(links, "Attachments (55)") {
		t.Fatal("external reference or count missing")
	}
	for _, tab := range []string{"", "?tab=reference", "?tab=relationships"} {
		if !strings.Contains(get(tab, false), "Attachments (55)") {
			t.Fatal("count differs by tab", tab)
		}
	}
}

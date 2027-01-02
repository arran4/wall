package wall

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func TestRenderedCommentAndInvitationTimezones(t *testing.T) {
	s, _ := newStore(t)
	app, err := NewApp(s, Config{BaseURL: "http://localhost", BootstrapToken: "synthetic-timezone-bootstrap-token"})
	if err != nil {
		t.Fatal(err)
	}
	zone, err := time.LoadLocation("Australia/Melbourne")
	if err != nil {
		t.Fatal(err)
	}
	created := time.Date(2026, 12, 29, 23, 46, 0, 0, time.UTC).UnixMilli()
	resolved := created + int64(time.Hour/time.Millisecond)
	post := Post{ID: 1, Body: "Synthetic", Kind: CommentAction, Created: created, ResolvedAt: resolved, Done: true, Folded: true}
	var out bytes.Buffer
	if err := app.tmpl.ExecuteTemplate(&out, "discussion-post.gohtml", newDiscussionPostView(post, "card", "csrf", "", 0, zone, externalLinksExisting)); err != nil {
		t.Fatal(err)
	}
	html := out.String()
	for _, want := range []string{"Created 2026-12-30 10:46 AEDT", "Resolved 2026-12-30 11:46 AEDT"} {
		if !strings.Contains(html, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(html, "2026-12-29 23:46 UTC") || strings.Count(html, "Resolved 2026-12-30 11:46 AEDT") != 2 {
		t.Fatal("folded and expanded timestamps disagree")
	}
	out.Reset()
	if err := app.tmpl.ExecuteTemplate(&out, "invitations.gohtml", pageData{Timezone: zone, Invites: []tenantInvite{{Created: created, Expires: resolved}}}); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2026-12-30 10:46 AEDT", "2026-12-30 11:46 AEDT"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("invitation missing %s", want)
		}
	}
}

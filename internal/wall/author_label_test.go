package wall

import (
	"strings"
	"testing"
)

func TestAgentDisplayLabel(t *testing.T) {
	const id = "abcdef0123456789abcdef0123456789"
	const fallback = "agent:" + id
	tests := []struct {
		name  string
		tags  []string
		oauth bool
		want  string
	}{
		{"OAuth: ChatGPT", []string{"project:private", "agent:chatgpt"}, true, "agent:ChatGPT"},
		{"OAuth: Gemini", []string{"agent:ChatGPT"}, true, "agent:Gemini"},
		{"OAuth: ChatGPT", nil, true, "agent:ChatGPT"},
		{"OAuth: ChatGPT", []string{"agent:chatgpt", "agent:gemini"}, true, "agent:ChatGPT"},
		{"OAuth: ", nil, true, fallback},
		{"My Direct Agent", []string{"agent:other"}, false, "agent:My Direct Agent"},
		{"Owner Edited", []string{"agent:one", "agent:two"}, true, "agent:Owner Edited"},
		{"agent:Selected", nil, true, "agent:Selected"},
		{"Őwner Label", nil, false, "agent:Őwner Label"},
		{"Bad\nName", nil, false, fallback},
		{"OAuth: Owner-defined direct label", nil, false, "agent:OAuth: Owner-defined direct label"},
	}
	for _, tt := range tests {
		a := Agent{ID: id, Name: tt.name, Tags: tt.tags, OAuth: tt.oauth}
		if got := agentDisplayLabel(a); got != tt.want {
			t.Errorf("%q %q: got %q want %q", a.Name, a.Tags, got, tt.want)
		}
	}
}

func TestVisibleAgentID(t *testing.T) {
	const id = "01234567890123456789012345678901"
	if (Post{Actor: id}).VisibleAgentID() != id || (Agent{ID: id}).VisibleAgentID() != id {
		t.Fatal("stable ID unavailable")
	}
	for _, actor := range []string{owner.ID, "", "malformed:secret/path"} {
		if (Post{Actor: actor}).VisibleAgentID() != "" {
			t.Fatal("unexpected ID disclosure")
		}
	}
}

func TestCanonicalAgentLabelRetainsHistoricalAttribution(t *testing.T) {
	s, _ := newStore(t)
	a, token, err := s.AddAgent("Original name", []string{"agent:chatgpt", "project:private"}, true)
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Authenticate(token)
	if err != nil {
		t.Fatal(err)
	}
	c, err := s.Put(owner, Put{Title: "History", Tags: []string{"agent:chatgpt"}})
	if err != nil {
		t.Fatal(err)
	}
	post, err := s.Append(p, c.ID, "Recorded before rename", false, nil)
	if err != nil {
		t.Fatal(err)
	}
	checkLabel := func(want string) {
		t.Helper()
		got, err := canonicalAgentLabel(s.db, post.Actor, post.Author)
		if err != nil || got != want {
			t.Fatalf("label=%q want=%q err=%v", got, want, err)
		}
		thread, err := s.Get(owner, c.ID, 0, 20)
		if err != nil || len(thread.Posts) != 1 || thread.Posts[0].Actor != a.ID || thread.Posts[0].Author != "Original name" {
			t.Fatalf("historical actor/author altered: %+v, %v", thread, err)
		}
	}
	checkLabel("agent:Original name")
	if err = s.RenameAgent(a.ID, "ChatGPT Custom", a.Revision); err != nil {
		t.Fatal(err)
	}
	checkLabel("agent:ChatGPT Custom")
	if err = s.Revoke(a.ID); err != nil {
		t.Fatal(err)
	}
	checkLabel("agent:ChatGPT Custom")
}

func TestCanonicalAgentLabelDoesNotTrustHistoricalAuthor(t *testing.T) {
	s, _ := newStore(t)
	id := "01234567890123456789012345678901"
	got, err := canonicalAgentLabel(s.db, id, "OAuth: ChatGPT")
	if err != nil || got != "agent:"+id {
		t.Fatalf("unknown actor mislabeled: %q, %v", got, err)
	}
	if got, err = canonicalAgentLabel(s.db, owner.ID, "Owner name"); err != nil || got != "Owner name" {
		t.Fatalf("owner label=%q, err=%v", got, err)
	}
	got, err = canonicalAgentLabel(s.db, "malformed:secret/path", "Untrusted name")
	if err != nil || strings.Contains(got, "secret") || got != stableAgentLabel("malformed:secret/path") {
		t.Fatalf("malformed historical ID exposed: %q, %v", got, err)
	}
}

func TestCommentAuthorNameProjection(t *testing.T) {
	for _, tc := range []struct{ actor, canonical, name string }{
		{"agent-id", "agent:ChatGPT", "ChatGPT"},
		{"agent-id", "agent:Owner", "Owner"},
		{"agent-id", "agent:01234567890123456789", "01234567890123456789"},
		{owner.ID, "agent:Owner", "agent:Owner"},
	} {
		post := Post{Actor: tc.actor, DisplayAuthor: tc.canonical}
		if got := post.CommentAuthorName(); got != tc.name || post.DisplayAuthor != tc.canonical {
			t.Errorf("comment author = %q; canonical = %q", got, post.DisplayAuthor)
		}
	}
}

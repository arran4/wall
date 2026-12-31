package wall

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestOwnPostPresentationUsesScopedActorAndProvenance(t *testing.T) {
	s, _ := newStore(t)
	const password = "synthetic-owner-accent-123"
	if e := s.BootstrapAccount("fixture", password); e != nil {
		t.Fatal(e)
	}
	_, session, e := s.LoginAccount("fixture", password)
	if e != nil {
		t.Fatal(e)
	}
	// A deceptive display name never confers the owner's visual identity.
	p, _ := agent(t, s, "Owner", "pilot:ownpost")
	c, e := s.Put(owner, Put{Title: "Accent fixture", Tags: []string{"pilot:ownpost"}})
	if e != nil {
		t.Fatal(e)
	}
	direct, e := s.Append(owner, c.ID, "Direct human reply", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	other, e := s.Append(p, c.ID, "Agent report", false, nil)
	if e != nil {
		t.Fatal(e)
	}
	summary, e := s.AppendEventWithMetadata(p, c.ID, "User activity summary", false, nil, "accent:summary", PostMetadata{Kind: CommentSummary, SourceRefs: []string{"source:chat-accent"}})
	if e != nil {
		t.Fatal(e)
	}
	_, cli, e := s.issueCLI(session, password, "", "Synthetic script", c.ID, false, 30, "append")
	if e != nil {
		t.Fatal(e)
	}
	cliResult, e := s.appendCLI(cli, c.ID, "Delegated owner CLI result", "accent:cli", nil, AttachmentLimits{})
	if e != nil {
		t.Fatal(e)
	}
	assertIdentity := func(posts []Post, viewer Principal) {
		t.Helper()
		for _, post := range posts {
			want := viewer.ID == owner.ID && post.ID == direct.ID
			if post.OwnAuthored != want {
				t.Fatalf("post %d: own=%t, want %t (viewer %s, actor %s)", post.ID, post.OwnAuthored, want, viewer.ID, post.Actor)
			}
			raw, e := json.Marshal(post)
			if e != nil || strings.Contains(strings.ToLower(string(raw)), "ownauthored") || strings.Contains(strings.ToLower(string(raw)), "own_authored") {
				t.Fatalf("presentation field changed public API: %v", e)
			}
		}
	}
	for _, viewer := range []Principal{owner, p} {
		thread, e := s.Get(viewer, c.ID, 0, 20)
		if e != nil || len(thread.Posts) != 4 {
			t.Fatal(thread, e)
		}
		assertIdentity(thread.Posts, viewer)
		if thread.Posts[1].ID != other.ID || thread.Posts[2].ID != summary.ID || thread.Posts[3].ID != cliResult.ID || !thread.Posts[3].ViaCLI {
			t.Fatal("fixture/provenance changed")
		}
	}
	child, e := s.Fork(owner, Fork{ID: c.ID, PostID: cliResult.ID, Title: "Accent parent context", RequestID: "accent-parent"})
	if e != nil {
		t.Fatal(e)
	}
	preview, e := s.ParentContext(owner, child.ID, 0, 20)
	if e != nil || len(preview.Posts) != 4 {
		t.Fatal(preview, e)
	}
	assertIdentity(preview.Posts, owner)
	// Another tenant has its own owner principal, not access to these rows.
	second, _ := newStore(t)
	if _, e = second.Get(owner, c.ID, 0, 20); e != ErrNotFound {
		t.Fatal("foreign tenant card unexpectedly visible", e)
	}
}

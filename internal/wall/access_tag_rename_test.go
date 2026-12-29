package wall

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestAccessTagRenameAtomicNamespaceAndScope(t *testing.T) {
	s, _ := newStore(t)
	const old = "agent:old"
	const dest = "agent:renamed"
	p, token := agent(t, s, "Writer", old)
	peer, peerToken := agent(t, s, "Peer", old)
	other, _ := agent(t, s, "Other", "agent:other")
	revoked, _, e := s.AddAgent("Revoked", []string{old}, true)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.Revoke(revoked.ID); e != nil {
		t.Fatal(e)
	}
	item := CardBatchItem{EventID: "create", Namespace: old, ExternalID: "unique", Create: &BatchCreate{Title: "original", NextActor: NextAssignedAgent, InitialPost: "context", InitialKind: CommentInformation, Tags: []string{old}, Labels: []string{old, "project:notes"}}, Posts: []BatchPost{{Body: "secret note", AgentNote: true, Kind: CommentInformation}}}
	original, e := s.ApplyCardBatch(p, CardBatch{Items: []CardBatchItem{item}})
	if e != nil || original.Items[0].Status != "applied" {
		t.Fatal(original, e)
	}
	id := original.Items[0].CardID
	shared, e := s.Put(owner, Put{Title: "shared", Tags: []string{old, "agent:other"}})
	if e != nil {
		t.Fatal(e)
	}
	hidden, e := s.Put(owner, Put{Title: "other only", Tags: []string{"agent:other"}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.CreateRelation(owner, Relation{SourceID: id, TargetID: shared.ID, Condition: Condition{All: []string{old}}, Action: RelationAction{Add: []string{old}}}); e != nil {
		t.Fatal(e)
	}
	if _, e = s.updateCollectionNote(owner, CollectionNoteInput{Label: "project:notes", Body: "Historical share text"}, old, "", ""); e != nil {
		t.Fatal(e)
	}
	shortcuts := []QueueShortcut{{Name: "Mixed", View: "all", Search: `=AND(Tag("agent:old") Label("agent:old") Text("agent:old")) OrderBy(title,asc)`, Tags: `"agent:old" OR "agent:other"`}, {Name: "Plain", View: "all", Search: old}}
	if e = s.saveQueueShortcuts(owner, shortcuts); e != nil {
		t.Fatal(e)
	}
	// Destination collision in a typed query, not necessarily an existing tag.
	colliding := append(slices.Clone(shortcuts), QueueShortcut{Name: "Collision", View: "all", Search: `Tag("agent:renamed")`})
	if e = s.saveQueueShortcuts(owner, colliding); e != nil {
		t.Fatal(e)
	}
	preview, e := s.PreviewAccessTagRename(owner, old, dest)
	if e != nil || len(preview.Blockers) == 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, old, dest, preview.Snapshot); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if e = s.saveQueueShortcuts(owner, shortcuts); e != nil {
		t.Fatal(e)
	}
	if _, e = s.PreviewAccessTagRename(p, old, dest); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	if e = s.RenameAccessTag(p, old, dest, strings.Repeat("a", 64)); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	// Real pending consent is invalidated; an already issued grant stays scoped.
	client, e := s.oauthRegister("Synthetic", []string{"https://example.test/cb"}, "legacy", "none", "")
	if e != nil {
		t.Fatal(e)
	}
	verifier := strings.Repeat("v", 43)
	resource := "https://example.test/mcp"
	request := func() string {
		r, e := s.oauthRequest(oauthRequest{Client: client, Name: "Synthetic", Redirect: "https://example.test/cb", Challenge: pkce(verifier), Resource: resource, Scope: oauthScope})
		if e != nil {
			t.Fatal(e)
		}
		return r
	}
	_, code, e := s.oauthConsent(request(), []string{old}, "", false, true, false)
	if e != nil {
		t.Fatal(e)
	}
	tokens, e := s.exchangeOAuth(code, client, "https://example.test/cb", verifier, resource)
	if e != nil {
		t.Fatal(e)
	}
	oauth, _, e := s.authenticateOAuth(tokens.Access, resource)
	if e != nil {
		t.Fatal(e)
	}
	pending := request()
	// Preview race and forced mid-transaction failure leave grants/IDs intact.
	preview, e = s.PreviewAccessTagRename(owner, old, dest)
	if e != nil || len(preview.Blockers) != 0 || preview.Cards != 2 || preview.Agents != 4 || preview.Assignments != 1 || preview.Notes != 1 || preview.Shortcuts != 1 || preview.PendingOAuth != 1 {
		t.Fatal(preview, e)
	}
	if _, e = s.Update(owner, Update{ID: shared.ID, Title: ptrComment("changed while preview open")}); e != nil {
		t.Fatal(e)
	}
	if e = s.RenameAccessTag(owner, old, dest, preview.Snapshot); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	preview, e = s.PreviewAccessTagRename(owner, old, dest)
	if e != nil || len(preview.Blockers) > 0 {
		t.Fatal(preview, e)
	}
	if _, e = s.db.Exec(`CREATE TRIGGER force_rename_failure BEFORE UPDATE ON agent_tags WHEN NEW.tag='agent:renamed' BEGIN SELECT RAISE(ABORT,'forced'); END`); e != nil {
		t.Fatal(e)
	}
	if e = s.RenameAccessTag(owner, old, dest, preview.Snapshot); e == nil {
		t.Fatal("expected rollback")
	}
	if tags, e := s.grants(p); e != nil || !slices.Equal(tags, []string{old}) {
		t.Fatal(tags, e)
	}
	if n, e := countRename(s.db, "SELECT count(*) FROM access_tag_aliases"); e != nil || n != 0 {
		t.Fatal(n, e)
	}
	if _, e = s.db.Exec("DROP TRIGGER force_rename_failure"); e != nil {
		t.Fatal(e)
	}
	changes, e := s.ListChanges(p, ChangeFilter{})
	if e != nil {
		t.Fatal(e)
	}
	if e = s.RenameAccessTag(owner, old, dest, preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	if e = s.RenameAccessTag(owner, old, dest, preview.Snapshot); e != nil {
		t.Fatal("exact confirmation replay", e)
	}
	if n, e := countRename(s.db, "SELECT count(*) FROM access_tag_rename_events"); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	for _, tc := range []struct {
		tok       string
		principal Principal
	}{{token, p}, {peerToken, peer}} {
		current, e := s.Authenticate(tc.tok)
		if e != nil || current.ID != tc.principal.ID {
			t.Fatal(current, e)
		}
		if tags, e := s.grants(current); e != nil || !slices.Equal(tags, []string{dest}) {
			t.Fatal(tags, e)
		}
	}
	if p2, w, e := s.authenticateOAuth(tokens.Access, resource); e != nil || !w || p2.ID != oauth.ID {
		t.Fatal(p2, w, e)
	}
	if tags, e := s.grants(oauth); e != nil || !slices.Equal(tags, []string{dest}) {
		t.Fatal(tags, e)
	}
	if _, _, e = s.oauthConsent(pending, []string{old}, "", false, true, false); e == nil {
		t.Fatal("stale consent survived")
	}
	if _, _, e = s.oauthConsent(request(), nil, old, true, true, false); e == nil {
		t.Fatal("retired tag recreated via consent")
	}
	if _, _, e = s.AddAgent("Invalid", []string{old}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e = s.Get(other, id, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e = s.Get(p, hidden.ID, 0, 20); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	card, e := s.Get(p, id, 0, 20)
	if e != nil || card.Card.ID != id || card.Card.Namespace != old || !slices.Equal(card.Card.Tags, []string{dest}) || card.Card.Assignment == nil || card.Card.Assignment.AgentID != p.ID || card.Card.Assignment.Tag != dest || !card.Card.Assignment.Reachable || !slices.Contains(card.Card.Labels, old) {
		t.Fatal(card, e)
	}
	seen, e := s.Get(peer, id, 0, 20)
	if e != nil || len(seen.Posts) != 1 || seen.Posts[0].Private {
		t.Fatal(seen, e)
	}
	if page, e := s.ListChanges(p, ChangeFilter{Cursor: changes.NextCursor}); e != nil || !page.ResyncRequired {
		t.Fatal(page, e)
	}
	// Exact historical request replay, then new request using either namespace spelling.
	replay, e := s.ApplyCardBatch(p, CardBatch{Items: []CardBatchItem{item}})
	if e != nil || replay.Items[0].Status != "replayed" || replay.Items[0].CardID != id {
		t.Fatal(replay, e)
	}
	for i, name := range []string{old, dest} {
		v := item
		v.EventID = "alias-" + name
		v.Namespace = name
		v.Posts = nil
		copy := *v.Create
		copy.Tags = []string{dest}
		v.Create = &copy
		r, e := s.ApplyCardBatch(p, CardBatch{Items: []CardBatchItem{v}})
		if e != nil || r.Items[0].CardID != id {
			t.Fatal(i, r, e)
		}
	}
	if n, e := countRename(s.db, "SELECT count(*) FROM cards WHERE external_id='unique'"); e != nil || n != 1 {
		t.Fatal(n, e)
	}
	for _, name := range []string{old, dest} {
		v, e := s.List(p, Filter{Status: "all", Namespace: name, ExternalID: "unique"})
		if e != nil || len(v.Cards) != 1 || v.Cards[0].ID != id {
			t.Fatal(v, e)
		}
	}
	notes, e := s.collectionNotes(owner, "project:notes")
	if e != nil || len(notes) != 2 || notes[0].ShareTag != dest || notes[1].ShareTag != old {
		t.Fatal(notes, e)
	}
	saved, e := s.queueShortcuts(owner)
	if e != nil || !strings.Contains(saved[0].Search, `tag("agent:renamed")`) || !strings.Contains(saved[0].Search, `label("agent:old")`) || !strings.Contains(saved[0].Search, `text("agent:old")`) || saved[1].Search != old {
		t.Fatal(saved, e)
	}
	if e = s.saveQueueShortcuts(owner, shortcuts); !errors.Is(e, ErrConflict) {
		t.Fatal("stale saved form", e)
	}
	if e = s.Revoke(peer.ID); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Authenticate(peerToken); e == nil {
		t.Fatal("revocation lost")
	}
	// Subsequent rename retains the immutable original namespace and forbids alias reuse.
	preview, e = s.PreviewAccessTagRename(owner, dest, "agent:third")
	if e != nil || len(preview.Blockers) > 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, dest, "agent:third", preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	for _, name := range []string{old, dest, "agent:third"} {
		canonical, current, e := resolveNamespace(s.db, name)
		if e != nil || canonical != old || current != "agent:third" {
			t.Fatal(canonical, current, e)
		}
	}
	preview, e = s.PreviewAccessTagRename(owner, "agent:third", old)
	if e != nil || len(preview.Blockers) == 0 {
		t.Fatal(preview, e)
	}
}

func TestAccessTagRenameGroupQueriesAndPrerequisiteRules(t *testing.T) {
	s, _ := newStore(t)
	const old, dest = "access:old", "access:new"
	p, _ := agent(t, s, "old", old)
	other, _ := agent(t, s, "other", "access:other")
	src, e := s.Put(owner, Put{Title: "Source", Tags: []string{old}, Labels: []string{old}})
	if e != nil {
		t.Fatal(e)
	}
	target, e := s.Put(owner, Put{Title: "Target", Tags: []string{old}, Namespace: old, ExternalID: "target", Prerequisites: &PrerequisiteDeclaration{Operation: "create", All: []PrerequisiteSource{{ID: src.ID, ExpectedRevision: src.Revision}}, OnSuccess: RelationAction{Status: "inbox", NextActor: NextOwner, Add: []string{old}}}})
	if e != nil {
		t.Fatal(e)
	}
	create := func(name, query, share string) CardGroup {
		t.Helper()
		g, e := s.saveGroup(owner, CardGroup{Name: name, Query: query, ShareTag: share})
		if e != nil {
			t.Fatal(e)
		}
		return g
	}
	root := create("Root", `=Tag("access:old") OrderBy(title,asc)`, old)
	child := create("Child", `=AND(Tag("access:old") Label("access:old"))`, old)
	private := create("Hidden", `=Tag("access:old")`, "")
	for _, edge := range []GroupEdge{{root.ID, child.ID, "intersection"}, {root.ID, private.ID, "union"}} {
		if e = s.setGroupEdge(owner, edge, false); e != nil {
			t.Fatal(e)
		}
	}
	before, e := s.getGroup(p, root.ID)
	if e != nil || before.Count != 1 || len(before.Children) != 1 {
		t.Fatal(before, e)
	}
	collision := create("Collision", `=Tag("access:new")`, "")
	preview, e := s.PreviewAccessTagRename(owner, old, dest)
	if e != nil || len(preview.Blockers) == 0 {
		t.Fatal(preview, e)
	}
	if e = s.deleteGroup(owner, collision.ID, collision.Revision); e != nil {
		t.Fatal(e)
	}
	preview, e = s.PreviewAccessTagRename(owner, old, dest)
	if e != nil || len(preview.Blockers) != 0 || preview.Groups != 3 {
		t.Fatal(preview, e)
	}
	if e = s.setGroupEdge(owner, GroupEdge{root.ID, private.ID, "intersection"}, false); e != nil {
		t.Fatal(e)
	}
	if e = s.RenameAccessTag(owner, old, dest, preview.Snapshot); !errors.Is(e, ErrConflict) {
		t.Fatal("edge change did not stale preview", e)
	}
	if e = s.setGroupEdge(owner, GroupEdge{root.ID, private.ID, "union"}, false); e != nil {
		t.Fatal(e)
	}
	preview, e = s.PreviewAccessTagRename(owner, old, dest)
	if e != nil || len(preview.Blockers) != 0 {
		t.Fatal(preview, e)
	}
	if e = s.RenameAccessTag(owner, old, dest, preview.Snapshot); e != nil {
		t.Fatal(e)
	}
	after, e := s.getGroup(p, root.ID)
	if e != nil || after.Count != before.Count || len(after.Children) != 1 || after.ShareTag != "" || after.Revision != before.Revision+1 || !strings.Contains(after.EffectiveQuery, `tag("access:new")`) || !strings.Contains(after.EffectiveQuery, `label("access:old")`) {
		t.Fatal(after, e)
	}
	if _, e = s.getGroup(other, root.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if _, e = s.getGroup(p, private.ID); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	ownerView, e := s.getGroup(owner, root.ID)
	if e != nil || ownerView.ShareTag != dest {
		t.Fatal(ownerView, e)
	}
	ownerView.CardGroup.Query = `=Tag("access:old")`
	if _, e = s.saveGroup(owner, ownerView.CardGroup); !errors.Is(e, ErrConflict) {
		t.Fatal("stale group query allowed", e)
	}
	th, e := s.Get(p, target.ID, 0, 10)
	if e != nil || len(th.Prerequisites) != 1 || !slices.Equal(th.Prerequisites[0].OnSuccess.Add, []string{old}) || th.Prerequisites[0].Members[0].SourceID != src.ID {
		t.Fatal(th, e)
	}
}

func TestAgentDisplayRenameRetainsNewReferenceAndEvidenceAudit(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Old author", "tag:shared")
	peer, _ := agent(t, s, "Peer", "tag:shared")
	outside, _ := agent(t, s, "Outside", "tag:other")
	c, e := s.Put(owner, Put{Title: "Shared", Tags: []string{"tag:shared"}})
	if e != nil {
		t.Fatal(e)
	}
	zero := int64(0)
	body := "Reference"
	req := CardReferenceInput{ID: c.ID, ExpectedRevision: &zero, Body: &body, EventID: "ref"}
	ref, e := s.UpdateCardReference(p, req)
	if e != nil {
		t.Fatal(e)
	}
	file := []FileInput{evidenceFile("proof.pdf", syntheticPDF())}
	ev, e := s.AddCardEvidence(p, c.ID, "ev", file, nil, DefaultAttachmentLimits())
	if e != nil {
		t.Fatal(e)
	}
	var revision int64
	if e = s.db.QueryRow("SELECT revision FROM agents WHERE id=?", p.ID).Scan(&revision); e != nil {
		t.Fatal(e)
	}
	if e = s.RenameAgent(p.ID, "New author", revision); e != nil {
		t.Fatal(e)
	}
	th, e := s.Get(peer, c.ID, 0, 10)
	if e != nil || th.Reference.Actor != p.ID || th.Reference.Author != p.Name || th.Reference.DisplayAuthor != "agent:New author" {
		t.Fatal(th, e)
	}
	hist, e := s.ReferenceHistory(peer, CardReferenceHistoryFilter{ID: c.ID})
	if e != nil || len(hist.Revisions) != 1 || hist.Revisions[0].DisplayAuthor != th.Reference.DisplayAuthor || hist.Revisions[0].Author != p.Name {
		t.Fatal(hist, e)
	}
	page, e := s.ListCardEvidence(peer, CardEvidenceFilter{ID: c.ID})
	if e != nil || len(page.Evidence) != 1 || page.Evidence[0].Actor != p.ID || page.Evidence[0].Author != p.Name || page.Evidence[0].DisplayAuthor != th.Reference.DisplayAuthor {
		t.Fatal(page, e)
	}
	if _, e = s.ListCardEvidence(outside, CardEvidenceFilter{ID: c.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	if again, e := s.UpdateCardReference(p, req); e != nil || again != ref {
		t.Fatal(again, e)
	}
	if again, e := s.AddCardEvidence(p, c.ID, "ev", file, nil, DefaultAttachmentLimits()); e != nil || again.Attachments[0].ID != ev.Attachments[0].ID {
		t.Fatal(again, e)
	}
}

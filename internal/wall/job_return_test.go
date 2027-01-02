package wall

import (
	"database/sql"
	"errors"
	wallDB "github.com/arran4/wall/internal/db"
	"io/fs"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
)

func TestJobReturnGuard(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "Issuer", "project:job")
	peer, _ := agent(t, s, "Peer", "project:job")
	card, err := s.PutWithInitialPostKind(p, Put{Title: "Job", Namespace: "project:job", ExternalID: "guarded-job", Status: "inbox", Tags: []string{"project:job"}, NextActor: NextOwner}, "Run job", CommentAction)
	if err != nil {
		t.Fatal(err)
	}
	in := JobUploadInput{CardID: card.ID, JobID: "guarded", ReturnRevision: card.Revision}
	if _, _, err = s.issueJobUpload(peer, in); !errors.Is(err, ErrScope) {
		t.Fatal("peer issued routing authority", err)
	}
	g, token, err := s.issueJobUpload(p, in)
	if err != nil {
		t.Fatal(err)
	}
	if g.ReturnRevision != card.Revision {
		t.Fatal("missing guard")
	}
	out, err := s.submitJobUpload(g.ID, token, "result", nil, AttachmentLimits{})
	if err != nil || out.Disposition != "returned" || out.IssuerID != p.ID {
		t.Fatal("guarded result did not return", err, out)
	}
	replay, err := s.submitJobUpload(g.ID, token, "result", nil, AttachmentLimits{})
	if err != nil || !replay.Replayed || replay.ID != out.ID || replay.Disposition != out.Disposition {
		t.Fatal("missing exact replay", err)
	}
	thread, err := s.Get(owner, card.ID, 0, 20)
	if err != nil || thread.Card.NextActor != NextAssignedAgent || thread.Card.Status != "inbox" || thread.Card.Assignment.AgentID != p.ID || thread.Posts[0].Done || thread.Posts[1].Actor != p.ID || thread.Posts[1].Kind != CommentInformation {
		t.Fatal("workflow or provenance changed incorrectly", err)
	}
	// A second grant binds the current owner handoff revision.
	card, err = s.Update(owner, Update{ID: card.ID, NextActor: ptrComment(NextOwner), ExpectedRevision: &thread.Card.Revision})
	if err != nil {
		t.Fatal(err)
	}
	in.JobID = "stale"
	in.ReturnRevision = card.Revision
	g, token, err = s.issueJobUpload(p, in)
	if err != nil {
		t.Fatal(err)
	}
	title := "Owner chose a new title"
	card, err = s.Update(owner, Update{ID: card.ID, Title: &title, ExpectedRevision: &card.Revision})
	if err != nil {
		t.Fatal(err)
	}
	out, err = s.submitJobUpload(g.ID, token, "stale but useful proof", nil, AttachmentLimits{})
	if err != nil || out.Disposition != "guard_rejected" {
		t.Fatal("stale guard discarded evidence or returned", err, out)
	}
	replay, err = s.submitJobUpload(g.ID, token, "stale but useful proof", nil, AttachmentLimits{})
	if err != nil || !replay.Replayed || replay.ID != out.ID || replay.Disposition != "guard_rejected" {
		t.Fatal("wrong stale receipt", err, replay)
	}
	if _, err = s.submitJobUpload(g.ID, token, "changed proof", nil, AttachmentLimits{}); !errors.Is(err, ErrConflict) {
		t.Fatal("different replay accepted", err)
	}
	thread, err = s.Get(owner, card.ID, 0, 20)
	if err != nil || thread.Card.NextActor != NextOwner || thread.Card.Revision != card.Revision || len(thread.Posts) != 3 {
		t.Fatal("stale guard overrode user state or lost evidence", err)
	}
}

func TestJobReturnMigrationLeavesExistingGrantAppendOnly(t *testing.T) {
	files, err := wallDB.Migrations()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(files, ".")
	if err != nil {
		t.Fatal(err)
	}
	old := fstest.MapFS{}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") || entry.Name() >= "00055" {
			continue
		}
		raw, err := fs.ReadFile(files, entry.Name())
		if err != nil {
			t.Fatal(err)
		}
		old[entry.Name()] = &fstest.MapFile{Data: raw}
	}
	db, err := sql.Open("sqlite", filepath.Join(t.TempDir(), "legacy.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(1)
	if err = migrateStoreWith(db, old); err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO cards(id,title,status,namespace,external_id,created,updated) VALUES ('old','Original','inbox','','',1,1);
      INSERT INTO agents(id,name,token_hash) VALUES ('agent','Existing','stable-hash');
      INSERT INTO job_upload_grants(id,actor,card_id,job_id,token_hash,created_ms,expires_ms) VALUES ('grant','agent','old','old-job','grant-hash',1,1000)`); err != nil {
		t.Fatal(err)
	}
	if err = migrateStoreWith(db, files); err != nil {
		t.Fatal(err)
	}
	var hash, actor, card, job string
	var guard sql.NullInt64
	var expiry int64
	if err = db.QueryRow("SELECT token_hash,actor,card_id,job_id,expires_ms,return_revision FROM job_upload_grants WHERE id='grant'").Scan(&hash, &actor, &card, &job, &expiry, &guard); err != nil {
		t.Fatal(err)
	}
	if guard.Valid || hash != "grant-hash" || actor != "agent" || card != "old" || job != "old-job" || expiry != 1000 {
		t.Fatal("legacy grant was altered or gained routing authority")
	}
}

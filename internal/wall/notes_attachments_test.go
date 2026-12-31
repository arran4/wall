package wall

import (
	"errors"
	"strings"
	"testing"
)

func TestNotesAttachmentAtomicReceipt(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "notes-reader", "project:notes")
	other, _ := agent(t, s, "outsider", "project:other")
	c := relationPut(t, s, "Notes fixture", "inbox", "project:notes")
	data := evidencePNG(t)
	// Existing evidence has the same name, so a filename-only link is ambiguous.
	if _, e := s.AddCardEvidence(owner, c.ID, "prior", []FileInput{evidenceFile("same.png", data)}, nil, DefaultAttachmentLimits()); e != nil {
		t.Fatal(e)
	}
	rev := int64(0)
	body := "![proof](new-attachment:same.png)"
	in := CardReferenceInput{ID: c.ID, ExpectedRevision: &rev, Body: &body, EventID: "note-proof"}
	files := []FileInput{evidenceFile("same.png", data)}
	receipt, e := s.updateNoteWithFiles(owner, owner, in, files, nil, DefaultAttachmentLimits())
	if e != nil {
		t.Fatal(e)
	}
	replay, e := s.updateNoteWithFiles(owner, owner, in, files, nil, DefaultAttachmentLimits())
	if e != nil || replay != receipt {
		t.Fatal(replay, e)
	}
	got, e := s.Get(p, c.ID, 0, 10)
	if e != nil || len(got.Posts) != 0 || !strings.Contains(got.Reference.Body, "/attachments/") || strings.Contains(got.Reference.Body, "new-attachment:") {
		t.Fatal(got, e)
	}
	evidence, e := s.ListCardEvidence(p, CardEvidenceFilter{ID: c.ID})
	if e != nil || len(evidence.Evidence) != 2 {
		t.Fatal(evidence, e)
	}
	if _, e = s.ListCardEvidence(other, CardEvidenceFilter{ID: c.ID}); !errors.Is(e, ErrNotFound) {
		t.Fatal(e)
	}
	in.EventID = "stale"
	if _, e = s.updateNoteWithFiles(owner, owner, in, files, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	bad := "![missing](new-attachment:missing.png)"
	in.Body = &bad
	in.ExpectedRevision = &receipt.Revision
	in.EventID = "bad"
	if _, e = s.updateNoteWithFiles(owner, owner, in, []FileInput{evidenceFile("same.png", data)}, nil, DefaultAttachmentLimits()); !errors.Is(e, ErrInvalid) {
		t.Fatal(e)
	}
	evidence, e = s.ListCardEvidence(owner, CardEvidenceFilter{ID: c.ID})
	if e != nil || len(evidence.Evidence) != 2 {
		t.Fatal("partial publication", evidence, e)
	}
}

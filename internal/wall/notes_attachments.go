package wall

import (
	"net/url"
	"regexp"
	"strings"
)

// Pending links are a browser-only draft representation. Persist stable,
// exact attachment IDs rather than ambiguous shared filename references.
var pendingNoteAttachment = regexp.MustCompile(`\]\(new-attachment:([^\s)]+)\)`)

func bindNoteAttachments(body string, refs []AttachmentRef) (string, error) {
	byName := map[string]AttachmentRef{}
	for _, ref := range refs {
		if _, ok := byName[ref.Name]; ok {
			return "", ErrInvalid
		}
		byName[ref.Name] = ref
	}
	used := map[string]bool{}
	valid := true
	body = pendingNoteAttachment.ReplaceAllStringFunc(body, func(raw string) string {
		match := pendingNoteAttachment.FindStringSubmatch(raw)
		name, e := url.PathUnescape(match[1])
		ref, ok := byName[name]
		if e != nil || !ok {
			valid = false
			return raw
		}
		used[name] = true
		return "](" + ref.URL + ")"
	})
	if !valid {
		return "", ErrInvalid
	}
	// Native file pickers without JS and deliberately removed markers still
	// produce a discoverable, exact link to every successfully attached file.
	for _, ref := range refs {
		if used[ref.Name] {
			continue
		}
		label := strings.NewReplacer("\\", "\\\\", "[", "\\[", "]", "\\]").Replace(ref.Name)
		image := ""
		if ref.InlineImage() {
			image = "!"
		}
		body += "\n\n" + image + "[" + label + "](" + ref.URL + ")"
	}
	if strings.Contains(body, "](new-attachment:") {
		return "", ErrInvalid
	}
	return body, nil
}

// The note revision and new direct card evidence share one transaction. The
// replay key covers the original draft and file digests/staged IDs before
// converting placeholders to random attachment IDs. Rollback leaves the
// original note intact and staged uploads uncommitted.
func (s *Store) updateNoteWithFiles(p, stagePrincipal Principal, in CardReferenceInput, files []FileInput, ids []string, limits AttachmentLimits) (CardReferenceReceipt, error) {
	var out CardReferenceReceipt
	if !p.Owner || in.EventID == "" || in.Body == nil || in.ExpectedRevision == nil || *in.ExpectedRevision < 0 || len(files)+len(ids) == 0 || limits.exceedsCount(len(files)+len(ids)) || len(files) > 0 && len(ids) > 0 {
		return out, ErrInvalid
	}
	var total int64
	for _, f := range files {
		if _, e := attachmentName(f.Name); e != nil || f.Reader == nil || f.Size <= 0 || f.Size > limits.MaxFileBytes || f.Size > limits.remaining(total) {
			return out, ErrInvalid
		}
		total += f.Size
	}
	digest, e := mutationDigest(in.EventID, struct {
		Draft CardReferenceInput
		Files []FileInput
		IDs   []string
	}{in, files, ids})
	if e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if _, e = getCard(tx, p, in.ID); e != nil {
		return out, e
	}
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	if found, e := lookupMutation(tx, p, in.ID, "card_reference", in.EventID, digest, &out); found || e != nil {
		return out, e
	}
	old, e := latestCardReference(s.queries.WithTx(tx), in.ID)
	if e != nil {
		return out, e
	}
	if old.Revision != *in.ExpectedRevision {
		return out, ErrConflict
	}
	staged, stagedBytes, e := selectStaged(tx, stagePrincipal, in.ID, ids, limits, s.stamp(), total)
	if e != nil {
		return out, e
	}
	release, e := s.reserveAttachmentDisk(stagedBytes-total, 0)
	if e != nil {
		return out, e
	}
	defer release()
	now := s.stamp()
	target := attachmentTarget{cardID: in.ID, actor: p.ID, author: p.Name, created: now}
	refs := []AttachmentRef{}
	buf := make([]byte, attachmentChunkBytes)
	for _, file := range files {
		ref, e := insertTargetAttachmentReader(tx, target, file.Name, file.Size, file.Reader, buf)
		if e != nil {
			return out, e
		}
		refs = append(refs, ref)
	}
	for _, v := range staged {
		ref, e := insertStagedTargetAttachment(tx, stagePrincipal, in.ID, target, v, now)
		if e != nil {
			return out, e
		}
		refs = append(refs, ref)
	}
	body, e := bindNoteAttachments(*in.Body, refs)
	if e != nil {
		return out, e
	}
	inner := in
	inner.EventID = ""
	inner.Body = &body
	out, e = s.updateCardReferenceTx(tx, p, inner)
	if e != nil {
		return out, e
	}
	if e = recordMutation(tx, p, in.ID, "card_reference", in.EventID, digest, out); e != nil {
		return out, e
	}
	return out, tx.Commit()
}

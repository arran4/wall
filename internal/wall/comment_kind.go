package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/arran4/wall/internal/db/sqlc"
)

const (
	CommentLegacy      = "legacy"
	CommentAction      = "action"
	CommentInformation = "information"
	CommentSummary     = "summary"
)

var ErrOpenActions = fmt.Errorf("%w: unresolved actionable comments", ErrConflict)
var errSupersedeFields = fmt.Errorf("%w: superseding requires a new unresolved public action, stable event, distinct IDs and reason", ErrInvalid)
var errSupersedeSelection = fmt.Errorf("%w: selected replacement targets must be unresolved public actions on this discussion", ErrInvalid)

type PostMetadata struct {
	ResponseChoices []CommentChoiceDefinition
	// ReplyDisposition is browser-owner-only. MCP uses the existing typed routing.
	ReplyDisposition      string
	ReplyAgent            string
	ReplySchedule         *scheduleConfirmation
	browserStagePrincipal Principal
	OwnerAttention        bool
	Labels                []string
	NextActor             string
	ExpectedRevision      *int64
	Acknowledgement       AppendAcknowledgement
	Kind                  string
	SourceRefs            []string
	Done                  *bool
	ResolutionEvidence    string
	SupersedesPostIDs     []int64
	SupersedeReason       string
	allowSupersession     bool // Only the event-based append transaction may resolve prior posts.
}

func normalizePostMetadata(p Principal, private bool, eventID string, meta PostMetadata) (PostMetadata, string, bool, error) {
	if meta.OwnerAttention && (private || p.Owner) {
		return meta, "", false, ErrInvalid
	}
	labels, e := tagsValid(meta.Labels)
	if e != nil {
		return meta, "", false, e
	}
	if len(labels) == 0 {
		labels = nil
	}
	meta.Labels = labels
	kind := meta.Kind
	if kind == "" {
		kind = CommentLegacy
	}
	if kind != CommentLegacy && kind != CommentAction && kind != CommentInformation && kind != CommentSummary {
		return meta, "", false, ErrInvalid
	}
	if private && kind == CommentAction {
		return meta, "", false, fmt.Errorf("%w: actionable comments must be visible on the discussion", ErrInvalid)
	}
	if kind == CommentSummary {
		if p.Owner || eventID == "" || len(meta.SourceRefs) == 0 || len(meta.SourceRefs) > 16 {
			return meta, "", false, ErrInvalid
		}
		seen := map[string]bool{}
		for _, ref := range meta.SourceRefs {
			if !summaryRefValid(ref) || seen[ref] {
				return meta, "", false, ErrInvalid
			}
			seen[ref] = true
		}
	} else if len(meta.SourceRefs) != 0 {
		return meta, "", false, ErrInvalid
	}
	meta.Kind = kind
	if len(meta.SourceRefs) == 0 {
		meta.SourceRefs = nil
	}
	done := false
	if meta.Done != nil {
		done = *meta.Done
	}
	if (kind == CommentSummary || kind == CommentInformation) && done {
		return meta, "", false, fmt.Errorf("%w: informational comments are not completed tasks", ErrInvalid)
	}
	meta.ResolutionEvidence = strings.TrimSpace(meta.ResolutionEvidence)
	if len(meta.ResolutionEvidence) > 2000 || (!done && meta.ResolutionEvidence != "") {
		return meta, "", false, ErrInvalid
	}
	if kind == CommentAction && done && !p.Owner && meta.ResolutionEvidence == "" {
		return meta, "", false, fmt.Errorf("%w: verified completion evidence is required", ErrInvalid)
	}

	if len(meta.ResponseChoices) > 0 {
		if p.Owner || private || kind != CommentAction || done || eventID == "" || meta.NextActor != NextOwner || meta.ExpectedRevision == nil || !meta.allowSupersession {
			return meta, "", false, fmt.Errorf("%w: response choices require an unresolved public owner-directed agent action, event ID and current revision", ErrInvalid)
		}
		meta.ResponseChoices, e = normalizeCommentChoices(meta.ResponseChoices)
		if e != nil {
			return meta, "", false, e
		}
	}
	meta.SupersedeReason = strings.TrimSpace(meta.SupersedeReason)
	if len(meta.SupersedesPostIDs) != 0 || meta.SupersedeReason != "" {
		if !meta.allowSupersession || private || kind != CommentAction || done || eventID == "" || len(meta.SupersedesPostIDs) == 0 || len(meta.SupersedesPostIDs) > 100 || meta.SupersedeReason == "" || len(meta.SupersedeReason) > 2000 {
			return meta, "", false, errSupersedeFields
		}
		meta.SupersedesPostIDs = slices.Clone(meta.SupersedesPostIDs)
		slices.Sort(meta.SupersedesPostIDs)
		for i, id := range meta.SupersedesPostIDs {
			if id <= 0 || i > 0 && id == meta.SupersedesPostIDs[i-1] {
				return meta, "", false, errSupersedeFields
			}
		}
	}

	refs := "[]"
	if len(meta.SourceRefs) > 0 {
		b, e := json.Marshal(meta.SourceRefs)
		if e != nil {
			return meta, "", false, e
		}
		refs = string(b)
	}
	return meta, refs, done, nil
}

// Public legacy comments remain unresolved until explicitly completed or
// classified. They do not block explicit card closure for existing discussions.
func countComments(q cardQueryer, cardID string) (total, open, legacy, skipped int, e error) {
	r, e := sqlc.New(q).CountCardComments(context.Background(), cardID)
	return int(r.ActionCount), int(r.OpenActions), int(r.OpenLegacy), int(r.SkippedActions), e
}

// Comment resolution and successful card closure are separate operations.
// Preserve lifecycle and next actor unless an explicit route is supplied or
// unresolved public actionable work requires reopening a successfully closed card.
// Any actual routing/reopening uses the existing transaction and rule executor.
func (s *Store) applyCommentRouting(tx *sql.Tx, p Principal, cardID string) error {
	return s.applyCommentRoutingWithNextActor(tx, p, cardID, "")
}
func (s *Store) applyCommentRoutingWithNextActor(tx *sql.Tx, p Principal, cardID, desired string) error {
	before, e := scanCard(tx.QueryRow("SELECT "+cols+" FROM cards c WHERE c.id=?", cardID))
	if e != nil {
		return e
	}
	if e = enrichCard(tx, p, &before); e != nil {
		return e
	}
	status := ""
	if before.Status == "done" && before.OpenActions > 0 {
		status = "inbox"
	}
	if status == "inbox" && desired == "" {
		desired = NextOwner
	}
	if status == "" && desired == "" {
		return nil
	}
	if ownerTerminalStatus(before.Status) || before.Status == "hold" {
		if desired != "" {
			return ErrConflict
		}
		return nil
	}
	after, changed, e := s.applyWorkflowAction(tx, before, RelationAction{Status: status, NextActor: desired}, workflowStatusAuthority{Actor: p, Source: "comment"})
	if e != nil {
		return e
	}
	if changed {
		return s.applyRelations(tx, p, before, after)
	}
	return nil
}

// ClassifyComment is an explicit owner correction of legacy/action/information
// classification. It preserves the comment text, original actor, attachments,
// and resolution, and records each reclassification in immutable history.
func (s *Store) ClassifyComment(p Principal, cardID string, postID int64, expected, kind string) error {
	if !p.Owner {
		return ErrScope
	}
	if kind != CommentLegacy && kind != CommentAction && kind != CommentInformation {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.get(p, cardID); e != nil {
		return e
	}
	private, e := s.visiblePost(p, cardID, postID)
	if e != nil {
		return e
	}
	if private && kind == CommentAction {
		return ErrInvalid
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var current string
	if e = tx.QueryRow("SELECT kind FROM posts WHERE id=?", postID).Scan(&current); e != nil {
		return e
	}
	if current == CommentSummary {
		return ErrInvalid
	}
	if current != expected {
		return fmt.Errorf("%w: comment classification changed", ErrConflict)
	}
	if current == kind {
		return nil
	}
	if kind == CommentInformation {
		if _, e = writePostResolution(tx, p, postID, false, s.stamp(), "Reclassified as informational"); e != nil {
			return e
		}
	}
	if _, e = tx.Exec("UPDATE posts SET kind=?,intended_actor=NULL WHERE id=?", kind, postID); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO post_kind_edits(post_id,actor,old_kind,new_kind,created) VALUES(?,?,?,?,?)", postID, p.ID, current, kind, s.stamp()); e != nil {
		return e
	}
	actor := ""
	if private {
		if e = tx.QueryRow("SELECT actor FROM posts WHERE id=?", postID).Scan(&actor); e != nil {
			return e
		}
	}
	// Classification changes card metadata, not the comment's historical
	// resolution. Public changes receive a new card revision. Private note
	// classifications do not mutate shared metadata or leak into its feed.
	if !private {
		if _, e = tx.Exec("UPDATE cards SET revision=revision+1,updated=? WHERE id=?", s.stamp(), cardID); e != nil {
			return e
		}
	}
	if e = recordChange(tx, cardID, "card_updated", 0, actor, ""); e != nil {
		return e
	}
	if !private {
		if e = s.applyCommentRouting(tx, p, cardID); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func parseSummaryRefs(raw string) ([]string, error) {
	var refs []string
	if e := json.Unmarshal([]byte(raw), &refs); e != nil {
		return nil, e
	}
	if len(refs) == 0 {
		return nil, nil
	}
	return refs, nil
}
func commentKindDigest(kind string) string {
	if kind == CommentLegacy {
		return ""
	}
	return strings.TrimSpace(kind)
}

// Stable event references are accepted when no direct external URL exists;
// they are displayed as text, never interpreted as or fetched from a URL.
func summaryRefValid(ref string) bool {
	if ref != "" && linkValid(ref) {
		return true
	}
	id, ok := strings.CutPrefix(ref, "source:")
	if !ok || id == "" || len(id) > 160 {
		return false
	}
	for _, r := range id {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("._:-/", r)) {
			return false
		}
	}
	return true
}

func initialResolutionOutcome(kind string) string {
	if kind == CommentAction {
		return "completed"
	}
	return ""
}
func writePostResolution(tx *sql.Tx, p Principal, postID int64, done bool, now int64, evidence string) (bool, error) {
	return writePostResolutionOutcome(tx, p, postID, done, now, evidence, "", 0)
}
func writePostResolutionOutcome(tx *sql.Tx, p Principal, postID int64, done bool, now int64, evidence, outcome string, followUp int64) (bool, error) {
	var res sql.Result
	var e error
	if done {
		res, e = tx.Exec("INSERT INTO post_done(post_id,resolved_ms,resolved_by,resolved_author,evidence,outcome,follow_up_post_id) VALUES(?,?,?,?,?,?,NULLIF(?,0)) ON CONFLICT DO NOTHING", postID, now, p.ID, p.Name, evidence, outcome, followUp)
	} else {
		res, e = tx.Exec("DELETE FROM post_done WHERE post_id=?", postID)
	}
	if e != nil {
		return false, e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return false, e
	}
	if n == 0 {
		return false, nil
	}
	_, e = tx.Exec("INSERT INTO post_resolution_history(post_id,actor,author,done,evidence,outcome,follow_up_post_id,created) VALUES(?,?,?,?,?,?,NULLIF(?,0),?)", postID, p.ID, p.Name, done, evidence, outcome, followUp, now)
	return true, e
}

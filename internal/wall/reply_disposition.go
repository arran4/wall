package wall

import (
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"io"
	"mime/multipart"
)

const (
	ReplyQueueAgent = "queue_agent"
	ReplyQueueOwner = "queue_owner"
	ReplyQueueNone  = "queue_none"
	ReplyComplete   = "complete"
	ReplyUnchanged  = "unchanged"
	ReplySchedule   = "schedule"
)

// Default to the explicit agent handoff only where the existing conservative
// owner-reply rule would allow it. The owner can still deliberately choose
// another enabled disposition.
func (s *Store) defaultReplyDisposition(card Card) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	current, e := getCard(s.db, owner, card.ID)
	if e != nil {
		return "", e
	}
	if current.Revision != card.Revision {
		return ReplyUnchanged, nil
	}
	destination, e := defaultOwnerReplyDestination(s.db, owner, current, PostMetadata{Kind: CommentLegacy})
	if e != nil {
		return "", e
	}
	if destination == NextAssignedAgent {
		return ReplyQueueAgent, nil
	}
	return ReplyUnchanged, nil
}

func validateReplyDisposition(q cardQueryer, p Principal, card Card, meta PostMetadata) error {
	if (meta.ReplyDisposition == ReplySchedule) != (meta.ReplySchedule != nil) {
		return ErrInvalid
	}
	switch meta.ReplyDisposition {
	case ReplySchedule:
		c := meta.ReplySchedule
		if c.CardID != card.ID || c.Revision != card.Revision || !nextActorValid(c.Actor) ||
			!statusValid(c.Status) || c.Status == "scheduled" || terminalStatus(c.Status) || ownerStatus(c.Status) {
			return ErrInvalid
		}
		if card.Status == "hold" || terminalStatus(card.Status) {
			return ErrConflict
		}
		if card.Status == "blocked" && c.Actor != card.NextActor {
			return ErrConflict
		}
		if c.ReturnAgent != "" {
			if e := validateTimerDestination(q, p, card, RelationAction{Status: c.Status, NextActor: c.Actor}, c.ReturnAgent); e != nil {
				return e
			}
		}
		return checkSchedulePreference(q, *c)

	case ReplyQueueOwner, ReplyQueueNone:
		if !p.Owner {
			return ErrScope
		}
		if card.Status != "inbox" {
			return fmt.Errorf("%w: explicitly return this card to the inbox first", ErrConflict)
		}
		return nil
	case ReplyQueueAgent:
		if card.Status != "inbox" {
			return fmt.Errorf("%w: explicitly return this card to the inbox first", ErrConflict)
		}
		if meta.ReplyAgent == "" {
			return validateNextActor(q, p, card, NextAssignedAgent)
		}
		if !p.Owner {
			return ErrScope
		}
		agents, e := eligibleReplyAgents(q, card.ID)
		if e != nil {
			return e
		}
		if meta.ReplyAgent == firstAvailableAgent {
			if len(agents) == 0 {
				return fmt.Errorf("%w: First available requires an eligible agent", ErrConflict)
			}
			return nil
		}
		if _, ok := agents[meta.ReplyAgent]; !ok {
			return fmt.Errorf("%w: selected agent is no longer eligible", ErrConflict)
		}
		return nil
	case ReplyComplete:
		_, open, _, skipped, e := countComments(q, card.ID)
		if e != nil {
			return e
		}
		if meta.Kind == CommentAction || open > 0 {
			return ErrOpenActions
		}
		if card.Status != "done" && skipped > 0 {
			return fmt.Errorf("%w: confirm verified overall completion explicitly with a status reason", ErrConflict)
		}
		if card.Status == "hold" || ownerTerminalStatus(card.Status) {
			return ErrConflict
		}
		return nil
	case ReplyUnchanged:
		if terminalStatus(card.Status) && meta.Kind == CommentAction {
			return fmt.Errorf("%w: explicitly reopen before adding an actionable reply", ErrConflict)
		}
		return nil
	default:
		return ErrInvalid
	}
}

func (s *Store) applyReplyDisposition(tx *sql.Tx, p Principal, id string, meta PostMetadata) (string, error) {
	disposition := meta.ReplyDisposition
	if disposition == ReplyUnchanged {
		return "", nil
	}
	before, e := getCard(tx, p, id)
	if e != nil {
		return "", e
	}
	if e = enrichCard(tx, p, &before); e != nil {
		return "", e
	}
	if disposition == ReplySchedule {
		c := meta.ReplySchedule
		result, e := s.scheduleCardTx(tx, p, before, ScheduleInput{CardID: id, ExpectedRevision: c.Revision, DueMS: c.DueMS, Action: RelationAction{Status: c.Status, NextActor: c.Actor}, ReturnAgent: c.ReturnAgent})
		return result.TimerID, e
	}
	if disposition == ReplyQueueOwner {
		return "", s.routeOwnerOrNoneTx(tx, before, NextOwner)
	}
	if disposition == ReplyQueueNone {
		return "", s.routeOwnerOrNoneTx(tx, before, NextNone)
	}
	if disposition == ReplyQueueAgent && meta.ReplyAgent != "" {
		return "", s.sendReplyToAgent(tx, before, meta.ReplyAgent)
	}
	action := RelationAction{NextActor: NextAssignedAgent}
	if disposition == ReplyComplete {
		action = RelationAction{Status: "done", NextActor: NextNone}
	}
	after, changed, e := s.applyWorkflowAction(tx, before, action, workflowStatusAuthority{Actor: p, Source: "manual", OwnerAuthorized: true})
	if e == nil && changed {
		e = s.applyRelations(tx, p, before, after)
	}
	return "", e
}

// Browser multipart files are already bounded and spooled by net/http. Hash
// their actual content in a streaming pass for exact retry receipts, then use
// the same append transaction as MCP rather than a second mutation path.
func (s *Store) appendBrowserReply(id, body, event string, meta PostMetadata, headers []*multipart.FileHeader, limits AttachmentLimits) (Post, error) {
	if meta.ReplyDisposition == "" {
		return Post{}, ErrInvalid
	}
	if e := validateAttachmentFiles(headers, limits); e != nil {
		return Post{}, e
	}
	files := make([]FileInput, 0, len(headers))
	for _, fh := range headers {
		f, e := fh.Open()
		if e != nil {
			return Post{}, e
		}
		defer f.Close()
		h := sha256.New()
		n, e := io.Copy(h, f)
		if e != nil || n != fh.Size {
			return Post{}, ErrInvalid
		}
		if _, e = f.Seek(0, io.SeekStart); e != nil {
			return Post{}, e
		}
		files = append(files, FileInput{Name: fh.Filename, Size: fh.Size, SHA256: hex.EncodeToString(h.Sum(nil)), Reader: f})
	}
	return s.appendEventMetadataFiles(owner, id, body, false, nil, files, event, nil, limits, meta)
}

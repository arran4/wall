package wall

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/arran4/wall/internal/db/sqlc"
)

const (
	maxBatchItems = 20
	maxBatchBytes = 512 << 10
	maxBatchPosts = 10
)

type CardBatch struct {
	Items []CardBatchItem `json:"items"`
}

type CardBatchItem struct {
	EventID    string       `json:"event_id"`
	CardID     string       `json:"id,omitempty"`
	Namespace  string       `json:"namespace,omitempty"`
	ExternalID string       `json:"external_id,omitempty"`
	Create     *BatchCreate `json:"create,omitempty"`
	Update     *BatchUpdate `json:"update,omitempty"`
	Posts      []BatchPost  `json:"posts,omitempty"`
}

type BatchCreate struct {
	Prerequisites         *PrerequisiteDeclaration `json:"prerequisites,omitempty"`
	StatusReason          string                   `json:"status_reason,omitempty"`
	WaitingKind           *string                  `json:"waiting_kind,omitempty" jsonschema:"Explicit blocked classification; same values and reason requirement as wall_update_card."`
	NextActor             string                   `json:"next_actor"`
	Title                 string                   `json:"title"`
	InitialPost           string                   `json:"initial_post"`
	InitialKind           string                   `json:"initial_kind,omitempty"`
	Status                string                   `json:"status,omitempty"`
	Link                  string                   `json:"link,omitempty"`
	Tags                  []string                 `json:"tags"`
	Labels                []string                 `json:"labels,omitempty"`
	DeferUntil            int64                    `json:"defer_until_ms,omitempty"`
	InitialPostLabels     []string                 `json:"initial_post_labels,omitempty"`
	InitialOwnerAttention bool                     `json:"initial_owner_attention,omitempty"`
}

type BatchUpdate struct {
	Prerequisites    *PrerequisiteDeclaration `json:"prerequisites,omitempty"`
	StatusReason     string                   `json:"status_reason,omitempty"`
	WaitingKind      *string                  `json:"waiting_kind,omitempty" jsonschema:"Explicit blocked classification; same values and reason requirement as wall_update_card."`
	NextActor        *string                  `json:"next_actor,omitempty"`
	ExpectedRevision int64                    `json:"expected_revision"`
	Title            *string                  `json:"title,omitempty"`
	Status           *string                  `json:"status,omitempty"`
	Link             *string                  `json:"link,omitempty"`
	Tags             *[]string                `json:"tags,omitempty"`
	Labels           *[]string                `json:"labels,omitempty"`
	DeferUntil       *int64                   `json:"defer_until_ms,omitempty"`
}

type BatchPost struct {
	Labels                []string `json:"labels,omitempty"`
	OwnerAttention        bool     `json:"owner_attention,omitempty"`
	NextActor             string   `json:"next_actor,omitempty"`
	ExpectedRevision      *int64   `json:"expected_revision,omitempty"`
	Body                  string   `json:"body"`
	AgentNote             bool     `json:"agent_note"`
	Kind                  string   `json:"kind,omitempty"`
	Done                  *bool    `json:"done,omitempty"`
	SourceRefs            []string `json:"source_refs,omitempty"`
	ResolutionEvidence    string   `json:"resolution_evidence,omitempty"`
	AcknowledgePriorPosts *bool    `json:"acknowledge_prior_posts,omitempty"`
	ReadThroughPost       *int64   `json:"read_through_post,omitempty"`
}

type BatchPostReceipt struct {
	Labels         []string `json:"labels,omitempty"`
	OwnerAttention bool     `json:"owner_attention,omitempty"`
	ID             int64    `json:"id"`
	URL            string   `json:"post_url,omitempty"`
}
type CardBatchResult struct {
	EventID   string             `json:"event_id"`
	Status    string             `json:"status"`
	ErrorCode string             `json:"error_code,omitempty"`
	CardID    string             `json:"card_id,omitempty"`
	Revision  int64              `json:"revision,omitempty"`
	CardURL   string             `json:"card_url,omitempty"`
	Posts     []BatchPostReceipt `json:"posts,omitempty"`
}

type CardBatchReceipt struct {
	Items []CardBatchResult `json:"items"`
}

// ApplyCardBatch deliberately commits one item at a time. Items are processed
// in input order, including repeated targets with distinct stable event IDs.
// An invalid envelope does not mutate any card. A failed item rolls back only
// that item, including initial content, changes, and receipts.
func (s *Store) ApplyCardBatch(p Principal, batch CardBatch) (CardBatchReceipt, error) {
	if len(batch.Items) < 1 || len(batch.Items) > maxBatchItems || p.Owner {
		return CardBatchReceipt{}, ErrInvalid
	}
	raw, e := json.Marshal(batch)
	if e != nil || len(raw) > maxBatchBytes {
		return CardBatchReceipt{}, ErrInvalid
	}
	seen := map[string]bool{}
	for _, item := range batch.Items {
		if item.EventID == "" || seen[item.EventID] {
			return CardBatchReceipt{}, ErrInvalid
		}
		if _, e = mutationDigest(item.EventID, item); e != nil {
			return CardBatchReceipt{}, ErrInvalid
		}
		seen[item.EventID] = true
	}
	out := CardBatchReceipt{Items: make([]CardBatchResult, 0, len(batch.Items))}
	for _, item := range batch.Items {
		r, e := s.applyCardBatchItem(p, item)
		if e != nil {
			// Never return data from a failed or inaccessible card, even a
			// receipt recorded while the principal formerly had access.
			r = CardBatchResult{EventID: item.EventID, Status: "error", ErrorCode: batchErrorCode(e)}
		}
		out.Items = append(out.Items, r)
	}
	return out, nil
}
func batchErrorCode(e error) string {
	switch {
	case errors.Is(e, ErrInvalid):
		return "invalid"
	case errors.Is(e, ErrOpenActions):
		return "open_actions"
	case errors.Is(e, ErrConflict):
		return "conflict"
	case errors.Is(e, ErrNotFound):
		return "not_found"
	case errors.Is(e, ErrScope):
		return "denied"
	default:
		return "internal"
	}
}

func (s *Store) applyCardBatchItem(p Principal, item CardBatchItem) (CardBatchResult, error) {
	var out CardBatchResult
	if (item.CardID == "") == (item.Namespace == "" && item.ExternalID == "") ||
		(item.Namespace == "") != (item.ExternalID == "") ||
		(item.Create != nil && item.CardID != "") ||
		(item.Create == nil && item.Update == nil && len(item.Posts) == 0) || len(item.Posts) > maxBatchPosts {
		return out, ErrInvalid
	}
	if item.Update != nil && item.Update.ExpectedRevision < 1 {
		return out, ErrInvalid
	}
	digest, e := mutationDigest(item.EventID, item)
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
	if e = requireWrite(tx, p); e != nil {
		return out, e
	}
	queries := s.queries.WithTx(tx)
	ctx := context.Background()
	prior, e := queries.GetCardBatchReceipt(ctx, sqlc.GetCardBatchReceiptParams{Actor: p.ID, EventID: item.EventID})
	if e == nil {
		if _, e = getCard(tx, p, prior.CardID); e != nil {
			return out, e
		}
		if prior.Digest != digest {
			return out, ErrConflict
		}
		if e = json.Unmarshal(prior.Response, &out); e != nil {
			return CardBatchResult{}, e
		}
		out.Status = "replayed"
		return out, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	var card Card
	id := item.CardID
	exists := id != ""
	if id == "" {
		canonical, _, aliasErr := resolveNamespace(tx, item.Namespace)
		if aliasErr != nil {
			return out, aliasErr
		}
		e = tx.QueryRow("SELECT id FROM cards WHERE namespace=? AND external_id=?", canonical, item.ExternalID).Scan(&id)
		if e == nil {
			exists = true
		} else if !errors.Is(e, sql.ErrNoRows) {
			return out, e
		}
	}
	changed := false
	if item.Create != nil {
		c := item.Create
		if exists && c.Prerequisites != nil {
			return out, ErrConflict
		}
		if !nextActorValid(c.NextActor) {
			return out, ErrInvalid
		}
		body, e := s.cleanInitialPost(c.InitialPost)
		if e != nil {
			return out, e
		}
		meta, _, _, e := normalizePostMetadata(p, false, "", PostMetadata{Kind: c.InitialKind, OwnerAttention: c.InitialOwnerAttention, Labels: c.InitialPostLabels})
		if e != nil {
			return out, e
		}
		card, e = s.putTx(tx, p, Put{Prerequisites: c.Prerequisites, Title: c.Title, Status: c.Status, StatusReason: c.StatusReason, WaitingKind: c.WaitingKind, NextActor: c.NextActor, Link: c.Link, Namespace: item.Namespace, ExternalID: item.ExternalID, Tags: c.Tags, Labels: c.Labels, DeferUntil: c.DeferUntil}, body, nil, meta, nil, true, true)
		if e != nil {
			return out, e
		}
		id = card.ID
		changed = !exists
		if changed {
			var postID int64
			if e = tx.QueryRow("SELECT id FROM posts WHERE card_id=? ORDER BY id LIMIT 1", id).Scan(&postID); e != nil {
				return out, e
			}
			out.Posts = append(out.Posts, BatchPostReceipt{ID: postID, Labels: meta.Labels, OwnerAttention: meta.OwnerAttention})
		}
	} else {
		if !exists {
			return out, ErrNotFound
		}
		card, e = getCard(tx, p, id)
		if e != nil {
			return out, e
		}
	}
	var metadataRevision int64
	if item.Update != nil {
		u := item.Update
		before := card.Revision
		card, e = s.updateTx(tx, p, Update{Prerequisites: u.Prerequisites, ID: id, ExpectedRevision: &u.ExpectedRevision, NextActor: u.NextActor, StatusReason: u.StatusReason, WaitingKind: u.WaitingKind, Title: u.Title, Status: u.Status, Link: u.Link, Tags: u.Tags, Labels: u.Labels, DeferUntil: u.DeferUntil}, true)
		if e != nil {
			return out, e
		}
		changed = changed || card.Revision != before
		if (u.Tags != nil || u.Labels != nil) && card.Revision != before && len(item.Posts) == 1 {
			metadataRevision = before + 1
		}
	}
	for i, v := range item.Posts {
		// A per-item receipt guards the entire mutation. Derive stable child
		// event IDs only for summary validation; the batch receipt is
		// authoritative, avoiding separate nested receipt collisions;
		// never generate a new event identity on retry.
		eventID := "batch-post:" + hash(fmt.Sprintf("%s\x00%s\x00%d", p.ID, item.EventID, i))
		post, e := s.appendEventMetadataFilesTx(tx, p, id, v.Body, v.AgentNote, nil, nil, eventID, nil, DefaultAttachmentLimits(), PostMetadata{Kind: v.Kind, OwnerAttention: v.OwnerAttention, Labels: v.Labels, Done: v.Done, NextActor: v.NextActor, ExpectedRevision: v.ExpectedRevision, SourceRefs: v.SourceRefs, ResolutionEvidence: v.ResolutionEvidence, Acknowledgement: AppendAcknowledgement{AcknowledgePriorPosts: v.AcknowledgePriorPosts, ReadThroughPost: v.ReadThroughPost}}, false)
		if e != nil {
			return out, e
		}
		if metadataRevision > 0 {
			if e = linkCardMetadataPost(tx, id, metadataRevision, post.ID); e != nil {
				return out, e
			}
		}
		out.Posts = append(out.Posts, BatchPostReceipt{ID: post.ID, Labels: post.Labels, OwnerAttention: post.OwnerAttention})
		changed = true
	}
	card, e = getCard(tx, p, id)
	if e != nil {
		return out, e
	}
	out.EventID = item.EventID
	out.CardID = id
	out.Revision = card.Revision
	out.Status = "unchanged"
	if changed {
		out.Status = "applied"
	}
	response, e := json.Marshal(out)
	if e != nil {
		return CardBatchResult{}, e
	}
	if e = queries.InsertCardBatchReceipt(ctx, sqlc.InsertCardBatchReceiptParams{Actor: p.ID, EventID: item.EventID, CardID: id, Digest: digest, Response: response}); e != nil {
		return CardBatchResult{}, e
	}
	if e = tx.Commit(); e != nil {
		return CardBatchResult{}, e
	}
	return out, nil
}

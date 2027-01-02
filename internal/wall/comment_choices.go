package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	choiceUnchanged        = "unchanged"
	maxResponseChoices     = 6
	maxChoiceResponseBytes = 2000
)

var responseChoiceID = regexp.MustCompile("^[a-z0-9][a-z0-9_-]{0,63}$")
var errChoiceStale = fmt.Errorf("%w: response choice is no longer available; reload and review", ErrConflict)
var errChoiceOtherActions = fmt.Errorf("%w: other owner actions are still pending; keep those in the owner queue", ErrConflict)

// CommentChoiceThen is deliberately narrower than a general workflow action:
// no arbitrary label, status, access, schedule, external or command mutation.
// Resolve means the explicitly addressed *decision* is answered, not that work
// suggested by the answer has been carried out.
type CommentChoiceThen struct {
	Resolve bool   `json:"resolve"`
	Route   string `json:"route" jsonschema:"unchanged, owner or assigned_agent; never closes the card"`
}

type CommentChoiceDefinition struct {
	ID       string            `json:"id" jsonschema:"Stable lowercase ASCII choice ID (1-64 bytes, letters/digits/underscore/hyphen)"`
	Label    string            `json:"label" jsonschema:"Concise human button label (max 80 UTF-8 bytes)"`
	Response string            `json:"response" jsonschema:"Actual owner comment proposed on click (max 2000 UTF-8 bytes)"`
	Then     CommentChoiceThen `json:"then"`
}

// Projection of immutable defaults. Internal browser snapshot guards are not
// supplied by MCP authors and cannot be used to execute through MCP.
type CommentChoice struct {
	CommentChoiceDefinition
	State                      string `json:"state,omitempty"`
	CanExecute                 bool   `json:"-"`
	Revision, LatestPublicPost int64  `json:"-"`
}

type CommentResponseEvent struct {
	EventID        string            `json:"event_id"`
	SourcePostID   int64             `json:"source_post_id"`
	ResponsePostID int64             `json:"response_post_id"`
	ChoiceID       string            `json:"choice_id"`
	Label          string            `json:"label"`
	Response       string            `json:"response"`
	Then           CommentChoiceThen `json:"then"`
	Edited         bool              `json:"edited"`
	Revision       int64             `json:"revision"`
	CreatedMS      int64             `json:"created_ms"`
}

func choiceRouteValid(v string) bool {
	return v == choiceUnchanged || v == NextOwner || v == NextAssignedAgent
}
func (t CommentChoiceThen) Description() string {
	result := "Leave this decision open"
	if t.Resolve {
		result = "Mark this decision answered"
	}
	switch t.Route {
	case NextOwner:
		return result + "; keep in owner queue"
	case NextAssignedAgent:
		return result + "; send to assigned agent"
	default:
		return result + "; leave routing unchanged"
	}
}

func normalizeChoiceText(body string) (string, error) {
	body = strings.TrimSpace(body)
	if body == "" || len(body) > maxChoiceResponseBytes || !utf8.ValidString(body) || strings.ContainsRune(body, 0) {
		return "", ErrInvalid
	}
	return body, nil
}

func normalizeCommentChoices(v []CommentChoiceDefinition) ([]CommentChoiceDefinition, error) {
	if len(v) == 0 {
		return nil, nil
	}
	if len(v) > maxResponseChoices {
		return nil, ErrInvalid
	}
	out := make([]CommentChoiceDefinition, len(v))
	seen := map[string]bool{}
	for i, d := range v {
		d.Label = strings.TrimSpace(d.Label)
		if !responseChoiceID.MatchString(d.ID) || seen[d.ID] || d.Label == "" || len(d.Label) > 80 || !utf8.ValidString(d.Label) || strings.IndexFunc(d.Label, unicode.IsControl) >= 0 || !choiceRouteValid(d.Then.Route) {
			return nil, ErrInvalid
		}
		var e error
		if d.Response, e = normalizeChoiceText(d.Response); e != nil {
			return nil, e
		}
		seen[d.ID] = true
		out[i] = d
	}
	return out, nil
}

func putCommentChoices(tx *sql.Tx, postID int64, defs []CommentChoiceDefinition) ([]CommentChoice, error) {
	var out []CommentChoice
	for i, d := range defs {
		if _, e := tx.Exec("INSERT INTO post_response_choices(post_id,choice_id,position,label,response,resolve,route) VALUES(?,?,?,?,?,?,?)", postID, d.ID, i, d.Label, d.Response, d.Then.Resolve, d.Then.Route); e != nil {
			return nil, e
		}
		out = append(out, CommentChoice{CommentChoiceDefinition: d})
	}
	return out, nil
}

// Current action eligibility is independent of the browser's last read or
// presentation state. A formerly resolved/reclassified source cannot regain
// its old decision buttons after reopen; issue a fresh explicit choice post.
func commentChoiceSourceValid(q cardQueryer, card Card, postID int64) (bool, error) {
	if card.Status != "inbox" || card.NextActor != NextOwner {
		return false, nil
	}
	assignee, eligible, e := actionAssignee(q, card.ID)
	if e != nil || !eligible {
		return false, e
	}
	var valid bool
	e = q.QueryRow(`SELECT EXISTS(SELECT 1 FROM posts p WHERE p.id=? AND p.card_id=?
        AND p.private=0 AND p.kind='action' AND p.intended_actor='owner' AND p.actor=?
        AND NOT EXISTS(SELECT 1 FROM post_done WHERE post_id=p.id)
        AND NOT EXISTS(SELECT 1 FROM post_resolution_history WHERE post_id=p.id AND done=1)
        AND NOT EXISTS(SELECT 1 FROM post_kind_edits WHERE post_id=p.id))`, postID, card.ID, assignee).Scan(&valid)
	return valid, e
}
func lastPublicPost(q cardQueryer, cardID string) (int64, error) {
	var last int64
	e := q.QueryRow("SELECT COALESCE(MAX(id),0) FROM posts WHERE card_id=? AND private=0", cardID).Scan(&last)
	return last, e
}

// Called under the Store lock after posts have been scoped/loaded. Only query
// the visible page range; the definitions and actual receipt are public on the
// source discussion, not hidden rule privileges.
func (s *Store) decorateCommentChoices(scope foldScope, posts []Post) error {
	if len(posts) == 0 {
		return nil
	}
	byID := map[int64]*Post{}
	low, high := posts[0].ID, posts[0].ID
	for i := range posts {
		byID[posts[i].ID] = &posts[i]
		low = min(low, posts[i].ID)
		high = max(high, posts[i].ID)
	}
	rows, e := s.db.Query(`SELECT c.post_id,c.choice_id,c.label,c.response,c.resolve,c.route,c.revoked_ms
        FROM post_response_choices c JOIN posts p ON p.id=c.post_id
        WHERE p.card_id=? AND p.private=0 AND p.id BETWEEN ? AND ? ORDER BY p.id,c.position`, scope.cardID, low, high)
	if e != nil {
		return e
	}
	for rows.Next() {
		var id, revoked int64
		var c CommentChoice
		if e = rows.Scan(&id, &c.ID, &c.Label, &c.Response, &c.Then.Resolve, &c.Then.Route, &revoked); e != nil {
			rows.Close()
			return e
		}
		if p := byID[id]; p != nil {
			c.State = "unavailable"
			if revoked != 0 {
				c.State = "revoked"
			}
			p.ResponseChoices = append(p.ResponseChoices, c)
			if scope.principal.Owner && revoked == 0 && !p.Done {
				p.ResponseChoicesRevocable = true
			}
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	rows, e = s.db.Query(`SELECT e.event_id,e.post_id,e.response_post_id,e.choice_id,c.label,e.response,e.resolve,e.route,e.edited,e.revision,e.created_ms
        FROM post_response_events e JOIN posts p ON p.id=e.post_id JOIN post_response_choices c ON c.post_id=e.post_id AND c.choice_id=e.choice_id
        WHERE p.card_id=? AND p.private=0 AND (p.id BETWEEN ? AND ? OR e.response_post_id BETWEEN ? AND ?)`, scope.cardID, low, high, low, high)
	if e != nil {
		return e
	}
	for rows.Next() {
		var v CommentResponseEvent
		if e = rows.Scan(&v.EventID, &v.SourcePostID, &v.ResponsePostID, &v.ChoiceID, &v.Label, &v.Response, &v.Then.Resolve, &v.Then.Route, &v.Edited, &v.Revision, &v.CreatedMS); e != nil {
			rows.Close()
			return e
		}
		if p := byID[v.SourcePostID]; p != nil {
			p.ResponseEvent = &v
			p.ResponseChoicesRevocable = false
			for i := range p.ResponseChoices {
				p.ResponseChoices[i].State = "answered"
			}
		}
		if p := byID[v.ResponsePostID]; p != nil {
			p.ResponseEvent = &v
			p.OwnerEditable = false
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	var card Card
	var last int64
	initialized := false
	for i := range posts {
		p := &posts[i]
		if len(p.ResponseChoices) == 0 || p.ResponseEvent != nil {
			continue
		}
		if !initialized {
			card, e = getCard(s.db, scope.principal, scope.cardID)
			if e != nil {
				return e
			}
			last, e = lastPublicPost(s.db, scope.cardID)
			if e != nil {
				return e
			}
			initialized = true
		}
		valid, e := commentChoiceSourceValid(s.db, card, p.ID)
		if e != nil {
			return e
		}
		for j := range p.ResponseChoices {
			c := &p.ResponseChoices[j]
			if c.State == "revoked" || !valid {
				continue
			}
			c.State = "available"
			c.CanExecute = scope.principal.Owner
			c.Revision = card.Revision
			c.LatestPublicPost = last
		}
	}
	return nil
}

type commentChoiceInvocation struct {
	Revision         int64
	LatestPublicPost int64
	Edit             bool
	Response         string
	Then             CommentChoiceThen
}

func commentResponseEventID(postID int64, choiceID string) string {
	return fmt.Sprintf("comment:%d:action:%s", postID, choiceID)
}

func (s *Store) executeCommentChoice(p Principal, cardID string, postID int64, choiceID string, in commentChoiceInvocation) (CommentResponseEvent, error) {
	var out CommentResponseEvent
	if !p.Owner || p.ID != owner.ID {
		return out, ErrScope
	}
	if postID < 1 || !responseChoiceID.MatchString(choiceID) || in.Revision < 1 || in.LatestPublicPost < postID {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	card, e := getCard(tx, p, cardID)
	if e != nil {
		return out, e
	}
	var c CommentChoiceDefinition
	c.ID = choiceID
	var revoked int64
	e = tx.QueryRow(`SELECT c.label,c.response,c.resolve,c.route,c.revoked_ms FROM post_response_choices c JOIN posts p ON p.id=c.post_id WHERE p.card_id=? AND p.id=? AND p.private=0 AND c.choice_id=?`, cardID, postID, choiceID).Scan(&c.Label, &c.Response, &c.Then.Resolve, &c.Then.Route, &revoked)
	if errors.Is(e, sql.ErrNoRows) {
		return out, ErrNotFound
	}
	if e != nil {
		return out, e
	}
	if !in.Edit {
		if in.Response != "" || in.Then.Route != "" || in.Then.Resolve {
			return out, ErrInvalid
		}
		in.Response, in.Then = c.Response, c.Then
	}
	in.Response, e = normalizeChoiceText(in.Response)
	if e != nil || !choiceRouteValid(in.Then.Route) {
		return out, ErrInvalid
	}
	eventID := commentResponseEventID(postID, choiceID)
	digest, e := mutationDigest(eventID, in)
	if e != nil {
		return out, e
	}

	// Exact response replay is a read of the committed event, not another
	// action. A different choice/edited input cannot answer this source again.
	var priorDigest string
	e = tx.QueryRow(`SELECT e.event_id,e.post_id,e.response_post_id,e.choice_id,c.label,e.response,e.resolve,e.route,e.edited,e.revision,e.created_ms,e.digest
        FROM post_response_events e JOIN post_response_choices c ON c.post_id=e.post_id AND c.choice_id=e.choice_id WHERE e.post_id=?`, postID).Scan(&out.EventID, &out.SourcePostID, &out.ResponsePostID, &out.ChoiceID, &out.Label, &out.Response, &out.Then.Resolve, &out.Then.Route, &out.Edited, &out.Revision, &out.CreatedMS, &priorDigest)
	if e == nil {
		if out.EventID != eventID || priorDigest != digest {
			return CommentResponseEvent{}, errChoiceStale
		}
		return out, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	last, e := lastPublicPost(tx, cardID)
	if e != nil {
		return out, e
	}
	valid, e := commentChoiceSourceValid(tx, card, postID)
	if e != nil {
		return out, e
	}
	if revoked != 0 || !valid || card.Revision != in.Revision || last != in.LatestPublicPost {
		return out, errChoiceStale
	}
	if in.Then.Route == NextAssignedAgent {
		n, e := pendingOwnerActions(tx, cardID)
		if e != nil {
			return out, e
		}
		if n > 1 {
			return out, errChoiceOtherActions
		}
	}

	// Use the same normal comment transaction, with explicit unchanged
	// disposition to suppress implicit replies/handoff and unread side effects.
	noAck := false
	reply, e := s.appendEventMetadataFilesTx(tx, p, cardID, in.Response, false, nil, nil, eventID, nil, DefaultAttachmentLimits(), PostMetadata{
		Kind: CommentInformation, ReplyDisposition: ReplyUnchanged, ExpectedRevision: &in.Revision,
		Acknowledgement: AppendAcknowledgement{AcknowledgePriorPosts: &noAck},
	}, false)
	if e != nil {
		return out, e
	}
	now := s.stamp()
	if in.Then.Resolve {
		changed, e := writePostResolutionOutcome(tx, p, postID, true, now, fmt.Sprintf("Owner answered this decision in comment #%d (choice %s).", reply.ID, choiceID), "completed", 0)
		if e != nil {
			return out, e
		}
		if !changed {
			return out, errChoiceStale
		}
		if e = recordChange(tx, cardID, "post_resolved", postID, "", ""); e != nil {
			return out, e
		}
	}
	if in.Then.Route != choiceUnchanged {
		before, e := getCard(tx, p, cardID)
		if e != nil {
			return out, e
		}
		if e = enrichCard(tx, p, &before); e != nil {
			return out, e
		}
		after, changed, e := s.applyWorkflowAction(tx, before, RelationAction{NextActor: in.Then.Route}, workflowStatusAuthority{Actor: p, Source: "manual", OwnerAuthorized: true})
		if e != nil {
			return out, e
		}
		if changed {
			if e = s.applyRelations(tx, p, before, after); e != nil {
				return out, e
			}
		}
	}
	current, e := getCard(tx, p, cardID)
	if e != nil {
		return out, e
	}
	out = CommentResponseEvent{EventID: eventID, SourcePostID: postID, ResponsePostID: reply.ID, ChoiceID: choiceID, Label: c.Label, Response: in.Response, Then: in.Then, Edited: in.Edit, Revision: current.Revision, CreatedMS: now}
	if _, e = tx.Exec(`INSERT INTO post_response_events(post_id,choice_id,response_post_id,event_id,digest,actor,response,edited,resolve,route,revision,created_ms)
        VALUES(?,?,?,?,?,?,?,?,?,?,?,?)`, postID, choiceID, reply.ID, eventID, digest, p.ID, in.Response, in.Edit, in.Then.Resolve, in.Then.Route, current.Revision, now); e != nil {
		return out, e
	}
	return out, tx.Commit()
}

// Any current owner, or the scoped creator of the exact comment, may revoke
// all its choices. Receipts/defaults remain visible; replacement is a new post.
func (s *Store) revokeCommentChoices(p Principal, cardID string, postID int64) error {
	if postID < 1 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = getCard(tx, p, cardID); e != nil {
		return e
	}
	if e = requireWrite(tx, p); e != nil {
		return e
	}
	var actor string
	e = tx.QueryRow(`SELECT p.actor FROM posts p WHERE p.id=? AND p.card_id=? AND p.private=0 AND EXISTS(SELECT 1 FROM post_response_choices WHERE post_id=p.id)`, postID, cardID).Scan(&actor)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if !p.Owner && actor != p.ID {
		return ErrScope
	}
	res, e := tx.Exec("UPDATE post_response_choices SET revoked_ms=? WHERE post_id=? AND revoked_ms=0 AND NOT EXISTS(SELECT 1 FROM post_response_events WHERE post_id=?)", s.stamp(), postID, postID)
	if e != nil {
		return e
	}
	n, e := res.RowsAffected()
	if e != nil {
		return e
	}
	if n != 0 {
		if e = recordChange(tx, cardID, "card_updated", postID, "", ""); e != nil {
			return e
		}
	}
	return tx.Commit()
}

func (a *App) executeResponseChoice(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	postID, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	if e != nil || postID < 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	after, e := discussionAfter(r)
	if e != nil || after >= postID {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	parse := func(k string) (int64, error) {
		values := r.PostForm[k]
		if len(values) != 1 {
			return 0, ErrInvalid
		}
		return strconv.ParseInt(values[0], 10, 64)
	}
	rev, e := parse("expected_revision")
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	last, e := parse("latest_public_post")
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if len(r.PostForm["choice_mode"]) != 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	mode := r.PostForm.Get("choice_mode")
	in := commentChoiceInvocation{Revision: rev, LatestPublicPost: last}
	switch mode {
	case "default":
		if len(r.PostForm["response"]) != 0 || len(r.PostForm["resolve"]) != 0 || len(r.PostForm["route"]) != 0 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	case "edit":
		if len(r.PostForm["response"]) != 1 || len(r.PostForm["route"]) != 1 || len(r.PostForm["resolve"]) > 1 || (r.PostForm.Get("resolve") != "" && r.PostForm.Get("resolve") != "1") {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		in.Edit = true
		in.Response = r.PostForm.Get("response")
		in.Then = CommentChoiceThen{Resolve: r.PostForm.Get("resolve") == "1", Route: r.PostForm.Get("route")}
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	result, e := a.store.executeCommentChoice(owner, id, postID, r.PathValue("choice"), in)
	if e != nil {
		if errors.Is(e, errChoiceOtherActions) {
			a.browserError(w, r, http.StatusConflict, "Other owner actions are still pending. Choose unchanged/owner routing and review them separately.")
			return
		}
		if errors.Is(e, errChoiceStale) {
			a.browserError(w, r, http.StatusConflict, "This decision or discussion has changed. Reload and review before executing another response.")
			return
		}
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, discussionPageURL(id, after, fmt.Sprintf("post-%d", result.ResponsePostID)), http.StatusSeeOther)
}
func (a *App) revokeResponseChoices(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	postID, e := strconv.ParseInt(r.PathValue("post"), 10, 64)
	if e != nil || postID < 1 {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	after, e := discussionAfter(r)
	if e != nil || after >= postID {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e = a.store.revokeCommentChoices(owner, id, postID); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed(id)
	http.Redirect(w, r, discussionPageURL(id, after, fmt.Sprintf("post-%d", postID)), http.StatusSeeOther)
}

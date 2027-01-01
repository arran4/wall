package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"strconv"
	"time"
)

// Only registered, contextual event types are accepted by the rule DSL. No
// external URL, secret or request body is ever part of a workflow action.
const eventCardActionable = "wall.card.actionable"

type outboundEvent struct {
	Seq                               int64
	ID, CardID, AgentID, Name, Reason string
	Revision, Created                 int64
}

func eligibleWakeAgent(q cardQueryer, cardID string) (string, int64, int64, error) {
	var status, next string
	var revision, updated int64
	if e := q.QueryRow("SELECT status,next_actor,revision,updated FROM cards WHERE id=?", cardID).Scan(&status, &next, &revision, &updated); e != nil {
		return "", 0, 0, e
	}
	if status != "inbox" || next != NextAssignedAgent {
		return "", revision, updated, nil
	}
	id, valid, e := actionAssignee(q, cardID)
	if !valid {
		id = ""
	}
	return id, revision, updated, e
}

// The occurrence key is shared by automatic transition and explicit rule
// emission. An event is committed in the same transaction as its cause.
func enqueueWake(tx *sql.Tx, cardID, agentID string, revision, created int64, reason, key string) (bool, error) {
	if agentID == "" {
		return false, nil
	}
	id, e := randomID(16)
	if e != nil {
		return false, e
	}
	r, e := tx.Exec(`INSERT INTO outbound_events(id,card_id,card_revision,agent_id,name,reason,occurrence_key,created)
VALUES(?,?,?,?,?,?,?,?) ON CONFLICT(card_id,agent_id,name,occurrence_key) DO NOTHING`,
		id, cardID, revision, agentID, eventCardActionable, reason, key, created)
	if e != nil {
		return false, e
	}
	n, e := r.RowsAffected()
	return n == 1, e
}

func revisionOccurrence(revision int64) string { return "revision:" + strconv.FormatInt(revision, 10) }

// Reconcile current membership on durable changes; unrelated edits do not
// generate repeated notifications. A public incoming reply can be actionable
// even if the assignee has not changed. The recipient is frozen at enqueue and
// rechecked before delivery. Current queue is authoritative.
func recordOutboundChange(tx *sql.Tx, cardID, kind string, postID int64, visibleActor string) error {
	if visibleActor != "" {
		return nil
	}
	agent, rev, updated, e := eligibleWakeAgent(tx, cardID)
	if e != nil {
		return e
	}
	var previous string
	e = tx.QueryRow("SELECT agent_id FROM agent_wake_state WHERE card_id=?", cardID).Scan(&previous)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return e
	}
	if agent != previous {
		if agent == "" {
			_, e = tx.Exec("DELETE FROM agent_wake_state WHERE card_id=?", cardID)
			return e
		}
		if _, e = tx.Exec("INSERT INTO agent_wake_state(card_id,agent_id) VALUES(?,?) ON CONFLICT(card_id) DO UPDATE SET agent_id=excluded.agent_id", cardID, agent); e != nil {
			return e
		}
		_, e = enqueueWake(tx, cardID, agent, rev, updated, "queue_transition", revisionOccurrence(rev))
		return e
	}
	if agent == "" || kind != "post_appended" || postID <= 0 {
		return nil
	}
	var actor, postKind string
	var private bool
	var created int64
	if e = tx.QueryRow("SELECT actor,kind,private,created FROM posts WHERE id=? AND card_id=?", postID, cardID).Scan(&actor, &postKind, &private, &created); e != nil {
		return e
	}
	// Progress/summary/self notes do not create an agent feedback loop.
	if private || actor == agent || (postKind != CommentAction && postKind != CommentLegacy) {
		return nil
	}
	_, e = enqueueWake(tx, cardID, agent, rev, created, "reply", fmt.Sprintf("post:%d", postID))
	return e
}

func emitContextualEvent(tx *sql.Tx, target Card, name string) (bool, error) {
	if name == "" {
		return false, nil
	}
	if name != eventCardActionable {
		return false, ErrInvalid
	}
	agent, rev, created, e := eligibleWakeAgent(tx, target.ID)
	if e != nil {
		return false, e
	}
	return enqueueWake(tx, target.ID, agent, rev, created, "rule", revisionOccurrence(rev))
}

// A retained event journal is not a second queue. Old events are not delivered
// on a new subscription; polling remains available for the current queue.
const outboundRetention = 7 * 24 * time.Hour

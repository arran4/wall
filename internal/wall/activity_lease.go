package wall

import (
	"database/sql"
	"errors"
	"time"
)

// Working is a bounded signal of recent agent activity, not proof of running
// continuously. Only the owner and current assignee see the activity details.
type CardActivity struct {
	Active      bool   `json:"active"`
	StartedMS   int64  `json:"started_ms"`
	ConfirmedMS int64  `json:"confirmed_ms"`
	ExpiresMS   int64  `json:"expires_ms"`
	EndedMS     *int64 `json:"ended_ms,omitempty"`
}
type activityRow struct {
	CardActivity
	AgentID, Generation string
	Invalidated         bool
}

func readActivity(q cardQueryer, id string) (r activityRow, found bool, e error) {
	e = q.QueryRow("SELECT agent_id,generation,started_ms,confirmed_ms,expires_ms,invalidated,ended_ms FROM card_activity_leases WHERE card_id=?", id).Scan(&r.AgentID, &r.Generation, &r.StartedMS, &r.ConfirmedMS, &r.ExpiresMS, &r.Invalidated, &r.EndedMS)
	if errors.Is(e, sql.ErrNoRows) {
		return r, false, nil
	}
	return r, e == nil, e
}
func (r activityRow) active(now int64) bool {
	return !r.Invalidated && r.EndedMS == nil && r.ExpiresMS > now
}
func enrichActivity(q cardQueryer, p Principal, c *Card, now int64) error {
	c.Activity = nil
	if c.Assignment == nil || !c.Assignment.Reachable || !p.Owner && c.Assignment.AgentID != p.ID || c.Status != "inbox" || c.NextActor != NextAssignedAgent || c.Schedule != nil {
		return nil
	}
	r, found, e := readActivity(q, c.ID)
	if e != nil || !found {
		return e
	}
	if r.Invalidated || r.AgentID != c.Assignment.AgentID {
		return nil
	}
	_, eligible, e := actionAssignee(q, c.ID)
	if e != nil || !eligible {
		return e
	}
	r.Active = r.active(now)
	c.Activity = &r.CardActivity
	return nil
}

type ActivityInput struct {
	ID               string `json:"id"`
	Operation        string `json:"operation"`
	EventID          string `json:"event_id"`
	ExpectedRevision int64  `json:"expected_revision,omitempty"`
	Generation       string `json:"generation,omitempty"`
	Minutes          int    `json:"minutes,omitempty"`
}
type ActivityReceipt struct {
	CardID     string       `json:"card_id"`
	Generation string       `json:"generation"`
	Activity   CardActivity `json:"activity"`
	Current    bool         `json:"current_generation"`
	Replayed   bool         `json:"replayed"`
}

func (s *Store) Activity(p Principal, v ActivityInput) (out ActivityReceipt, err error) {
	if p.Owner {
		return out, ErrScope
	}
	minutes := v.Minutes
	if minutes == 0 {
		minutes = 20
	}
	if v.EventID == "" || minutes < 1 || minutes > 30 {
		return out, ErrInvalid
	}
	switch v.Operation {
	case "begin":
		if v.ExpectedRevision < 1 || v.Generation != "" {
			return out, ErrInvalid
		}
	case "renew", "end":
		if !tenantKeyPattern.MatchString(v.Generation) || v.ExpectedRevision != 0 || v.Operation == "end" && v.Minutes != 0 {
			return out, ErrInvalid
		}
	default:
		return out, ErrInvalid
	}
	digest, err := mutationDigest(v.EventID, struct {
		Operation string
		Input     ActivityInput
	}{"card_activity", v})
	if err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	c, err := getCard(tx, p, v.ID)
	if err != nil {
		return out, err
	}
	if err = requireWrite(tx, p); err != nil {
		return out, err
	}
	assigned, eligible, err := actionAssignee(tx, c.ID)
	if err != nil {
		return out, err
	}
	if !eligible || assigned != p.ID {
		return out, ErrScope
	}
	if err = enrichCard(tx, p, &c); err != nil {
		return out, err
	}
	now := s.stamp()
	row, found, err := readActivity(tx, c.ID)
	if err != nil {
		return out, err
	}
	route := c.Status == "inbox" && c.NextActor == NextAssignedAgent && c.Schedule == nil
	if replay, er := lookupMutation(tx, p, c.ID, "update", v.EventID, digest, &out); replay || er != nil {
		if er != nil {
			return out, er
		}
		out.Replayed = true
		out.Current = route && found && row.AgentID == p.ID && row.Generation == out.Generation && !row.Invalidated
		if out.Current {
			row.Active = row.active(now)
			out.Activity = row.CardActivity
		} else {
			out.Activity.Active = false
		}
		return out, nil
	}
	if !route {
		return out, ErrConflict
	}
	expiry := now + int64(minutes)*time.Minute.Milliseconds()
	switch v.Operation {
	case "begin":
		if c.Revision != v.ExpectedRevision || found && row.active(now) {
			return out, ErrConflict
		}
		generation, e := randomID(16)
		if e != nil {
			return out, e
		}
		row = activityRow{AgentID: p.ID, Generation: generation, CardActivity: CardActivity{Active: true, StartedMS: now, ConfirmedMS: now, ExpiresMS: expiry}}
		_, err = tx.Exec(`INSERT INTO card_activity_leases(card_id,agent_id,generation,started_ms,confirmed_ms,expires_ms,invalidated,ended_ms) VALUES(?,?,?,?,?,?,0,NULL)
  ON CONFLICT(card_id) DO UPDATE SET agent_id=excluded.agent_id,generation=excluded.generation,started_ms=excluded.started_ms,confirmed_ms=excluded.confirmed_ms,expires_ms=excluded.expires_ms,invalidated=0,ended_ms=NULL`, c.ID, p.ID, generation, now, now, expiry)
	case "renew":
		if !found || row.AgentID != p.ID || row.Generation != v.Generation || !row.active(now) || now < row.ConfirmedMS {
			return out, ErrConflict
		}
		// Renewal cannot shorten a valid lease; the requested extension is bounded
		// from server time, not its old expiry (no accumulation).
		if expiry < row.ExpiresMS {
			expiry = row.ExpiresMS
		}
		row.ConfirmedMS = now
		row.ExpiresMS = expiry
		row.Active = true
		_, err = tx.Exec("UPDATE card_activity_leases SET confirmed_ms=?,expires_ms=? WHERE card_id=? AND generation=?", now, expiry, c.ID, row.Generation)
	case "end":
		if !found || row.AgentID != p.ID || row.Generation != v.Generation || row.Invalidated {
			return out, ErrConflict
		}
		if row.EndedMS == nil {
			row.EndedMS = &now
			_, err = tx.Exec("UPDATE card_activity_leases SET ended_ms=? WHERE card_id=? AND generation=?", now, c.ID, row.Generation)
		}
		row.Active = false
	}
	if err != nil {
		return out, err
	}
	out = ActivityReceipt{CardID: c.ID, Generation: row.Generation, Activity: row.CardActivity, Current: true}
	if err = recordMutation(tx, p, c.ID, "update", v.EventID, digest, out); err != nil {
		return ActivityReceipt{}, err
	}
	if err = recordChange(tx, c.ID, "card_updated", 0, "", ""); err != nil {
		return ActivityReceipt{}, err
	}
	return out, tx.Commit()
}

func activityPredicate(p Principal, now int64) (string, []any) {
	q := `c.status='inbox' AND c.next_actor='assigned_agent' AND EXISTS(SELECT 1 FROM card_activity_leases w JOIN card_assignments a ON a.card_id=w.card_id AND a.agent_id=w.agent_id JOIN agents g ON g.id=w.agent_id LEFT JOIN oauth_grants o ON o.id=g.id WHERE w.card_id=c.id AND w.invalidated=0 AND w.ended_ms IS NULL AND w.expires_ms>? AND g.revoked=0 AND COALESCE(o.scope=?,g.can_write) AND EXISTS(SELECT 1 FROM agent_tags t JOIN tags ct ON ct.tag=t.tag WHERE t.agent_id=a.agent_id AND t.tag=a.tag AND ct.card_id=w.card_id)`
	args := []any{now, oauthScope}
	if !p.Owner {
		q += " AND w.agent_id=?"
		args = append(args, p.ID)
	}
	return "(" + q + "))", args
}

// The browser's existing heartbeat notices actual activity changes or expiry;
// it need not re-render every page on every heartbeat.
func (s *Store) activityState() (revision, expiry int64, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	err = s.db.QueryRow("SELECT revision,COALESCE((SELECT MIN(expires_ms) FROM card_activity_leases WHERE invalidated=0 AND ended_ms IS NULL AND expires_ms>?),0) FROM card_activity_clock WHERE singleton=1", s.stamp()).Scan(&revision, &expiry)
	return
}

// The post-only CLI token may be bound to an existing generation at issuance.
// A later append must still recheck eligibility, route and that live generation.
// Failure to qualify is not a failure to append the authorized evidence.
func activityAppendEligible(q cardQueryer, p Principal, card, generation string, now int64) (bool, error) {
	if p.Owner {
		return false, nil
	}
	c, e := getCard(q, p, card)
	if e != nil {
		return false, e
	}
	if c.Status != "inbox" || c.NextActor != NextAssignedAgent {
		return false, nil
	}
	schedule, e := currentSchedule(q, card)
	if e != nil || schedule != nil {
		return false, e
	}
	assigned, eligible, e := actionAssignee(q, card)
	if e != nil || !eligible || assigned != p.ID {
		return false, e
	}
	row, found, e := readActivity(q, card)
	return found && row.AgentID == p.ID && row.Generation == generation && row.active(now) && now >= row.ConfirmedMS, e
}
func renewActivityOnAppend(tx *sql.Tx, p Principal, card, generation string, now int64) (bool, error) {
	eligible, e := activityAppendEligible(tx, p, card, generation, now)
	if e != nil || !eligible {
		return false, e
	}
	row, _, e := readActivity(tx, card)
	if e != nil {
		return false, e
	}
	expiry := now + row.ExpiresMS - row.ConfirmedMS
	_, e = tx.Exec("UPDATE card_activity_leases SET confirmed_ms=?,expires_ms=? WHERE card_id=? AND generation=?", now, expiry, card, generation)
	return e == nil, e
}

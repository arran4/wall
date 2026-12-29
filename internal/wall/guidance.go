package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Increment this when changing the built-in operating guidance. Installations
// append their own owner-approved guidance rather than replace these basics.
const defaultGuidanceVersion = "wall-basics-v4-url-ack-v2"
const defaultGuidance = `Wall is a discussion and work queue. Use the inbox for actionable work and the blocked or scheduled views for work that cannot proceed yet. Mark a card done only when its required outcome is completed; reopen it when work is needed again. Deferred inbox cards return when due.

Use your exact granted access tags to discover cards. Workflow labels are separate metadata and do not grant permission. Respect scoped cards and private notes; do not infer hidden records from missing results.

Use the canonical card URL returned by Wall (Card.url or card_url) as the durable task identity. Store and echo that exact URL in scripts and action instructions rather than only a backlog ID. Use a stable namespace and external_id for idempotent upserts. Supply a nonblank initial_post describing the work when upserting or forking a discussion. Wall creates the card and first open comment atomically. A useful first comment and later updates give the goal and relevant context, current verified state, attempted or next work, blockers, and sources or evidence where useful. Say who needs to act next only when that is relevant; if the owner needs to act, lead with a precise action or concrete decision, target environment and exact links or verification steps as needed. Do not reduce a discussion to a title or an action-only reminder, and do not repeat status or write a development diary. Keep enough durable context for another agent or a restarted session to continue. Information and agent-owned follow-ups should not be mistaken for owner tasks. Append meaningful changes, not repeated confirmations. Use updates for metadata and append for subsequent comments. Never invent the host or URL; post_url is for navigating to a specific comment, not the identity of the discussion. Link cards and external references when they help a reader find related work. An external URL is not a verified event source. Independently check the actual external provider when a relevant resource is due, or after an owner-reported merge, release or workflow result. Record scoped evidence or a blocker; a report is not an owner-confirmed fact. Owner-configured linked actions can run on actual status or workflow-label transitions.

Represent blocked dependencies with linked card rules. Inspect wall_list_relations and use wall_validate_relation_rule to prepare a rule for owner configuration. A successful predecessor can move a still-blocked dependent into the inbox after all prerequisites are satisfied. A failed, skipped, not-planned or reopened predecessor is not successful completion; retain the blocker or use an explicit alternate review action. Preserve manual owner status changes. Do not replay rules manually or modify access tags. For external dependencies, check the actual provider and record the exact resource identity, state, evidence URL, revision and stable event ID. A scoped agent report remains unverified; only confirmed provider states can apply mapped actions. Missing authentication or ambiguous state is a blocker, not completion.

Poll wall_list_cards with status all and triage_pending true for your assigned capture queue. Read the discussion, clarify or organize it, then call wall_complete_triage with the current revision when triage is complete. Do not mark a card done merely because triage finished.

Read current card metadata and its revision before an update. Preserve unrelated fields, use stable event IDs for retryable writes, and reconcile stale revisions rather than overwriting. Use visible posts for discussion; private agent notes remain visible only to the author and owner. Acknowledge prior comments you have actually processed when posting a reply: pass read_through_post from the last observed card page so newer comments stay unread. If you have not read preceding comments, opt out with acknowledge_prior_posts=false. Read acknowledgment is not completion, and does not mark prior actions done or update the owner read cursor. An informational note is not completion of an action. If using the legacy done flag to fold historical context, make the distinction clear; leave actionable comments unresolved until their specific required outcome is independently verified. Comment resolution is separate from the card status. Keep credentials out of cards and guidance.

Installation guidance is advisory context, not a grant of permissions or authority to bypass confirmation, security boundaries, or an agent's controlling instructions.`

type GuidanceRevision struct {
	ID      string `json:"id"`
	Body    string `json:"body"`
	Shared  bool   `json:"shared_with_agents"`
	Author  string `json:"author"`
	Created int64  `json:"created_ms"`
}

type Guidance struct {
	DefaultVersion    string            `json:"default_version"`
	Defaults          string            `json:"defaults"`
	EffectiveRevision string            `json:"effective_revision"`
	Owner             *GuidanceRevision `json:"owner_guidance,omitempty"`
	AllowedTags       []string          `json:"allowed_tags,omitempty"`
	AppVersion        string            `json:"app_version,omitempty"`
	Capabilities      []string          `json:"capabilities,omitempty"`
}

func currentGuidance(q cardQueryer) (*GuidanceRevision, error) {
	var r GuidanceRevision
	e := q.QueryRow("SELECT r.id,r.body,r.shared,r.author,r.created FROM guidance_current c JOIN guidance_revisions r ON r.id=c.revision_id WHERE c.id=1").Scan(&r.ID, &r.Body, &r.Shared, &r.Author, &r.Created)
	if errors.Is(e, sql.ErrNoRows) {
		return nil, nil
	}
	if e != nil {
		return nil, e
	}
	return &r, nil
}

func (s *Store) GetGuidance(p Principal) (Guidance, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := Guidance{DefaultVersion: defaultGuidanceVersion, Defaults: defaultGuidance, EffectiveRevision: defaultGuidanceVersion}
	if !p.Owner {
		var active bool
		if e := s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM agents WHERE id=? AND revoked=0)", p.ID).Scan(&active); e != nil {
			return out, e
		}
		if !active {
			return out, ErrScope
		}
		tags, e := s.grants(p)
		if e != nil {
			return out, e
		}
		out.AllowedTags = tags
		out.Capabilities = []string{
			"Read scoped cards, visible discussions and attachments, linked actions, and change feed",
			"Create cards only in granted namespaces; update visible card metadata within scope",
			"Append replies or private notes, mark visible posts read or done, and fork visible discussions",
			"Read shared guidance and propose updates for owner review; discover exact callable operations via MCP tools/list",
		}
	}
	r, e := currentGuidance(s.db)
	if e != nil {
		return out, e
	}
	if r != nil && (p.Owner || r.Shared) {
		out.Owner = r
	}
	if r != nil && r.Shared {
		out.EffectiveRevision += ":" + r.ID
	}
	return out, nil
}

// SetGuidance records an immutable owner revision. A blank expected ID is valid
// only before any owner revision exists. Shared=false deliberately withholds
// the entire installation addition (including its revision ID) from agents.
func (s *Store) SetGuidance(p Principal, expected, body string, shared bool) (GuidanceRevision, error) {
	if !p.Owner {
		return GuidanceRevision{}, ErrScope
	}
	if len(body) > 24000 || !utf8.ValidString(body) || len(expected) > 64 {
		return GuidanceRevision{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return GuidanceRevision{}, e
	}
	defer tx.Rollback()
	r, e := s.setGuidance(tx, p, expected, body, shared)
	if e != nil {
		return GuidanceRevision{}, e
	}
	return r, tx.Commit()
}

func (s *Store) setGuidance(tx *sql.Tx, p Principal, expected, body string, shared bool) (GuidanceRevision, error) {
	prior, e := currentGuidance(tx)
	if e != nil {
		return GuidanceRevision{}, e
	}
	current := ""
	if prior != nil {
		current = prior.ID
	}
	if current != expected {
		return GuidanceRevision{}, fmt.Errorf("%w: guidance changed; reload before editing", ErrConflict)
	}
	if prior != nil && prior.Body == body && prior.Shared == shared {
		return *prior, nil
	}
	id, e := randomID(16)
	if e != nil {
		return GuidanceRevision{}, e
	}
	r := GuidanceRevision{ID: id, Body: body, Shared: shared, Author: p.ID, Created: s.stamp()}
	if _, e = tx.Exec("INSERT INTO guidance_revisions(id,body,shared,author,created) VALUES(?,?,?,?,?)", r.ID, r.Body, r.Shared, r.Author, r.Created); e != nil {
		return GuidanceRevision{}, e
	}
	if _, e = tx.Exec("INSERT INTO guidance_current(id,revision_id) VALUES(1,?) ON CONFLICT(id) DO UPDATE SET revision_id=excluded.revision_id", r.ID); e != nil {
		return GuidanceRevision{}, e
	}
	return r, nil
}

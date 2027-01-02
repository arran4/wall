package wall

import (
	"strings"
	"unicode"
)

// Owner-only UI projection; none of these fields are a new workflow state,
// persisted summary, notice receipt, or MCP field. Count across the complete
// discussion rather than the rendered post page, and select one actual post.
type dispositionPost struct {
	ID                                   int64
	Count, LegacyCount, UnaddressedCount int
	Kind, IntendedActor, Excerpt         string
}

type cardDisposition struct {
	Owner, Agent, Notice dispositionPost
}

func dispositionExcerpt(body string) string {
	// A bounded, plain-text first line. No interpretation of prose/labels as
	// responsibility or outcome; never render Markdown/HTML in the callout.
	for _, line := range strings.Split(body, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "```") || strings.HasPrefix(line, "~~~") {
			return ""
		}
		// Only strip a leading formatted heading/label, not literal
		// Markdown characters in a command or elsewhere in the excerpt.
		if strings.HasPrefix(line, "# ") {
			line = strings.TrimPrefix(line, "# ")
		}
		for _, delimiter := range []string{"**", "__"} {
			if strings.HasPrefix(line, delimiter) {
				if end := strings.Index(line[len(delimiter):], delimiter); end >= 0 {
					line = line[len(delimiter):len(delimiter)+end] + line[2*len(delimiter)+end:]
				}
				break
			}
		}
		line = strings.Join(strings.FieldsFunc(line, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }), " ")
		r := []rune(line)
		if len(r) > 160 {
			return string(r[:159]) + "…"
		}
		return line
	}
	return ""
}

func enrichCardDisposition(q cardQueryer, p Principal, c *Card) error {
	if !p.Owner {
		return nil
	}
	// Exact same conservative legacy/unaddressed owner-work eligibility as
	// pendingOwnerActions. Prefer a typed owner action, then an unaddressed
	// action, then a legacy comment. Neither private notes nor resolved or
	// superseded actions become the visible request.
	var ownerBody, agentBody, noticeBody string
	d := &c.Disposition
	err := q.QueryRow(`
WITH owner_work AS (
	SELECT id, kind, COALESCE(intended_actor,'') AS recipient, substr(body,1,512) AS excerpt,
		SUM(CASE WHEN kind='action' THEN 1 ELSE 0 END) OVER () AS actions,
		SUM(CASE WHEN kind='legacy' THEN 1 ELSE 0 END) OVER () AS legacy,
		SUM(CASE WHEN kind='action' AND intended_actor IS NULL THEN 1 ELSE 0 END) OVER () AS unaddressed
	FROM posts p WHERE p.card_id=? AND p.private=0
	AND NOT EXISTS(SELECT 1 FROM post_done d WHERE d.post_id=p.id)
	AND (p.kind='legacy' OR (p.kind='action' AND (p.intended_actor IS NULL OR p.intended_actor='owner')))
	ORDER BY CASE WHEN kind='action' AND intended_actor='owner' THEN 0 WHEN kind='action' THEN 1 ELSE 2 END,id LIMIT 1
), agent_work AS (
	SELECT id, substr(body,1,512) AS excerpt, count(*) OVER () AS actions
	FROM posts p WHERE p.card_id=? AND p.private=0 AND p.kind='action' AND p.intended_actor='assigned_agent'
	AND NOT EXISTS(SELECT 1 FROM post_done d WHERE d.post_id=p.id)
	ORDER BY id LIMIT 1
), notice AS (
	SELECT id, substr(body,1,512) AS excerpt, count(*) OVER () AS notices
	FROM posts p WHERE p.card_id=? AND p.private=0 AND p.actor!=?
	AND p.owner_attention=1 AND p.owner_attention_ack=0
	ORDER BY id LIMIT 1
)
SELECT COALESCE(o.id,0),COALESCE(o.actions,0),COALESCE(o.legacy,0),COALESCE(o.unaddressed,0),COALESCE(o.kind,''),COALESCE(o.recipient,''),COALESCE(o.excerpt,''),
COALESCE(a.id,0),COALESCE(a.actions,0),COALESCE(a.excerpt,''),
COALESCE(n.id,0),COALESCE(n.notices,0),COALESCE(n.excerpt,'')
FROM (SELECT 1) LEFT JOIN owner_work o ON 1=1 LEFT JOIN agent_work a ON 1=1 LEFT JOIN notice n ON 1=1
`, c.ID, c.ID, c.ID, p.ID).Scan(&d.Owner.ID, &d.Owner.Count, &d.Owner.LegacyCount, &d.Owner.UnaddressedCount, &d.Owner.Kind, &d.Owner.IntendedActor, &ownerBody,
		&d.Agent.ID, &d.Agent.Count, &agentBody, &d.Notice.ID, &d.Notice.Count, &noticeBody)
	if err != nil {
		return err
	}
	d.Owner.Excerpt = dispositionExcerpt(ownerBody)
	d.Agent.Excerpt = dispositionExcerpt(agentBody)
	d.Notice.Excerpt = dispositionExcerpt(noticeBody)
	// Keep the existing owner attention projection (and link contract).
	c.OwnerAttention = d.Notice.ID > 0
	c.OwnerAttentionPostURL = ""
	if d.Notice.ID > 0 {
		c.OwnerAttentionPostURL = postURL(c.ID, d.Notice.ID)
	}
	return nil
}

type dispositionView struct {
	Title, Tone, Detail  string
	OwnerTurn, AgentTurn bool
	Owner, Agent, Notice dispositionPost
}

// Current turn and workflow state are authoritative, even when an earlier
// owner action is still unresolved after a handoff to an agent.
func (p pageData) DispositionView() dispositionView {
	c := p.Card
	d := dispositionView{Owner: c.Disposition.Owner, Agent: c.Disposition.Agent, Notice: c.Disposition.Notice}
	switch {
	case c.Status == "done":
		d.Title, d.Tone = "Completed — no action required", "complete"
		if c.OwnerAttention {
			d.Title = "Completed report — no action required"
		}
		// Unclassified historical comments on a closed card are not tasks.
		d.Owner, d.Agent = dispositionPost{}, dispositionPost{}
	case terminalStatus(c.Status):
		d.Title, d.Tone = displayCardStatus(c.Status)+" — no current action", "waiting"
		d.Owner, d.Agent = dispositionPost{}, dispositionPost{}
	case c.Status != "inbox":
		d.Title, d.Tone = "Waiting — "+displayCardStatus(c.Status), "waiting"
		d.Detail = "No current owner turn."
	case c.ClaimPending:
		d.Title, d.Tone, d.Detail = "Waiting for agent claim", "waiting", "No action required from you."
	case c.NextActor == NextOwner:
		d.Title, d.Tone, d.OwnerTurn = "Action required — your turn", "action", true
		if d.Owner.ID == 0 {
			d.Detail = "Owner turn; no open action comment. Review the discussion."
		} else if d.Owner.Kind == CommentLegacy {
			d.Detail = "Owner turn; review this unclassified comment."
		} else if d.Owner.IntendedActor == "" {
			d.Detail = "Owner turn; the open action has no explicit recipient."
		}
	case c.NextActor == NextAssignedAgent && c.Assignment != nil && c.Assignment.Reachable:
		d.Title, d.Tone, d.Detail, d.AgentTurn = "Update — agent continuing", "update", "Next: "+c.Assignment.AgentName+" · No action required from you now.", true
	case c.NextActor == NextAssignedAgent:
		d.Title, d.Tone, d.Detail = "Waiting — assigned agent unavailable", "waiting", "No current owner turn."
	default:
		d.Title, d.Tone, d.Detail = "Update — no action currently routed", "update", "No current owner turn."
	}
	return d
}

func (p pageData) DispositionPostURL(id int64) string {
	raw := postURL(p.Card.ID, id)
	if p.QueueView() {
		return originURL(raw, p.queueContext().forCard(p.Card).token())
	}
	return p.OriginURL(raw)
}

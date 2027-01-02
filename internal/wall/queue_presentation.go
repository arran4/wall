package wall

import (
	"net/url"
	"slices"
	"strings"
)

type queueCount struct{ New, Unread int }

// New is the unseen subset of unread: no explicit read/triage record and
// no comment authored by this principal. A later unread reply to a card that
// the viewer read or participated in is unread, but not a new card.
func (s *Store) queueCount(p Principal, search string) (queueCount, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.queueCountLocked(p, search)
}
func (s *Store) queueCountLocked(p Principal, search string) (queueCount, error) {
	var result queueCount
	predicate, args, _, e := compileCardSearchOrder(p, search, s.stamp())
	if e != nil {
		return result, e
	}
	visible, scopeArgs := scope(p)
	if predicate != "" {
		visible += " AND " + predicate
		scopeArgs = append(scopeArgs, args...)
	}
	unread, unreadArgs := cardUnreadPredicate(p)
	fresh, freshArgs := cardFreshPredicate(p)
	// Authorization and the complete formula are applied before aggregation;
	// unlike List these queries have no limit, offset or sort window.
	q := "SELECT COALESCE(SUM(CASE WHEN fresh AND unread THEN 1 ELSE 0 END),0),COALESCE(SUM(CASE WHEN unread THEN 1 ELSE 0 END),0) FROM (SELECT " + fresh + " AS fresh," + unread + " AS unread FROM cards c WHERE " + visible + ")"
	all := append(freshArgs, unreadArgs...)
	all = append(all, scopeArgs...)
	e = s.db.QueryRow(q, all...).Scan(&result.New, &result.Unread)
	return result, e
}

// Button counts use precisely the query the button opens, including the
// collection's implicit exact label, rather than the currently loaded page.
func (s *Store) countQueueButtons(p Principal, buttons []queueButton, collection string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	memberships := map[string]string{}
	for i := range buttons {
		u, e := url.ParseRequestURI(buttons[i].URL)
		if e != nil || !queueReturnPath(u) {
			return ErrInvalid
		}
		q := u.Query().Get("q")
		completedReports := completedReportsQuery(q)
		if id, ok := groupPathID(u); ok {
			membership, ok := memberships[id]
			if !ok {
				graph, err := loadGroupGraph(s.db, p)
				if err != nil {
					return err
				}
				membership, err = graph.effective(id)
				if err != nil {
					return err
				}
				memberships[id] = membership
			}
			q, e = groupMembershipSearch(membership, q)
			if e != nil {
				return e
			}
		} else if collection != "" {
			q, e = addCardSearchTerm(q, "label", collection, false)
			if e != nil {
				return e
			}
		}
		if completedReports {
			// Acknowledged read state and directed notice state are distinct:
			// count every matching card, not just New/Unread.
			count, e := s.queueMatchCountLocked(p, q)
			if e != nil {
				return e
			}
			buttons[i].ReportCount = &count
			continue
		}
		counts, e := s.queueCountLocked(p, q)
		if e != nil {
			return e
		}
		buttons[i].Count = &counts
	}
	return nil
}

func (s *Store) queueMatchCountLocked(p Principal, search string) (int, error) {
	predicate, args, _, e := compileCardSearchOrder(p, search, s.stamp())
	if e != nil {
		return 0, e
	}
	visible, scopeArgs := scope(p)
	if predicate != "" {
		visible += " AND " + predicate
		scopeArgs = append(scopeArgs, args...)
	}
	var count int
	e = s.db.QueryRow("SELECT count(*) FROM cards c WHERE "+visible, scopeArgs...).Scan(&count)
	return count, e
}

type queueBlocker struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Status   string `json:"status"`
	Resource bool   `json:"resource,omitempty"`
}

// Only the canonical prerequisite projection and enabled incoming actions
// that would actually release a blocked card can explain a dependency. Do not
// infer a blocker from arbitrary tags, Hold, or assignment/next actor alone.
func queueBlockersFrom(c Card, groups []PrerequisiteGroup, rules []RelationView) []queueBlocker {
	if c.Status != "blocked" {
		return nil
	}
	out := []queueBlocker{}
	add := func(id, title, status string) {
		if !slices.ContainsFunc(out, func(v queueBlocker) bool { return v.ID == id }) {
			out = append(out, queueBlocker{ID: id, Title: title, Status: status})
		}
	}
	for _, g := range groups {
		if g.TargetID != c.ID || g.Released || g.Overridden {
			continue
		}
		for _, m := range g.Members {
			if m.Enabled && !m.Satisfied {
				add(m.SourceID, m.Title, m.Status)
			}
		}
	}
	for _, r := range rules {
		if r.TargetID != c.ID || r.Grouped || r.GroupID != "" || !r.Enabled || r.SourceMatches || !r.TargetMatches || r.Action.Status == "" || r.Action.Status == "blocked" || r.Action.Status == "hold" || r.Action.Status == "scheduled" || terminalStatus(r.Action.Status) {
			continue
		}
		add(r.SourceID, r.SourceTitle, r.SourceStatus)
	}
	return out
}

func (s *Store) queueBlockers(p Principal, cards []Card) (map[string][]queueBlocker, error) {
	out := map[string][]queueBlocker{}
	for _, c := range cards {
		if c.Status != "blocked" {
			continue
		}
		s.mu.Lock()
		evidence, e := s.waitingEvidence(s.db, c, c, workflowStatusAuthority{Actor: p}, false)
		s.mu.Unlock()
		if e != nil {
			return nil, e
		}
		out[c.ID] = evidence
	}
	return out, nil
}
func (p pageData) BlockerURL(id string) string {
	raw := "/cards/" + id
	if p.QueueView() {
		return originURL(raw, p.queueContext().forCard(p.Card).token())
	}
	return p.OriginURL(raw)
}

// Return links represent the current tab's validated explicit queue context.
// A direct queue URL is still evaluated normally; only these links remember.
func (p pageData) QueueReturnURL() string {
	if p.QueueView() {
		if p.FilterError != "" {
			return ""
		}
		return p.queueContext().BackURL()
	}
	if o, e := parseQueueOrigin(p.OriginToken); e == nil {
		return o.BackURL()
	}
	if o, e := parseQueueContext(p.ComposeContext, true); e == nil {
		return o.BackURL()
	}
	return ""
}
func (p pageData) QueueHomeURL() string {
	if u := p.QueueReturnURL(); u != "" {
		return u
	}
	return "/"
}
func (p pageData) BlockerReason() string { return strings.TrimSpace(p.Card.StatusReason) }

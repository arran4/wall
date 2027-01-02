package wall

import (
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// Origin context is entirely per-navigation, not a mutable browser or server
// cursor. It is a read-only hint; every candidate is rechecked in current scope.
type queueOrigin struct {
	Search string `json:"q"`
	Name   string `json:"n"`
	Path   string `json:"p"`
	ID     string `json:"i"`
	Key    string `json:"k"`
	Opened int64  `json:"t,omitempty"`
	Start  bool   `json:"s,omitempty"` // explicitly reset before first matching card
}

func (o queueOrigin) BackURL() string { return o.Path + "?" + (url.Values{"q": {o.Search}}).Encode() }
func (o queueOrigin) token() string {
	b, _ := json.Marshal(o)
	return base64.RawURLEncoding.EncodeToString(b)
}
func parseQueueOrigin(raw string) (queueOrigin, error) { return parseQueueContext(raw, false) }
func parseQueueContext(raw string, allowEmpty bool) (queueOrigin, error) {
	var o queueOrigin
	if len(raw) > 24000 {
		return o, ErrInvalid
	}
	b, e := base64.RawURLEncoding.DecodeString(raw)
	if e != nil {
		return o, ErrInvalid
	}
	if e = json.Unmarshal(b, &o); e != nil {
		return o, ErrInvalid
	}
	if len(o.Search) > maxCardSearch || len(o.Name) > 200 || o.Name == "" || len(o.Key) > 200 || o.Opened < 0 || (!(allowEmpty && o.ID == "" && o.Key == "") && !cardFragmentPath.MatchString("/cards/"+o.ID)) {
		return o, ErrInvalid
	}
	back, e := url.ParseRequestURI(o.Path)
	if e != nil || back.IsAbs() || back.Host != "" || !queueReturnPath(back) || back.Fragment != "" {
		return o, ErrInvalid
	}
	if back.RawQuery != "" {
		return o, ErrInvalid
	}
	effective, err := o.effectiveSearch()
	if err != nil {
		return o, err
	}
	if _, _, order, err := compileCardSearchOrder(owner, effective, 0); err != nil {
		return o, err
	} else if !(allowEmpty && o.ID == "") && order.field != "status" && order.field != "title" {
		if _, e = strconv.ParseInt(o.Key, 10, 64); e != nil {
			return o, ErrInvalid
		}
	}
	if e != nil {
		return o, e
	}
	return o, nil
}
func (o queueOrigin) effectiveSearch() (string, error) {
	u, e := url.ParseRequestURI(o.Path)
	if e != nil || !queueReturnPath(u) {
		return "", ErrInvalid
	}
	if label, ok := collectionPathLabel(u); ok {
		return addCardSearchTerm(o.Search, "label", label, false)
	}
	return o.Search, nil
}
func (o queueOrigin) groupID() string {
	u, e := url.ParseRequestURI(o.Path)
	if e != nil {
		return ""
	}
	id, _ := groupPathID(u)
	return id
}
func (o queueOrigin) collection() *LabelCollection {
	u, e := url.ParseRequestURI(o.Path)
	if e != nil {
		return nil
	}
	if label, ok := collectionPathLabel(u); ok {
		return &LabelCollection{Label: label, URL: collectionURL(label)}
	}
	return nil
}
func (s cardSort) position(c Card) string {
	switch s.field {
	case "created":
		return strconv.FormatInt(c.Created, 10)
	case "title":
		return c.Title
	case "status":
		return c.Status
	case "deferred":
		return strconv.FormatInt(c.DeferUntil, 10)
	default:
		return strconv.FormatInt(c.Updated, 10)
	}
}

func (o queueOrigin) forCard(c Card) queueOrigin {
	effective, _ := o.effectiveSearch()
	_, _, sort, _ := compileCardSearchOrder(owner, effective, 0)
	o.ID = c.ID
	o.Key = sort.position(c)
	o.Start = false
	return o
}
func originURL(raw, token string) string {
	if token == "" {
		return raw
	}
	u, e := url.Parse(raw)
	if e != nil || u.IsAbs() || u.Host != "" || u.User != nil || !loginCardPath.MatchString(u.Path) {
		return raw
	}
	q := u.Query()
	q.Set("origin", token)
	u.RawQuery = q.Encode()
	return u.String()
}

// Legacy URLs are accepted only as validated read-only navigation hints.
// Templates expose the context in a data attribute and the anchor itself is clean.
func cardOriginLink(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.IsAbs() || u.Host != "" || u.User != nil || !loginCardPath.MatchString(u.Path) {
		return raw
	}
	q := u.Query()
	q.Del("origin")
	u.RawQuery = q.Encode()
	u.ForceQuery = false
	return u.String()
}
func cardOriginLinkToken(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.IsAbs() || u.Host != "" || u.User != nil || !loginCardPath.MatchString(u.Path) {
		return ""
	}
	token := u.Query().Get("origin")
	if _, e = parseQueueOrigin(token); e != nil {
		return ""
	}
	return token
}
func cardOriginRequestToken(r *http.Request) string {
	if r.Header.Get("X-Wall-Fragment") == "1" {
		if token := r.Header.Get("X-Wall-Origin"); token != "" {
			if _, e := parseQueueContext(token, true); e == nil {
				return token
			}
			return ""
		}
	}
	return r.URL.Query().Get("origin")
}
func originCardURL(c Card, o queueOrigin) string { return originURL(c.URL, o.forCard(c).token()) }

func (s *Store) adjacentQueueCard(p Principal, o queueOrigin, previous bool) (Card, error) {
	return s.queueNavigationCard(p, o, previous, false)
}

// A live extreme intentionally ignores the captured cursor. Include the
// current card: if it is still the first/last match, remain on it rather
// than ping-pong between two cards that have not left the search.
func (s *Store) extremeQueueCard(p Principal, o queueOrigin, last bool) (Card, error) {
	return s.queueNavigationCard(p, o, last, true)
}

func (s *Store) queueNavigationCard(p Principal, o queueOrigin, previous, extreme bool) (Card, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var zero Card
	effective, e := s.originSearch(p, o)
	if e != nil {
		return zero, e
	}
	if !extreme && o.Start && previous {
		return zero, nil
	}
	predicate, args, sort, e := compileCardSearchOrder(p, effective, s.stamp())
	if e != nil {
		return zero, e
	}
	scopeQuery, scopeArgs := scope(p)
	where := []string{scopeQuery}
	all := append([]any{}, scopeArgs...)
	if predicate != "" {
		where = append(where, predicate)
		all = append(all, args...)
	}
	column, direction := sort.columnDirection()
	if previous {
		if direction == "asc" {
			direction = "desc"
		} else {
			direction = "asc"
		}
	}
	comparison := ">"
	if direction == "desc" {
		comparison = "<"
	}
	tieDirection := strings.ToUpper(direction)
	if !extreme {
		where = append(where, "c.id<>?")
		all = append(all, o.ID)
	}
	if !extreme && !o.Start {
		var key any = o.Key
		if sort.field != "status" && sort.field != "title" {
			key, e = strconv.ParseInt(o.Key, 10, 64)
			if e != nil {
				return zero, ErrInvalid
			}
		}
		where = append(where, "("+column+" "+comparison+" ? OR ("+column+" = ? AND c.id "+comparison+" ?))")
		all = append(all, key, key, o.ID)
	}
	c, e := scanCard(s.db.QueryRow("SELECT "+cols+" FROM cards c WHERE "+strings.Join(where, " AND ")+" ORDER BY "+column+" "+strings.ToUpper(direction)+",c.id "+tieDirection+" LIMIT 1", all...))
	if errors.Is(e, sql.ErrNoRows) {
		return zero, nil
	}
	if e != nil {
		return zero, e
	}
	if e = s.enrich(p, &c); e != nil {
		return zero, e
	}
	return c, nil
}
func queueTitle(buttons []queueButton, search string) string {
	for _, button := range buttons {
		if button.Current {
			return button.Name
		}
	}
	if search == "" {
		return "Queue"
	}
	return "Search"
}
func defaultOrigin() queueOrigin {
	q, _ := queueViewSearch("inbox", "")
	return queueOrigin{Search: q, Name: "Search", Path: "/"}
}

// The default query is a queue, but its displayed name belongs to the
// owner's configurable quick searches, not to the lifecycle state.
func (a *App) configuredDefaultOrigin() queueOrigin {
	o := defaultOrigin()
	if shortcuts, err := a.store.queueShortcuts(owner); err == nil {
		o.Name = queueTitle(ownerQueueButtons(shortcuts, "all", o.Search, "", ""), o.Search)
	}
	return o
}
func (p pageData) ComposeToken() string {
	if p.ComposeContext != "" {
		return p.ComposeContext
	}
	if o, e := parseQueueOrigin(p.OriginToken); e == nil {
		return o.token()
	}
	if p.QueueView() {
		return p.queueContext().token()
	}
	return defaultOrigin().token()
}
func (p pageData) NewDiscussionURL() string {
	return "/new?" + (url.Values{"context": {p.ComposeToken()}}).Encode()
}
func (p pageData) queueContext() queueOrigin {
	name := queueTitle(append(append([]queueButton{}, p.QueueButtons...), p.AgentQueues...), p.Search)
	if p.Collection != nil {
		name = p.Collection.Label + " · " + name
	} else if p.Group != nil {
		name = p.Group.Name + " · " + name
	}
	return queueOrigin{Search: p.Search, Name: name, Path: p.QueuePath()}
}
func (p pageData) QueueCardURL(c Card) string { return originCardURL(c, p.queueContext()) }
func (p pageData) QueueNoticeURL(c Card) string {
	return originURL(c.OwnerAttentionPostURL, p.queueContext().forCard(c).token())
}
func (p pageData) OriginURL(raw string) string { return originURL(raw, p.OriginToken) }
func (a *App) cardOrigin(r *http.Request, c Card) (queueOrigin, Card, Card, error) {
	o, e := parseQueueContext(cardOriginRequestToken(r), true)
	if e != nil {
		o = a.configuredDefaultOrigin()
	}
	if o.Opened == 0 {
		o.Opened = a.store.stamp()
	}
	if o.ID != c.ID || o.Key == "" {
		o = o.forCard(c)
	}
	prev, e := a.store.adjacentQueueCard(owner, o, true)
	if errors.Is(e, ErrNotFound) && o.groupID() != "" {
		o = a.configuredDefaultOrigin().forCard(c)
		o.Opened = a.store.stamp()
		prev, e = a.store.adjacentQueueCard(owner, o, true)
	}
	if e != nil {
		return o, Card{}, Card{}, e
	}
	next, e := a.store.adjacentQueueCard(owner, o, false)
	return o, prev, next, e
}

// Native card actions keep the explicit originating queue across redirects.
// No external destinations are modified, and an unvalidated context is ignored.
type originRedirectWriter struct {
	http.ResponseWriter
	token string
}

func (w originRedirectWriter) WriteHeader(status int) {
	if status == http.StatusSeeOther || status == http.StatusFound || status == http.StatusTemporaryRedirect || status == http.StatusPermanentRedirect {
		if target := w.Header().Get("Location"); target != "" {
			// Preserve an explicitly computed new origin (for example close & next).
			u, e := url.Parse(target)
			var explicit bool
			if e == nil && !u.IsAbs() && u.Host == "" {
				if o, e := parseQueueOrigin(u.Query().Get("origin")); e == nil && u.Path == "/cards/"+o.ID {
					explicit = true
				}
			}
			if !explicit {
				w.Header().Set("Location", cardOriginLink(target))
			}
		}
	}
	w.ResponseWriter.WriteHeader(status)
}

// Agent quick fills identify a currently registered write-capable agent by ID,
// not by coincidental shared tags. The canonical expression stays editable.
func (a *App) agentQueueButtons(search, path string) ([]queueButton, error) {
	agents, e := a.store.Agents()
	if e != nil {
		return nil, e
	}
	var buttons []queueButton
	current, order, err := canonicalCardSearch(search)
	for _, agent := range agents {
		name := "Agent " + agent.HumanName()
		availability := agent.HumanName()
		if agent.Revoked {
			availability += " (revoked)"
		} else if !agent.Write {
			availability += " (read only)"
		}
		add := func(query, name, label, help string, quick bool) {
			pred, sort, e := canonicalCardSearch(query)
			buttons = append(buttons, queueButton{Name: name, URL: path + "?" + url.Values{"q": {query}}.Encode(), Current: quick && err == nil && e == nil && pred == current && sort == order, Help: help, AgentID: agent.ID, AgentName: availability, MenuLabel: label})
		}
		assigned, e := addCardSearchTerm("", "assignedto", agent.ID, false)
		if e != nil {
			return nil, e
		}
		if agent.Write && !agent.Revoked {
			q, e := queueViewSearch("agent-queues", "")
			if e != nil {
				return nil, e
			}
			q, e = addCardSearchTerm(q, "assignedto", agent.ID, false)
			if e != nil {
				return nil, e
			}
			add(q, name, "Queue", "Only actionable cards routed to this active assigned agent", true)
		}
		if !agent.Revoked {
			q, e := addCardSearchTerm(assigned, "triagepending", "", false)
			if e != nil {
				return nil, e
			}
			add(q, name+" · Triage", "Triage", "Pending assignments for this exact agent (not a shared tag)", true)
		}
		add(assigned, name+" · Assigned", "All assigned work", "All cards assigned to this exact agent, including blocked and scheduled", true)
		if q, e := addCardSearchTerm(search, "assignedto", agent.ID, false); e == nil {
			add(q, name+" · Filter current", "Add assignment filter to current search", "Keep the existing query, sort and collection; add this exact assignee", false)
		}
	}
	return buttons, nil
}

type agentQueueGroup struct {
	Name    string
	Buttons []queueButton
}

func (p pageData) AgentQueueGroups() []agentQueueGroup {
	groups := []agentQueueGroup{}
	last := ""
	for _, b := range p.AgentQueues {
		if b.AgentID != last || len(groups) == 0 {
			groups = append(groups, agentQueueGroup{Name: b.AgentName})
			last = b.AgentID
		}
		groups[len(groups)-1].Buttons = append(groups[len(groups)-1].Buttons, b)
	}
	return groups
}

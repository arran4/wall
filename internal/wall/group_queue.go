package wall

import (
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

func groupPathID(u *url.URL) (string, bool) {
	if u == nil || u.RawPath != "" || !loginGroupPath.MatchString(u.Path) {
		return "", false
	}
	return strings.TrimPrefix(u.Path, "/groups/"), true
}

// Membership stays separate from the extra query. Only explicit extra sort
// overrides a group's own order.
func groupMembershipSearch(membership, extra string) (string, error) {
	base, order, e := canonicalCardSearch(membership)
	if e != nil {
		return "", e
	}
	filter, extraOrder, e := canonicalCardSearch(extra)
	if e != nil {
		return "", e
	}
	if extraOrder.field != "" {
		order = extraOrder
	}
	return withCardSort(combineSearchParts(base, filter), order), nil
}
func groupExtraSearch(membership, extra string) (string, error) {
	_, order, e := canonicalCardSearch(membership)
	if e != nil {
		return "", e
	}
	filter, extraOrder, e := canonicalCardSearch(extra)
	if e != nil {
		return "", e
	}
	if order.field == "" || extraOrder.field != "" {
		return extra, nil
	}
	return withCardSort(combineSearchParts(filter), order), nil
}
func groupQueueButtons(shortcuts []QueueShortcut, search, path, membership string) ([]queueButton, error) {
	normalized := make([]QueueShortcut, 0, len(shortcuts))
	for _, shortcut := range shortcuts {
		q, e := effectiveShortcut(shortcut)
		if e != nil {
			return nil, e
		}
		q, e = groupExtraSearch(membership, q)
		if e != nil {
			return nil, e
		}
		normalized = append(normalized, QueueShortcut{Name: shortcut.Name, View: "all", Search: q})
	}
	buttons := queueButtons(normalized, "all", search, "", "")
	for i := range buttons {
		buttons[i].URL = path + strings.TrimPrefix(buttons[i].URL, "/")
	}
	return buttons, nil
}

// Resolve current graph visibility and membership inside the same lock as
// the scoped list; hidden intersections cannot broaden another reader's view.
func (s *Store) groupCards(p Principal, id, extra string, offset int) (GroupView, Page, string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	graph, e := loadGroupGraph(s.db, p)
	if e != nil {
		return GroupView{}, Page{}, "", e
	}
	group, e := s.groupView(p, graph, id)
	if e != nil {
		return group, Page{}, "", e
	}
	shown, e := groupExtraSearch(group.EffectiveQuery, extra)
	if e != nil {
		return group, Page{}, "", e
	}
	combined, e := groupMembershipSearch(group.EffectiveQuery, shown)
	if e != nil {
		return group, Page{}, "", e
	}
	page, e := s.listLocked(p, Filter{Status: "all", Search: combined, Limit: 50, Offset: offset})
	return group, page, shown, e
}
func (a *App) groupQueue(w http.ResponseWriter, r *http.Request, s Session) {
	id := r.PathValue("id")
	q := r.URL.Query()
	view := q.Get("view")
	if view == "" {
		view = "all"
	}
	search, e := queueViewSearch(view, q.Get("q"))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if action := q.Get("add"); action != "" {
		if action != "include" && action != "exclude" {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		search, e = a.store.addQueryOperand(search, q.Get("field"), q.Get("value"), action == "exclude")
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		group, e := a.store.getGroup(owner, id)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		http.Redirect(w, r, group.URL()+"?"+url.Values{"q": {search}}.Encode(), http.StatusSeeOther)
		return
	}
	offset, _ := strconv.Atoi(q.Get("offset"))
	group, page, search, e := a.store.groupCards(owner, id, search, offset)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	groups, e := a.store.listGroups(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	labels, e := a.store.tagCatalog(owner, true)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	access, e := a.store.tagCatalog(owner, false)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	choices, e := a.store.assignmentChoices()
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	shortcuts, e := a.store.groupShortcuts(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	buttons, e := groupQueueButtons(shortcuts, search, group.URL(), group.EffectiveQuery)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	agents, e := a.agentQueueButtons(search, group.URL())
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	for i := range agents {
		u, e := url.ParseRequestURI(agents[i].URL)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		extra, e := groupExtraSearch(group.EffectiveQuery, u.Query().Get("q"))
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		agents[i].URL = group.URL() + "?" + url.Values{"q": {extra}}.Encode()
		if agents[i].MenuLabel != "Add assignment filter to current search" {
			pred, order, e := canonicalCardSearch(extra)
			cur, curOrder, err := canonicalCardSearch(search)
			agents[i].Current = e == nil && err == nil && pred == cur && order == curOrder
		}
	}
	if e = a.store.countQueueButtons(owner, buttons, ""); e == nil {
		e = a.store.countQueueButtons(owner, agents, "")
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	blockers, e := a.store.queueBlockers(owner, page.Cards)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, pageData{Title: group.Name, View: "group", CSRF: s.CSRF, Group: &group, Groups: groups, Search: search, Cards: page.Cards, QueueReadThrough: page.ReadThrough, QueueOffset: offset, NextOffset: page.NextOffset, LabelCatalog: labels, AccessTagCatalog: access, AssignmentChoices: choices, QueueButtons: buttons, AgentQueues: agents, QueueBlockers: blockers})
}

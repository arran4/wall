package wall

import (
	"fmt"
	"net/http"
	"strings"
)

// originSearch retains the existing scoped group graph and collection constraint.
// Caller owns Store.mu while resolving membership and selecting candidates.
func (s *Store) originSearch(p Principal, o queueOrigin) (string, error) {
	effective, err := o.effectiveSearch()
	if err != nil {
		return "", err
	}
	if id := o.groupID(); id != "" {
		graph, err := loadGroupGraph(s.db, p)
		if err != nil {
			return "", err
		}
		membership, err := graph.effective(id)
		if err != nil {
			return "", err
		}
		return groupMembershipSearch(membership, o.Search)
	}
	return effective, nil
}
func normalizedOriginSort(order cardSort) cardSort {
	if order.field == "" {
		return cardSort{field: "updated", direction: "desc"}
	}
	return order
}
func (p pageData) OriginSortDescription() string {
	_, order, err := canonicalCardSearch(p.Search)
	if err != nil {
		return "Invalid search"
	}
	order = normalizedOriginSort(order)
	for _, option := range querySortOptions {
		if option.Value == order.field {
			return option.Name + " (" + order.direction + ")"
		}
	}
	return order.field + " (" + order.direction + ")"
}
func (p pageData) OriginStartsFirst() bool {
	o, err := parseQueueOrigin(p.OriginToken)
	return err == nil && o.Start
}

type navigationContextReceipt struct {
	Origin   string `json:"origin"`
	Query    string `json:"query"`
	Matched  bool   `json:"matched"`
	Position string `json:"position"`
}

// reviseQueueOrigin does not mutate cards, preferences, queue state or read
// receipts. A direction-only change preserves the captured cursor even after
// a card exits the results. A different predicate/field or explicit reset
// re-anchors if the current card matches; otherwise the iterator starts
// before the first eligible match.
func (s *Store) reviseQueueOrigin(p Principal, o queueOrigin, id, query, field, direction, mode string) (queueOrigin, bool, string, error) {
	if !p.Owner || o.ID != id {
		return o, false, "", ErrScope
	}
	if len(query) > maxCardSearch {
		return o, false, "", ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	card, err := s.get(p, id)
	if err != nil {
		return o, false, "", err
	}
	oldEffective, err := s.originSearch(p, o)
	if err != nil {
		return o, false, "", err
	}
	oldPredicate, oldOrder, err := canonicalCardSearch(oldEffective)
	if err != nil {
		return o, false, "", err
	}
	oldOrder = normalizedOriginSort(oldOrder)
	base, order, err := canonicalCardSearch(query)
	if err != nil {
		return o, false, "", err
	}
	switch mode {
	case "reverse":
		if query != o.Search || field != "" || direction != "" {
			return o, false, "", fmt.Errorf("%w: apply or cancel the edited query before reversing current order", ErrInvalid)
		}
		order = oldOrder
		if order.direction == "asc" {
			order.direction = "desc"
		} else {
			order.direction = "asc"
		}
		query = withCardSort(combineSearchParts(base), order)
	case "apply", "reset":
		if field == "default" {
			if direction != "" {
				return o, false, "", ErrInvalid
			}
			query = combineSearchParts(base)
		} else if field != "" {
			if !validCardSortField(field) || (direction != "asc" && direction != "desc") {
				return o, false, "", ErrInvalid
			}
			query = withCardSort(combineSearchParts(base), cardSort{field: field, direction: direction})
		} else if direction != "" {
			return o, false, "", ErrInvalid
		}
	default:
		return o, false, "", ErrInvalid
	}
	fresh := o
	fresh.Search = query
	// Materialize inherited group ordering in the visible extra query, just as
	// the normal group queue does. This never copies or weakens membership.
	if groupID := fresh.groupID(); groupID != "" {
		graph, err := loadGroupGraph(s.db, p)
		if err != nil {
			return o, false, "", err
		}
		membership, err := graph.effective(groupID)
		if err != nil {
			return o, false, "", err
		}
		fresh.Search, err = groupExtraSearch(membership, query)
		if err != nil {
			return o, false, "", err
		}
	}
	if len(fresh.Search) > maxCardSearch {
		return o, false, "", ErrInvalid
	}
	effective, err := s.originSearch(p, fresh)
	if err != nil {
		return o, false, "", err
	}
	newPredicate, newOrder, err := canonicalCardSearch(effective)
	if err != nil {
		return o, false, "", err
	}
	newOrder = normalizedOriginSort(newOrder)
	predicate, args, _, err := compileCardSearchOrder(p, effective, s.stamp())
	if err != nil {
		return o, false, "", err
	}
	scoped, scopeArgs := scope(p)
	where := []string{scoped, "c.id=?"}
	values := append(append([]any{}, scopeArgs...), id)
	if predicate != "" {
		where = append(where, predicate)
		values = append(values, args...)
	}
	var matched bool
	if err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM cards c WHERE "+strings.Join(where, " AND ")+")", values...).Scan(&matched); err != nil {
		return o, false, "", err
	}
	position := "preserved"
	if mode == "reset" || oldPredicate != newPredicate || oldOrder.field != newOrder.field {
		fresh.ID = id
		fresh.Key = newOrder.position(card)
		fresh.Opened = s.stamp()
		fresh.Start = !matched
		position = "anchored"
	}
	if fresh.Start {
		position = "start"
	}
	return fresh, matched, position, nil
}

// Reuse the current queue shortcuts and exact agent filters to describe the
// actual query instead of retaining an obsolete named filter after editing.
func (a *App) navigationContextName(o queueOrigin) (string, error) {
	var prefix string
	var buttons []queueButton
	var err error
	if groupID := o.groupID(); groupID != "" {
		group, e := a.store.getGroup(owner, groupID)
		if e != nil {
			return "", e
		}
		prefix = group.Name + " · "
		shortcuts, e := a.store.groupShortcuts(owner)
		if e != nil {
			return "", e
		}
		buttons, err = groupQueueButtons(shortcuts, o.Search, o.Path, group.EffectiveQuery)
	} else if collection := o.collection(); collection != nil {
		prefix = collection.Label + " · "
		shortcuts, e := a.store.groupShortcuts(owner)
		if e != nil {
			return "", e
		}
		buttons = queueButtons(shortcuts, "all", o.Search, "", "")
	} else {
		shortcuts, e := a.store.queueShortcuts(owner)
		if e != nil {
			return "", e
		}
		buttons = ownerQueueButtons(shortcuts, "all", o.Search, "", "")
	}
	if err != nil {
		return "", err
	}
	agents, err := a.agentQueueButtons(o.Search, o.Path)
	if err != nil {
		return "", err
	}
	return prefix + queueTitle(append(buttons, agents...), o.Search), nil
}
func (a *App) navigationContext(w http.ResponseWriter, r *http.Request, s Session) {
	for _, key := range []string{"origin", "query", "sort_field", "sort_direction", "mode"} {
		if len(r.PostForm[key]) != 1 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	old, err := parseQueueOrigin(r.PostForm.Get("origin"))
	id := r.PathValue("id")
	if err != nil || old.ID != id {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	next, matched, position, err := a.store.reviseQueueOrigin(owner, old, id, r.PostForm.Get("query"), r.PostForm.Get("sort_field"), r.PostForm.Get("sort_direction"), r.PostForm.Get("mode"))
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	next.Name, err = a.navigationContextName(next)
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	if _, err = parseQueueOrigin(next.token()); err != nil {
		a.browserFail(w, r, err)
		return
	}
	oauthJSON(w, 200, navigationContextReceipt{Origin: next.token(), Query: next.Search, Matched: matched, Position: position})
}

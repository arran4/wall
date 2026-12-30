package wall

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

var shortcutIDPattern = regexp.MustCompile(`^[a-f0-9]{32}$`)

// Legacy JSON arrays get deterministic identities without changing storage on
// read. The first individual edit persists them; the old API still reads the
// same array, and each later row edit advances only that row's revision.
func shortcutIdentities(raw []QueueShortcut, key string) ([]QueueShortcut, error) {
	rows := slices.Clone(raw)
	seen := map[string]bool{}
	for i := range rows {
		r := &rows[i]
		if r.ID == "" && r.Revision == 0 {
			encoded, _ := json.Marshal(*r)
			r.ID = hash(key + "\x00" + strconv.Itoa(i) + "\x00" + string(encoded))[:32]
			r.Revision = 1
		}
		if !shortcutIDPattern.MatchString(r.ID) || r.Revision < 1 || seen[r.ID] {
			return nil, ErrInvalid
		}
		seen[r.ID] = true
	}
	return rows, nil
}
func shortcutSnapshot(rows []QueueShortcut) string {
	raw, _ := json.Marshal(rows)
	return hash(string(raw))
}

type shortcutEdit struct {
	Operation, ID, Name, Query string
	Revision                   int64
	Position, OriginalPosition int
}

func shortcutDuplicate(rows []QueueShortcut, name, except string) bool {
	for _, r := range rows {
		if r.ID != except && strings.EqualFold(strings.TrimSpace(r.Name), strings.TrimSpace(name)) {
			return true
		}
	}
	return false
}
func (s *Store) editShortcut(p Principal, group bool, in shortcutEdit) error {
	if !p.Owner {
		return ErrScope
	}
	if !shortcutIDPattern.MatchString(in.ID) {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, e := s.shortcuts(p, group)
	if e != nil {
		return e
	}
	rows, e := shortcutIdentities(raw, shortcutKey(p, group))
	if e != nil {
		return e
	}
	idx := slices.IndexFunc(rows, func(r QueueShortcut) bool { return r.ID == in.ID })
	name := strings.TrimSpace(in.Name)
	switch in.Operation {
	case "remove-one":
		if idx < 0 {
			return nil
		} // repeated removal is harmless
		if rows[idx].Revision != in.Revision {
			return ErrConflict
		}
		rows = slices.Delete(rows, idx, idx+1)
	case "add-one":
		if in.Revision != 0 {
			return ErrInvalid
		}
		if idx >= 0 {
			if rows[idx].Name == name && rows[idx].Search == in.Query {
				return nil
			}
			return ErrConflict
		}
		if in.Position < 1 || in.Position > len(rows)+1 || shortcutDuplicate(rows, name, "") {
			return ErrInvalid
		}
		rows = slices.Insert(rows, in.Position-1, QueueShortcut{ID: in.ID, Revision: 1, Name: name, View: "all", Search: in.Query})
	case "save-one":
		if idx < 0 || rows[idx].Revision != in.Revision {
			return ErrConflict
		}
		if in.Position < 1 || in.Position > len(rows) || in.OriginalPosition < 1 {
			return ErrInvalid
		}
		old := rows[idx]
		if !strings.EqualFold(old.Name, name) && shortcutDuplicate(rows, name, in.ID) {
			return ErrInvalid
		}
		move := in.Position != in.OriginalPosition
		if move && idx+1 != in.OriginalPosition {
			return ErrConflict
		}
		next := QueueShortcut{ID: old.ID, Revision: old.Revision + 1, Name: name, View: "all", Search: in.Query}
		effective, e := effectiveShortcut(old)
		if e != nil {
			return e
		}
		if !move && name == old.Name && in.Query == effective {
			return nil
		}
		rows[idx] = next
		if move {
			rows = slices.Delete(rows, idx, idx+1)
			rows = slices.Insert(rows, in.Position-1, next)
		}
	default:
		return ErrInvalid
	}
	return s.saveShortcutsLocked(p, rows, group)
}
func (a *App) editShortcutHandler(w http.ResponseWriter, r *http.Request, s Session, group bool) {
	in := shortcutEdit{Operation: r.PostForm.Get("operation"), ID: r.PostForm.Get("id"), Name: r.PostForm.Get("name"), Query: r.PostForm.Get("query")}
	var e error
	in.Revision, e = strconv.ParseInt(r.PostForm.Get("revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if in.Operation != "remove-one" {
		in.Position, e = strconv.Atoi(r.PostForm.Get("position"))
		if e != nil {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		in.OriginalPosition, e = strconv.Atoi(r.PostForm.Get("original_position"))
		if e != nil {
			a.browserFail(w, r, ErrInvalid)
			return
		}
	}
	if group && r.PostForm.Get("group") != "" {
		u, err := url.ParseRequestURI(r.PostForm.Get("group"))
		if err != nil || u.IsAbs() || u.Host != "" || u.RawQuery != "" || u.Path == "/" || !queueReturnPath(u) {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		if id, ok := groupPathID(u); ok {
			if _, err = a.store.getGroup(owner, id); err != nil {
				a.browserFail(w, r, err)
				return
			}
		}
	}
	if e = a.store.editShortcut(owner, group, in); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	dest := r.URL.Path
	if group && r.PostForm.Get("group") != "" {
		dest += "?" + url.Values{"group": {r.PostForm.Get("group")}}.Encode()
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}

type shortcutContextChoice struct{ Name, Path string }

func (a *App) shortcutEditorPage(group bool, context string, s Session) (pageData, error) {
	raw, e := a.store.shortcuts(owner, group)
	if e != nil {
		return pageData{}, e
	}
	rows, e := shortcutIdentities(raw, shortcutKey(owner, group))
	if e != nil {
		return pageData{}, e
	}
	data := pageData{Title: "Queue filter buttons", View: "queue-settings", CSRF: s.CSRF, GroupSettings: group, ShortcutSnapshot: shortcutSnapshot(rows)}
	for i, v := range rows {
		q, e := effectiveShortcut(v)
		if e != nil {
			return pageData{}, e
		}
		data.QueueShortcuts = append(data.QueueShortcuts, queueShortcutRow{QueueShortcut: QueueShortcut{ID: v.ID, Revision: v.Revision, Name: v.Name, View: "all", Search: q}, Position: i + 1})
	}
	id, e := randomID(16)
	if e != nil {
		return pageData{}, e
	}
	data.QueueShortcuts = append(data.QueueShortcuts, queueShortcutRow{QueueShortcut: QueueShortcut{ID: id, View: "all"}, Position: len(rows) + 1, New: true})
	if !group {
		return data, nil
	}
	data.Title = "Group filter buttons"
	groups, e := a.store.listGroups(owner)
	if e != nil {
		return data, e
	}
	for _, g := range groups {
		data.ShortcutContextChoices = append(data.ShortcutContextChoices, shortcutContextChoice{g.Name, g.URL()})
	}
	labels, e := a.store.listCollections(owner, CollectionFilter{Limit: 100}, true)
	if e != nil {
		return data, e
	}
	for _, l := range labels.Collections {
		data.ShortcutContextChoices = append(data.ShortcutContextChoices, shortcutContextChoice{l.Label, l.URL})
	}
	if context != "" {
		u, e := url.ParseRequestURI(context)
		if e != nil || u.RawQuery != "" || u.IsAbs() || u.Host != "" || !queueReturnPath(u) || u.Path == "/" {
			return data, ErrInvalid
		}
		if id, ok := groupPathID(u); ok {
			if _, e = a.store.getGroup(owner, id); e != nil {
				return data, e
			}
		}
		if l, ok := collectionPathLabel(u); ok && !slices.ContainsFunc(data.ShortcutContextChoices, func(c shortcutContextChoice) bool { return c.Path == context }) {
			data.ShortcutContextChoices = append(data.ShortcutContextChoices, shortcutContextChoice{l, context})
		}
		data.ShortcutContext = context
	}
	return data, nil
}

type shortcutPreviewCard struct{ Title, Status string }
type shortcutPreview struct {
	Count int
	Cards []shortcutPreviewCard
}

func (s *Store) shortcutPreview(p Principal, group bool, context, query string) (shortcutPreview, error) {
	if !p.Owner {
		return shortcutPreview{}, ErrScope
	}
	if len(query) > maxCardSearch {
		return shortcutPreview{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if group {
		u, e := url.ParseRequestURI(context)
		if e != nil || u.RawQuery != "" || u.IsAbs() || u.Host != "" || !queueReturnPath(u) || u.Path == "/" {
			return shortcutPreview{}, ErrInvalid
		}
		if id, ok := groupPathID(u); ok {
			graph, e := loadGroupGraph(s.db, p)
			if e != nil {
				return shortcutPreview{}, e
			}
			membership, e := graph.effective(id)
			if e != nil {
				return shortcutPreview{}, e
			}
			query, e = groupMembershipSearch(membership, query)
			if e != nil {
				return shortcutPreview{}, e
			}
		} else if label, ok := collectionPathLabel(u); ok {
			query, e = addCardSearchTerm(query, "label", label, false)
			if e != nil {
				return shortcutPreview{}, e
			}
		}
	}
	pred, args, e := compileCardSearch(p, query, s.stamp())
	if e != nil {
		return shortcutPreview{}, e
	}
	scopeSQL, scopeArgs := scope(p)
	if pred != "" {
		scopeSQL += " AND " + pred
	}
	out := shortcutPreview{Cards: []shortcutPreviewCard{}}
	if e = s.db.QueryRow("SELECT count(*) FROM cards c WHERE "+scopeSQL, append(scopeArgs, args...)...).Scan(&out.Count); e != nil {
		return out, e
	}
	// List is read-only: it does not call MarkRead, nor mutate cards or grants.
	page, e := s.listLocked(p, Filter{Status: "all", Search: query, Limit: 20})
	if e != nil {
		return out, e
	}
	for _, c := range page.Cards {
		out.Cards = append(out.Cards, shortcutPreviewCard{c.Title, c.Status})
	}
	return out, nil
}
func shortcutJSON(w http.ResponseWriter, v any, e error) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	if e != nil {
		status := errorStatus(e)
		w.WriteHeader(status)
		message := browserErrorMessage(status)
		if errors.Is(e, ErrInvalid) {
			message = "Invalid formula or group selection. Check the expression and operands."
		}
		v = map[string]string{"error": message}
	}
	_ = json.NewEncoder(w).Encode(v)
}
func (a *App) previewShortcut(w http.ResponseWriter, r *http.Request, _ Session, group bool) {
	out, e := a.store.shortcutPreview(owner, group, r.PostForm.Get("group"), r.PostForm.Get("query"))
	shortcutJSON(w, out, e)
}
func composeShortcutQuery(query, op, field, value string) (string, error) {
	base, order, e := canonicalCardSearch(query)
	if e != nil {
		return "", e
	}
	if op == "order" {
		if !validCardSortField(field) || !slices.Contains([]string{"asc", "desc"}, value) {
			return "", ErrInvalid
		}
		x := "=OrderBy(" + field + "," + value + ")"
		_, order, e = canonicalCardSearch(x)
		if e != nil {
			return "", e
		}
		return withCardSort(combineSearchParts(base), order), nil
	}
	atom, e := addCardSearchTerm("", field, value, false)
	if e != nil {
		return "", e
	}
	term, _, e := canonicalCardSearch(atom)
	if e != nil {
		return "", e
	}
	switch op {
	case "and":
		return withCardSort(combineSearchParts(base, term), order), nil
	case "not":
		return withCardSort(combineSearchParts(base, "NOT("+term+")"), order), nil
	case "or":
		if base == "" {
			return withCardSort(combineSearchParts(term), order), nil
		}
		return withCardSort("=OR("+base+" "+term+")", order), nil
	default:
		return "", fmt.Errorf("%w: unknown composition", ErrInvalid)
	}
}
func (a *App) composeShortcut(w http.ResponseWriter, r *http.Request, _ Session) {
	if op := r.PostForm.Get("op"); op == "inspect" || op == "remove" || op == "negate" || op == "clear-order" {
		result, e := visualQueryOperation(r.PostForm.Get("query"), op, r.PostForm.Get("field"))
		shortcutJSON(w, result, e)
		return
	}
	field := r.PostForm.Get("field")
	value, e := a.store.queryOperand(field, r.PostForm.Get("value"))
	if e != nil {
		shortcutJSON(w, nil, e)
		return
	}
	q, e := composeShortcutQuery(r.PostForm.Get("query"), r.PostForm.Get("op"), field, value)
	shortcutJSON(w, map[string]string{"query": q}, e)
}

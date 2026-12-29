package wall

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/arran4/wall/internal/db/sqlc"
)

const maxGroups = 100
const maxGroupEdges = 256

type CardGroup struct {
	ID        string `json:"id"`
	Name      string `json:"name"`
	Kind      string `json:"kind,omitempty"`
	Query     string `json:"query"`
	NoteLabel string `json:"note_label,omitempty"`
	ShareTag  string `json:"share_tag,omitempty"`
	Revision  int64  `json:"revision"`
}

func (g CardGroup) URL() string { return "/groups/" + g.ID }

type GroupEdge struct {
	ParentID string `json:"parent_id"`
	ChildID  string `json:"child_id"`
	Mode     string `json:"mode"`
}
type GroupLink struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Mode string `json:"mode"`
	URL  string `json:"url"`
}
type GroupView struct {
	CardGroup
	EffectiveQuery string      `json:"effective_query"`
	Count          int         `json:"card_count"`
	Parents        []GroupLink `json:"parents"`
	Children       []GroupLink `json:"children"`
	Link           string      `json:"url"`
}

func (g GroupView) QueueURL() string { return "/?" + url.Values{"q": {g.EffectiveQuery}}.Encode() }

type groupGraph struct {
	groups map[string]CardGroup
	edges  []GroupEdge
}

func loadGroupGraph(q interface {
	cardQueryer
	sqlc.DBTX
}, p Principal) (groupGraph, error) {
	out := groupGraph{groups: map[string]CardGroup{}}
	visible := map[string]bool{}
	if !p.Owner {
		tags, e := grants(q, p)
		if e != nil {
			return out, e
		}
		for _, tag := range tags {
			visible[tag] = true
		}
	}
	queries := sqlc.New(q)
	rows, e := queries.ListCardGroups(context.Background())
	if e != nil {
		return out, e
	}
	for _, row := range rows {
		g := CardGroup(row)
		if !p.Owner && (g.ShareTag == "" || !visible[g.ShareTag]) {
			continue
		}
		// Actor-specific terms may not be valid in a different principal's scope.
		if _, _, e = compileCardSearch(p, g.Query, 0); e != nil {
			if !p.Owner {
				continue
			}
			return out, e
		}
		out.groups[g.ID] = g
	}
	edges, e := queries.ListCardGroupEdges(context.Background())
	if e != nil {
		return out, e
	}
	// Omitting a hidden intersection would broaden a shared group's result.
	// Hide that group instead, without exposing the private condition or
	// identity. Hidden union children can safely be omitted (a subset).
	if !p.Owner {
		for changed := true; changed; {
			changed = false
			for _, edge := range edges {
				if edge.Mode != "intersection" {
					continue
				}
				_, parent := out.groups[edge.ParentID]
				_, child := out.groups[edge.ChildID]
				if parent && !child {
					delete(out.groups, edge.ParentID)
					changed = true
				}
			}
		}
	}
	for _, row := range edges {
		edge := GroupEdge(row)
		if _, ok := out.groups[edge.ParentID]; !ok {
			continue
		}
		if _, ok := out.groups[edge.ChildID]; !ok {
			continue
		}
		out.edges = append(out.edges, edge)
	}
	return out, nil
}

// A group means (own filter OR union children...) AND intersection children.
// Child sort directives do not affect membership. Inaccessible union children are omitted from an agent projection; a
// hidden intersection condition hides the parent to avoid broadening it.
func (g groupGraph) effective(id string) (string, error) {
	visiting := map[string]bool{}
	memo := map[string]string{}
	var resolve func(string, int) (string, error)
	resolve = func(id string, depth int) (string, error) {
		if depth > 12 || visiting[id] {
			return "", ErrInvalid
		}
		if q, ok := memo[id]; ok {
			return q, nil
		}
		node, ok := g.groups[id]
		if !ok {
			return "", ErrNotFound
		}
		base, _, e := canonicalCardSearch(node.Query)
		if e != nil || base == "" {
			return "", ErrInvalid
		}
		visiting[id] = true
		defer delete(visiting, id)
		union := []string{base}
		intersect := []string{}
		seenUnion := map[string]bool{base: true}
		seenIntersect := map[string]bool{}
		for _, edge := range g.edges {
			if edge.ParentID != id {
				continue
			}
			child, e := resolve(edge.ChildID, depth+1)
			if e != nil {
				return "", e
			}
			switch edge.Mode {
			case "union":
				if !seenUnion[child] {
					union = append(union, child)
					seenUnion[child] = true
				}
			case "intersection":
				if !seenIntersect[child] {
					intersect = append(intersect, child)
					seenIntersect[child] = true
				}
			default:
				return "", ErrInvalid
			}
		}
		if len(union) > 1 {
			base = "OR(" + strings.Join(union, " ") + ")"
		}
		if len(intersect) > 0 {
			base = "AND(" + base + " " + strings.Join(intersect, " ") + ")"
		}
		if len(base) > maxCardSearch-128 {
			return "", ErrInvalid
		}
		memo[id] = base
		return base, nil
	}
	query, e := resolve(id, 0)
	if e != nil {
		return "", e
	}
	_, order, e := canonicalCardSearch(g.groups[id].Query)
	if e != nil {
		return "", e
	}
	query = "=" + query
	if order.formula() != "" {
		query += " " + order.formula()
	}
	return query, nil
}

func validateGroupGraph(g groupGraph) error {
	if len(g.groups) > maxGroups || len(g.edges) > maxGroupEdges {
		return ErrInvalid
	}
	for id := range g.groups {
		effective, e := g.effective(id)
		if e != nil {
			return e
		}
		if _, _, e = compileCardSearch(owner, effective, 0); e != nil {
			return e
		}
	}
	return nil
}

func (s *Store) saveGroup(p Principal, g CardGroup) (CardGroup, error) {
	if !p.Owner {
		return CardGroup{}, ErrScope
	}
	g.Name = strings.TrimSpace(g.Name)
	g.Kind = strings.TrimSpace(g.Kind)
	if g.Name == "" || len(g.Name) > 120 || len(g.Kind) > 80 || g.Revision < 0 ||
		g.NoteLabel != "" && !validCollectionLabel(g.NoteLabel) ||
		g.ShareTag != "" && !validCollectionLabel(g.ShareTag) {
		return CardGroup{}, ErrInvalid
	}
	query, order, e := canonicalCardSearch(g.Query)
	if e != nil || query == "" {
		return CardGroup{}, ErrInvalid
	}
	g.Query = "=" + query
	if order.formula() != "" {
		g.Query += " " + order.formula()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return CardGroup{}, e
	}
	defer tx.Rollback()
	if e = validateGroupQueryAliases(tx, g.Query); e != nil {
		return CardGroup{}, e
	}
	if g.ShareTag != "" {
		var known bool
		if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM tags WHERE tag=? UNION ALL SELECT 1 FROM agent_tags WHERE tag=?)", g.ShareTag, g.ShareTag).Scan(&known); e != nil {
			return CardGroup{}, e
		}
		if !known {
			return CardGroup{}, ErrInvalid
		}
	}
	if g.ID == "" {
		if g.Revision != 0 {
			return CardGroup{}, ErrConflict
		}
		g.ID, e = randomID(16)
		if e != nil {
			return CardGroup{}, e
		}
		g.Revision = 1
		e = s.queries.WithTx(tx).InsertCardGroup(context.Background(), sqlc.InsertCardGroupParams(g))
	} else {
		n, err := s.queries.WithTx(tx).UpdateCardGroup(context.Background(), sqlc.UpdateCardGroupParams{Name: g.Name, Kind: g.Kind, Query: g.Query, NoteLabel: g.NoteLabel, ShareTag: g.ShareTag, ID: g.ID, Revision: g.Revision})
		if err != nil {
			return CardGroup{}, err
		}
		if n != 1 {
			return CardGroup{}, ErrConflict
		}
		g.Revision++
	}
	if e != nil {
		return CardGroup{}, e
	}
	graph, e := loadGroupGraph(tx, owner)
	if e != nil {
		return CardGroup{}, e
	}
	if e = validateGroupGraph(graph); e != nil {
		return CardGroup{}, e
	}
	return g, tx.Commit()
}

// The group is optional metadata; removing it leaves card labels, cards and
// working notes untouched. Its graph edges are removed by foreign key cascade.
func (s *Store) deleteGroup(p Principal, id string, expected int64) error {
	if !p.Owner {
		return ErrScope
	}
	if expected <= 0 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	n, e := s.queries.DeleteCardGroup(context.Background(), sqlc.DeleteCardGroupParams{ID: id, Revision: expected})
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

func (s *Store) setGroupEdge(p Principal, edge GroupEdge, remove bool) error {
	if !p.Owner {
		return ErrScope
	}
	if edge.ParentID == edge.ChildID || (!remove && edge.Mode != "union" && edge.Mode != "intersection") {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	graph, e := loadGroupGraph(tx, owner)
	if e != nil {
		return e
	}
	if _, ok := graph.groups[edge.ParentID]; !ok {
		return ErrNotFound
	}
	if _, ok := graph.groups[edge.ChildID]; !ok {
		return ErrNotFound
	}
	if remove {
		e = s.queries.WithTx(tx).RemoveCardGroupEdge(context.Background(), sqlc.RemoveCardGroupEdgeParams{ParentID: edge.ParentID, ChildID: edge.ChildID})
	} else {
		e = s.queries.WithTx(tx).SetCardGroupEdge(context.Background(), sqlc.SetCardGroupEdgeParams(edge))
	}
	if e != nil {
		return e
	}
	graph, e = loadGroupGraph(tx, owner)
	if e != nil {
		return e
	}
	if e = validateGroupGraph(graph); e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Store) groupView(p Principal, graph groupGraph, id string) (GroupView, error) {
	node, ok := graph.groups[id]
	if !ok {
		return GroupView{}, ErrNotFound
	}
	formula, e := graph.effective(id)
	if e != nil {
		return GroupView{}, e
	}
	predicate, args, e := compileCardSearch(p, formula, s.stamp())
	if e != nil {
		return GroupView{}, e
	}
	scoped, scopeArgs := scope(p)
	out := GroupView{CardGroup: node, EffectiveQuery: formula, Link: node.URL(), Parents: []GroupLink{}, Children: []GroupLink{}}
	if e = s.db.QueryRow("SELECT count(*) FROM cards c WHERE ("+scoped+") AND ("+predicate+")", append(scopeArgs, args...)...).Scan(&out.Count); e != nil {
		return GroupView{}, e
	}
	if !p.Owner {
		out.ShareTag = ""
		if out.NoteLabel != "" {
			note, e := latestCollectionNote(s.db, out.NoteLabel)
			if e != nil && !errors.Is(e, sql.ErrNoRows) {
				return GroupView{}, e
			}
			if e = checkCollectionNoteScope(s.db, p, out.NoteLabel, note, false); e != nil {
				if !errors.Is(e, ErrScope) && !errors.Is(e, ErrNotFound) {
					return GroupView{}, e
				}
				out.NoteLabel = ""
			}
		}
	}
	for _, edge := range graph.edges {
		if edge.ChildID == id {
			other := graph.groups[edge.ParentID]
			out.Parents = append(out.Parents, GroupLink{other.ID, other.Name, edge.Mode, other.URL()})
		}
		if edge.ParentID == id {
			other := graph.groups[edge.ChildID]
			out.Children = append(out.Children, GroupLink{other.ID, other.Name, edge.Mode, other.URL()})
		}
	}
	return out, nil
}
func (s *Store) listGroups(p Principal) ([]GroupView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	graph, e := loadGroupGraph(s.db, p)
	if e != nil {
		return nil, e
	}
	result := []GroupView{}
	for id := range graph.groups {
		view, e := s.groupView(p, graph, id)
		if e != nil {
			return nil, e
		}
		result = append(result, view)
	}
	sort.Slice(result, func(i, j int) bool {
		if result[i].Name == result[j].Name {
			return result[i].ID < result[j].ID
		}
		return result[i].Name < result[j].Name
	})
	return result, nil
}
func (s *Store) getGroup(p Principal, id string) (GroupView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	graph, e := loadGroupGraph(s.db, p)
	if e != nil {
		return GroupView{}, e
	}
	return s.groupView(p, graph, id)
}

func (a *App) groups(w http.ResponseWriter, r *http.Request, s Session) {
	groups, e := a.store.listGroups(owner)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	search := r.URL.Query().Get("q")
	prefix := r.URL.Query().Get("prefix")
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	labels, e := a.store.listCollections(owner, CollectionFilter{Search: search, Prefix: prefix, Offset: offset}, true)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	if search != "" {
		filtered := groups[:0]
		for _, g := range groups {
			if strings.Contains(strings.ToLower(g.Name+" "+g.Kind), strings.ToLower(search)) {
				filtered = append(filtered, g)
			}
		}
		groups = filtered
	}
	a.draw(w, r, pageData{Title: "Groups", View: "groups", CSRF: s.CSRF, Groups: groups, Collections: labels.Collections, Search: search, GroupPrefix: prefix, NextOffset: labels.NextOffset})
}
func (a *App) group(w http.ResponseWriter, r *http.Request, s Session) { a.groupQueue(w, r, s) }
func (a *App) saveGroup(w http.ResponseWriter, r *http.Request, s Session) {
	rev, e := strconv.ParseInt(r.FormValue("revision"), 10, 64)
	if e != nil {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	group, e := a.store.saveGroup(owner, CardGroup{ID: r.PathValue("id"), Name: r.FormValue("name"), Kind: r.FormValue("kind"), Query: r.FormValue("query"), NoteLabel: r.FormValue("note_label"), ShareTag: r.FormValue("share_tag"), Revision: rev})
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, group.URL(), http.StatusSeeOther)
}
func (a *App) saveGroupEdge(w http.ResponseWriter, r *http.Request, s Session) {
	parent := r.PathValue("id")
	e := a.store.setGroupEdge(owner, GroupEdge{ParentID: parent, ChildID: r.FormValue("child"), Mode: r.FormValue("mode")}, r.FormValue("remove") == "1")
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, "/groups/"+parent, http.StatusSeeOther)
}
func (a *App) deleteGroup(w http.ResponseWriter, r *http.Request, s Session) {
	rev, e := strconv.ParseInt(r.FormValue("revision"), 10, 64)
	if e != nil || r.FormValue("confirm") != "1" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e = a.store.deleteGroup(owner, r.PathValue("id"), rev); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, "/groups", http.StatusSeeOther)
}
func (a *App) canonicalGroupURLs(g *GroupView) {
	g.Link = a.cfg.BaseURL + g.Link
	for i := range g.Parents {
		g.Parents[i].URL = a.cfg.BaseURL + g.Parents[i].URL
	}
	for i := range g.Children {
		g.Children[i].URL = a.cfg.BaseURL + g.Children[i].URL
	}
}

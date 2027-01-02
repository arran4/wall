package wall

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"strconv"
	"strings"

	"github.com/arran4/wall/internal/db/sqlc"
)

// resolveNamespace returns the immutable storage namespace and the current
// exact access-tag anchor. Resolving an alias never authorizes access.
func resolveNamespace(q cardQueryer, name string) (namespace, tag string, err error) {
	if name == "" {
		return "", "", nil
	}
	row, e := sqlc.New(q).GetAccessTagAlias(context.Background(), name)
	namespace, tag, err = row.Namespace, row.CurrentTag, e
	if errors.Is(err, sql.ErrNoRows) {
		return name, name, nil
	}
	return
}

func currentAccessTags(q cardQueryer, tags []string) error {
	for _, tag := range tags {
		_, current, e := resolveNamespace(q, tag)
		if e != nil {
			return e
		}
		if current != tag {
			return fmt.Errorf("%w: access tag has been renamed; refresh current tags", ErrConflict)
		}
	}
	return nil
}

type TagRenamePreview struct {
	Source, Destination, Snapshot                                                  string
	Cards, Agents, Namespaces, Assignments, Shortcuts, Notes, Groups, PendingOAuth int
	Blockers                                                                       []string
}

type tagRenamePlan struct {
	TagRenamePreview
	namespace                      string
	cardIDs, agentIDs, affectedIDs []string
	shortcuts                      map[string]string
	groups                         map[string]CardGroup
	notes                          []string
}

func strictJSON(raw string, v any) error {
	d := json.NewDecoder(strings.NewReader(raw))
	d.DisallowUnknownFields()
	if e := d.Decode(v); e != nil {
		return e
	}
	if e := d.Decode(new(any)); !errors.Is(e, io.EOF) {
		return ErrInvalid
	}
	return nil
}

// Only exact typed Tag(...) references and the legacy access-tag query field
// participate. Text(), Label(), URLs, names and arbitrary prose are untouched.
func rewriteCardTagQuery(query, source, destination string) (string, bool, bool, error) {
	changed, collision := false, false
	if query != "" && isCardQuery(query) {
		if _, _, e := compileCardSearch(owner, query, 0); e != nil {
			return query, false, false, e
		}
		out, _, order, e := parseCardExpression(query, func(p *tagQueryParser, t queryToken) (string, error) {
			k, x, e := cardAtomValue(p, t)
			if e != nil {
				return "", e
			}
			if k == "tag" {
				if x == destination && source != destination {
					collision = true
				}
				if x == source {
					x = destination
					changed = true
				}
			}
			if k == "deferred" {
				return "status(\"hold\")", nil
			}
			if k == "read" || k == "unread" || k == "new" || k == "assigned" || k == "triagepending" {
				return k + "()", nil
			}
			return k + "(" + strconv.Quote(x) + ")", nil
		}, true)
		if e != nil {
			return query, false, false, e
		}
		if changed {
			query = withCardSort(combineSearchParts(out), order)
		}
	}
	return query, changed, collision, nil
}

func rewriteShortcut(v QueueShortcut, source, destination string) (QueueShortcut, bool, bool, error) {
	query, changed, collision, e := rewriteCardTagQuery(v.Search, source, destination)
	if e != nil {
		return v, false, false, e
	}
	v.Search = query
	if v.Tags != "" {
		if _, _, e := compileTagQuery(v.Tags, false); e != nil {
			return v, false, false, e
		}
		tokens, e := tokenizeTagQuery(v.Tags)
		if e != nil {
			return v, false, false, e
		}
		tagChanged := false
		p := newSQLQueryParser(tokens, func(_ *tagQueryParser, t queryToken) (string, error) {
			x := t.text
			if x == destination && source != destination {
				collision = true
			}
			if x == source {
				x = destination
				tagChanged = true
			}
			return strconv.Quote(x), nil
		})
		p.negate = func(child string) string { return "(NOT " + child + ")" }
		out, e := p.or(0)
		if e != nil || p.i != len(tokens) {
			return v, false, false, ErrInvalid
		}
		if tagChanged {
			v.Tags = out
			changed = true
		}
	}
	if changed && v.ID != "" {
		v.Revision++
	}
	if e := validateQueueShortcuts([]QueueShortcut{v}); e != nil {
		return v, false, false, e
	}
	return v, changed, collision, nil
}

func scanStrings(q cardQueryer, query string, args ...any) ([]string, error) {
	rows, e := q.Query(query, args...)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var v string
		if e = rows.Scan(&v); e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}
func countRename(q cardQueryer, query string, args ...any) (int, error) {
	var n int
	e := q.QueryRow(query, args...).Scan(&n)
	return n, e
}

// Inventory all live access references and relevant revisions in deterministic
// order. No post bodies, token secrets, or historical receipt payloads are read.
// Rules on this schema support workflow labels/status only; their parsed
// conditions/actions must remain meaningful and are never rewritten as tags.
func renameSnapshot(q cardQueryer, source, destination string) (string, error) {
	var key []byte
	if e := q.QueryRow("SELECT secret FROM change_cursor_key WHERE id=1").Scan(&key); e != nil {
		return "", e
	}
	if len(key) != 32 {
		return "", ErrInvalid
	}
	h := hmac.New(sha256.New, key)
	enc := json.NewEncoder(h)
	_ = enc.Encode([]string{source, destination})
	queries := []string{
		"SELECT card_id,tag FROM tags ORDER BY card_id,tag",
		"SELECT agent_id,tag FROM agent_tags ORDER BY agent_id,tag",
		"SELECT id,namespace,revision FROM cards ORDER BY id",
		"SELECT id,revision,revoked,can_write FROM agents ORDER BY id",
		"SELECT id,scope FROM oauth_grants ORDER BY id",
		"SELECT card_id,agent_id,tag,pending FROM card_assignments ORDER BY card_id",
		"SELECT principal,shortcuts FROM queue_settings ORDER BY principal",
		"SELECT label,revision,share_tag FROM collection_note_revisions n WHERE revision=(SELECT max(revision) FROM collection_note_revisions WHERE principal=n.principal AND label=n.label) ORDER BY principal,label",
		"SELECT id,expires FROM oauth_requests ORDER BY id",
		"SELECT alias,namespace,current_tag FROM access_tag_aliases ORDER BY alias",
		"SELECT card_id,label FROM card_labels ORDER BY card_id,label",
		"SELECT id,condition_json,target_condition_json,action_json,enabled,group_id FROM card_relations ORDER BY id",
		"SELECT id,target_id,creator,action_json,active,released_revision,overridden_revision FROM relation_groups ORDER BY id",
		"SELECT id,query,share_tag,revision FROM card_groups ORDER BY id",
		"SELECT parent_id,child_id,mode FROM card_group_edges ORDER BY parent_id,child_id",
		"SELECT resource_id,state,condition_json,action_json FROM resource_mappings ORDER BY resource_id,state",
		"SELECT id,state,condition_json,action_json FROM timed_actions ORDER BY id",
	}
	for _, query := range queries {
		_ = enc.Encode(query)
		rows, e := q.Query(query)
		if e != nil {
			return "", e
		}
		cols, e := rows.Columns()
		if e != nil {
			rows.Close()
			return "", e
		}
		for rows.Next() {
			vals := make([]any, len(cols))
			ptrs := make([]any, len(cols))
			for i := range vals {
				ptrs[i] = &vals[i]
			}
			if e = rows.Scan(ptrs...); e != nil {
				rows.Close()
				return "", e
			}
			if e = enc.Encode(vals); e != nil {
				rows.Close()
				return "", e
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return "", e
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func validateRenameRules(q cardQueryer) error {
	// Current DSL is label/status based. Unknown fields or unsupported query
	// syntax would make classification unsafe and block the migration.
	for _, source := range []struct {
		query string
		timer bool
	}{
		{"SELECT condition_json,action_json FROM card_relations UNION ALL SELECT target_condition_json,action_json FROM card_relations", false},
		{"SELECT condition_json,action_json FROM resource_mappings", false},
		{"SELECT condition_json,action_json FROM timed_actions", true},
		{`SELECT '{}',action_json FROM relation_groups`, false},
	} {
		rows, e := q.Query(source.query)
		if e != nil {
			return e
		}
		for rows.Next() {
			var c, a string
			var condition Condition
			var action RelationAction
			if e = rows.Scan(&c, &a); e != nil {
				rows.Close()
				return e
			}
			if strictJSON(c, &condition) != nil || condition.validate() != nil {
				rows.Close()
				return ErrInvalid
			}
			if source.timer {
				// Recipients are durable agent IDs (or first_available), not
				// access tags. Strictly decode the timer's own action envelope.
				var payload timedActionPayload
				if strictJSON(a, &payload) != nil || (payload.ReturnAgent != "" &&
					(payload.Status != "inbox" || payload.NextActor != NextAssignedAgent || len(payload.ReturnAgent) > 160)) {
					rows.Close()
					return ErrInvalid
				}
				action = payload.RelationAction
			} else if strictJSON(a, &action) != nil {
				rows.Close()
				return ErrInvalid
			}
			// Legacy parked timers may have no action. These cannot reference tags.
			if action.Status != "" || action.NextActor != "" || len(action.Add)+len(action.Remove) > 0 {
				if action.validate() != nil {
					rows.Close()
					return ErrInvalid
				}
			}
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Store) planTagRename(tx *sql.Tx, source, dest string) (tagRenamePlan, error) {
	p := tagRenamePlan{TagRenamePreview: TagRenamePreview{Source: source, Destination: dest}, shortcuts: map[string]string{}, groups: map[string]CardGroup{}}
	ts, e := tagsValid([]string{source, dest})
	if e != nil || len(ts) != 2 || strings.TrimSpace(source) != source || strings.TrimSpace(dest) != dest {
		return p, ErrInvalid
	}
	var current string
	p.namespace, current, e = resolveNamespace(tx, source)
	if e != nil {
		return p, e
	}
	if current != source {
		p.Blockers = append(p.Blockers, "Source is a retired namespace alias, not a current access tag.")
	}
	p.cardIDs, e = scanStrings(tx, "SELECT card_id FROM tags WHERE tag=? ORDER BY card_id", source)
	if e != nil {
		return p, e
	}
	p.agentIDs, e = scanStrings(tx, "SELECT agent_id FROM agent_tags WHERE tag=? ORDER BY agent_id", source)
	if e != nil {
		return p, e
	}
	p.Cards, p.Agents = len(p.cardIDs), len(p.agentIDs)
	p.affectedIDs, e = scanStrings(tx, "SELECT card_id FROM tags WHERE tag=? UNION SELECT card_id FROM card_assignments WHERE tag=? ORDER BY card_id", source, source)
	if e != nil {
		return p, e
	}
	mismatch, e := countRename(tx, "SELECT count(*) FROM access_tag_aliases WHERE namespace=? AND current_tag<>?", p.namespace, source)
	if e != nil {
		return p, e
	}
	if mismatch != 0 {
		p.Blockers = append(p.Blockers, "Existing namespace aliases disagree about current access anchor.")
	}
	if p.Cards+p.Agents == 0 {
		p.Blockers = append(p.Blockers, "Source is not in the current access-tag catalogue.")
	}
	for _, task := range []struct {
		out   *int
		query string
		args  []any
	}{
		{&p.Namespaces, "SELECT count(*) FROM cards WHERE namespace=?", []any{p.namespace}},
		{&p.Assignments, "SELECT count(*) FROM card_assignments WHERE tag=?", []any{source}},
		{&p.PendingOAuth, "SELECT count(*) FROM oauth_requests WHERE expires>?", []any{s.stamp()}},
	} {
		*task.out, e = countRename(tx, task.query, task.args...)
		if e != nil {
			return p, e
		}
	}
	collision, e := countRename(tx, `SELECT EXISTS(SELECT 1 FROM tags WHERE tag=?1 UNION ALL SELECT 1 FROM agent_tags WHERE tag=?1 UNION ALL SELECT 1 FROM cards WHERE namespace=?1 UNION ALL SELECT 1 FROM access_tag_aliases WHERE alias=?1 OR namespace=?1 OR current_tag=?1 UNION ALL SELECT 1 FROM card_assignments WHERE tag=?1 UNION ALL SELECT 1 FROM card_labels WHERE label=?1 UNION ALL SELECT 1 FROM card_groups WHERE share_tag=?1 UNION ALL SELECT 1 FROM collection_note_revisions n WHERE share_tag=?1 AND revision=(SELECT max(revision) FROM collection_note_revisions WHERE principal=n.principal AND label=n.label))`, dest)
	if e != nil {
		return p, e
	}
	if collision != 0 {
		p.Blockers = append(p.Blockers, "Destination already exists in a catalogue, grant, namespace, alias or current reference; no implicit merge.")
	}
	bad, e := countRename(tx, "SELECT count(*) FROM cards c WHERE namespace=? AND NOT EXISTS(SELECT 1 FROM tags WHERE card_id=c.id AND tag=?)", p.namespace, source)
	if e != nil {
		return p, e
	}
	if bad != 0 {
		p.Blockers = append(p.Blockers, "Existing namespace has a missing access anchor.")
	}
	rows, e := tx.Query("SELECT principal,shortcuts FROM queue_settings ORDER BY principal")
	if e != nil {
		return p, e
	}
	for rows.Next() {
		var principal, raw string
		var shortcuts []QueueShortcut
		if e = rows.Scan(&principal, &raw); e != nil {
			rows.Close()
			return p, e
		}
		if strictJSON(raw, &shortcuts) != nil {
			p.Blockers = append(p.Blockers, "Unrecognized saved filter structure.")
			continue
		}
		modified := false
		for i, v := range shortcuts {
			next, changed, collides, err := rewriteShortcut(v, source, dest)
			if err != nil {
				p.Blockers = append(p.Blockers, "Cannot interpret a saved filter safely.")
				continue
			}
			if collides {
				p.Blockers = append(p.Blockers, "Destination already appears in a saved access-tag query.")
			}
			if changed {
				p.Shortcuts++
				modified = true
				shortcuts[i] = next
			}
		}
		if modified {
			encoded, err := json.Marshal(shortcuts)
			if err != nil {
				rows.Close()
				return p, err
			}
			p.shortcuts[principal] = string(encoded)
		}
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return p, e
	}
	p.notes, e = scanStrings(tx, "SELECT label FROM collection_note_revisions n WHERE principal=? AND share_tag=? AND revision=(SELECT max(revision) FROM collection_note_revisions WHERE principal=n.principal AND label=n.label) ORDER BY label", owner.ID, source)
	if e != nil {
		return p, e
	}
	p.Notes = len(p.notes)
	graph, e := loadGroupGraph(tx, owner)
	if e != nil || validateGroupGraph(graph) != nil {
		p.Blockers = append(p.Blockers, "Cannot safely classify saved group queries or edges.")
	} else {
		for id, group := range graph.groups {
			query, changed, collides, err := rewriteCardTagQuery(group.Query, source, dest)
			if err != nil {
				p.Blockers = append(p.Blockers, "Cannot safely interpret a saved group query.")
				continue
			}
			if collides {
				p.Blockers = append(p.Blockers, "Destination already appears in a saved group access-tag query.")
			}
			if group.ShareTag == source {
				group.ShareTag = dest
				changed = true
			}
			if changed {
				group.Query = query
				p.groups[id] = group
				graph.groups[id] = group
			}
		}
		if validateGroupGraph(graph) != nil {
			p.Blockers = append(p.Blockers, "Renamed groups would no longer be valid.")
		}
	}
	p.Groups = len(p.groups)
	if e = validateRenameRules(tx); e != nil {
		p.Blockers = append(p.Blockers, "Cannot safely classify existing typed rule conditions/actions.")
	}
	p.Snapshot, e = renameSnapshot(tx, source, dest)
	return p, e
}

func (s *Store) PreviewAccessTagRename(p Principal, source, dest string) (TagRenamePreview, error) {
	if !p.Owner {
		return TagRenamePreview{}, ErrScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return TagRenamePreview{}, e
	}
	defer tx.Rollback()
	plan, e := s.planTagRename(tx, source, dest)
	return plan.TagRenamePreview, e
}

func (s *Store) RenameAccessTag(p Principal, source, dest, snapshot string) error {
	if !p.Owner {
		return ErrScope
	}
	if len(snapshot) != 64 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var prior bool
	if e = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM access_tag_rename_events WHERE snapshot=? AND source=? AND destination=?)", snapshot, source, dest).Scan(&prior); e != nil {
		return e
	}
	if prior {
		return nil
	}
	plan, e := s.planTagRename(tx, source, dest)
	if e != nil {
		return e
	}
	if len(plan.Blockers) > 0 || plan.Snapshot != snapshot {
		return ErrConflict
	}
	before := map[string]map[string]bool{}
	for _, id := range plan.affectedIDs {
		before[id], e = scopedAgents(tx, id)
		if e != nil {
			return e
		}
	}
	if _, e = tx.Exec("INSERT INTO access_tag_aliases(alias,namespace,current_tag) VALUES(?,?,?) ON CONFLICT(alias) DO NOTHING", source, plan.namespace, source); e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE access_tag_aliases SET current_tag=? WHERE namespace=?", dest, plan.namespace); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO access_tag_aliases VALUES(?,?,?)", dest, plan.namespace, dest); e != nil {
		return e
	}
	for _, statement := range []string{"UPDATE tags SET tag=? WHERE tag=?", "UPDATE agent_tags SET tag=? WHERE tag=?", "UPDATE card_assignments SET tag=? WHERE tag=?"} {
		if _, e = tx.Exec(statement, dest, source); e != nil {
			return e
		}
	}
	for _, id := range plan.agentIDs {
		if _, e = tx.Exec("UPDATE agents SET revision=revision+1 WHERE id=?", id); e != nil {
			return e
		}
		if _, e = tx.Exec("INSERT INTO change_scope_epochs(agent_id,epoch) VALUES(?,1) ON CONFLICT(agent_id) DO UPDATE SET epoch=epoch+1", id); e != nil {
			return e
		}
	}
	for _, id := range plan.affectedIDs {
		after, e := scopedAgents(tx, id)
		if e != nil {
			return e
		}
		if !maps.Equal(before[id], after) {
			return ErrConflict
		}
		if _, e = tx.Exec("UPDATE cards SET revision=revision+1,updated=? WHERE id=?", s.stamp(), id); e != nil {
			return e
		}
		if contains(plan.cardIDs, id) {
			var revision int64
			if e = tx.QueryRow("SELECT revision FROM cards WHERE id=?", id).Scan(&revision); e != nil {
				return e
			}
			if e = recordCardMetadata(tx, p, id, revision, 0, s.stamp(), "access tag rename", []string{source}, []string{dest}, nil, nil); e != nil {
				return e
			}
		}
		if e = recordChange(tx, id, "card_updated", 0, "", ""); e != nil {
			return e
		}
	}
	for principal, raw := range plan.shortcuts {
		if _, e = tx.Exec("UPDATE queue_settings SET shortcuts=? WHERE principal=?", raw, principal); e != nil {
			return e
		}
	}
	for _, label := range plan.notes {
		if _, e = tx.Exec(`INSERT INTO collection_note_revisions(principal,label,revision,body,updated,author,share_tag,source_url,source_revision) SELECT principal,label,revision+1,body,?,'owner',?,source_url,source_revision FROM collection_note_revisions WHERE principal=? AND label=? ORDER BY revision DESC LIMIT 1`, s.stamp(), dest, owner.ID, label); e != nil {
			return e
		}
	}
	for id, group := range plan.groups {
		if _, e = tx.Exec("UPDATE card_groups SET query=?,share_tag=?,revision=revision+1 WHERE id=?", group.Query, group.ShareTag, id); e != nil {
			return e
		}
	}
	graph, e := loadGroupGraph(tx, owner)
	if e != nil {
		return e
	}
	if e = validateGroupGraph(graph); e != nil {
		return e
	}
	// Consent forms do not persist the selected tag until submit. Invalidate all
	// outstanding requests, including stale tabs; already issued grants retain
	// their exact principal, scope and token history.
	if _, e = tx.Exec("DELETE FROM oauth_requests"); e != nil {
		return e
	}
	if e = validateRenameRules(tx); e != nil {
		return e
	}
	if _, e = tx.Exec("INSERT INTO access_tag_rename_events(source,destination,snapshot,created) VALUES(?,?,?,?)", source, dest, snapshot, s.stamp()); e != nil {
		return e
	}
	return tx.Commit()
}

// Older saved forms must not reintroduce a retired access-tag filter.
func validateShortcutAliases(q cardQueryer, shortcuts []QueueShortcut) error {
	rows, e := q.Query("SELECT alias,current_tag FROM access_tag_aliases WHERE alias<>current_tag")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var alias, active string
		if e = rows.Scan(&alias, &active); e != nil {
			return e
		}
		for _, v := range shortcuts {
			_, changed, _, e := rewriteShortcut(v, alias, active)
			if e != nil {
				return e
			}
			if changed {
				return ErrConflict
			}
		}
	}
	return rows.Err()
}

// Group queries are saved owner metadata. A stale form must not restore an
// alias as a live predicate; external namespace aliases remain valid only for identity.
func validateGroupQueryAliases(q cardQueryer, query string) error {
	rows, e := q.Query("SELECT alias,current_tag FROM access_tag_aliases WHERE alias<>current_tag")
	if e != nil {
		return e
	}
	defer rows.Close()
	for rows.Next() {
		var alias, active string
		if e = rows.Scan(&alias, &active); e != nil {
			return e
		}
		_, changed, _, err := rewriteCardTagQuery(query, alias, active)
		if err != nil {
			return err
		}
		if changed {
			return ErrConflict
		}
	}
	return rows.Err()
}

package wall

import (
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// RenameAgent changes only the owner-defined display name and its optimistic
// administration revision. Grant membership, OAuth scope, token hashes,
// assignment identity and cursor epoch remain unchanged.
func (s *Store) RenameAgent(id, name string, expected int64) error {
	name = strings.TrimSpace(name)
	if !validAgentDisplayName(name) || expected < 1 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var oauth, revoked bool
	var revision int64
	e := s.db.QueryRow(`SELECT a.revision,a.revoked,EXISTS(SELECT 1 FROM oauth_grants g WHERE g.id=a.id) FROM agents a WHERE a.id=?`, id).Scan(&revision, &revoked, &oauth)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if revoked || revision != expected {
		return ErrConflict
	}
	if oauth && strings.HasPrefix(name, "OAuth: ") {
		return fmt.Errorf("%w: OAuth: is reserved for the generated client name", ErrInvalid)
	}
	r, e := s.db.Exec("UPDATE agents SET name=?,revision=revision+1 WHERE id=? AND revision=? AND revoked=0", name, id, expected)
	if e != nil {
		return e
	}
	n, e := r.RowsAffected()
	if e != nil {
		return e
	}
	if n != 1 {
		return ErrConflict
	}
	return nil
}

// Agent administration changes grant metadata, not the principal's identity
// or the historical attribution stored with posts and observations.
func (s *Store) UpdateAgent(id, name string, tags []string, write bool, expected int64) error {
	name = strings.TrimSpace(name)
	tags, e := tagsValid(tags)
	if e != nil || len(tags) == 0 || name == "" || len(name) > 80 || expected < 1 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = currentAccessTags(tx, tags); e != nil {
		return e
	}
	var revision int64
	var revoked, previousWrite bool
	var oauth sql.NullString
	e = tx.QueryRow("SELECT a.revision,a.revoked,a.can_write,g.scope FROM agents a LEFT JOIN oauth_grants g ON g.id=a.id WHERE a.id=?", id).Scan(&revision, &revoked, &previousWrite, &oauth)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if revoked || revision != expected {
		return ErrConflict
	}
	if oauth.Valid {
		previousWrite = oauth.String == oauthScope
		// Existing OAuth grants may be narrowed immediately. Widening
		// requires new client authorization, never silently changes a token.
		if write && !previousWrite {
			return fmt.Errorf("%w: reconnect the OAuth client to request write access", ErrConflict)
		}
		if !write && previousWrite {
			if _, e = tx.Exec("UPDATE oauth_grants SET scope=? WHERE id=?", oauthRead, id); e != nil {
				return e
			}
		}
	}
	rows, e := tx.Query("SELECT tag FROM agent_tags WHERE agent_id=? ORDER BY tag", id)
	if e != nil {
		return e
	}
	var prior []string
	for rows.Next() {
		var t string
		if e = rows.Scan(&t); e != nil {
			rows.Close()
			return e
		}
		prior = append(prior, t)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	if _, e = tx.Exec("UPDATE agents SET name=?,can_write=?,revision=revision+1 WHERE id=?", name, write, id); e != nil {
		return e
	}
	if !slices.Equal(prior, tags) {
		// Preserve unchanged grants (and their primary-tag reference).
		// Removing the actual primary grant clears the preference via FK.
		for _, tag := range prior {
			if !contains(tags, tag) {
				if _, e = tx.Exec("DELETE FROM agent_tags WHERE agent_id=? AND tag=?", id, tag); e != nil {
					return e
				}
			}
		}
		for _, tag := range tags {
			if !contains(prior, tag) {
				if _, e = tx.Exec("INSERT INTO agent_tags(agent_id,tag) VALUES(?,?)", id, tag); e != nil {
					return e
				}
			}
		}
	}
	if !slices.Equal(prior, tags) || previousWrite != write {
		if _, e = tx.Exec("INSERT INTO change_scope_epochs(agent_id,epoch) VALUES(?,1) ON CONFLICT(agent_id) DO UPDATE SET epoch=epoch+1", id); e != nil {
			return e
		}
	}
	return tx.Commit()
}

// Must be called with the store mutex held. Check permission under the same
// lock as a mutation, including requests authenticated before a downgrade.
func (s *Store) requireWrite(p Principal) error {
	return requireWrite(s.db, p)
}
func requireWrite(q cardQueryer, p Principal) error {
	if p.Owner {
		return nil
	}
	var write bool
	e := q.QueryRow("SELECT COALESCE(g.scope=?,a.can_write) FROM agents a LEFT JOIN oauth_grants g ON a.id=g.id WHERE a.id=? AND a.revoked=0", oauthScope, p.ID).Scan(&write)
	if errors.Is(e, sql.ErrNoRows) || e == nil && !write {
		return ErrScope
	}
	return e
}

// Purge is intentionally conservative. Grant tags and cursor epochs belong
// to the principal itself; all attributed data, receipts, and OAuth grants
// retain the principal. Foreign keys also reject future hard references.
func agentUnreferenced(q oauthQuery, id string) (bool, error) {
	var free bool
	e := q.QueryRow(`SELECT NOT EXISTS(
		SELECT 1 FROM posts WHERE actor=?1
		UNION ALL SELECT 1 FROM reads WHERE actor=?1
		UNION ALL SELECT 1 FROM card_forks WHERE actor=?1
		UNION ALL SELECT 1 FROM mutation_receipts WHERE actor=?1
        UNION ALL SELECT 1 FROM card_batch_receipts WHERE actor=?1
		UNION ALL SELECT 1 FROM card_changes WHERE visible_actor=?1
		UNION ALL SELECT 1 FROM resource_observations WHERE actor=?1
		UNION ALL SELECT 1 FROM resource_receipts WHERE actor=?1
		UNION ALL SELECT 1 FROM guidance_proposals WHERE agent_id=?1
		UNION ALL SELECT 1 FROM guidance_revisions WHERE author=?1
		UNION ALL SELECT 1 FROM collection_note_revisions WHERE author=?1
		UNION ALL SELECT 1 FROM card_reference_revisions WHERE actor=?1
		UNION ALL SELECT 1 FROM attachments WHERE actor=?1 AND card_id IS NOT NULL
		UNION ALL SELECT 1 FROM oauth_grants WHERE id=?1
 UNION ALL SELECT 1 FROM card_assignments WHERE agent_id=?1
		UNION ALL SELECT 1 FROM card_relations WHERE creator=?1
        UNION ALL SELECT 1 FROM action_webhook_rules WHERE creator=?1
		UNION ALL SELECT 1 FROM relation_create_receipts WHERE actor=?1
		UNION ALL SELECT 1 FROM job_upload_grants WHERE actor=?1
		UNION ALL SELECT 1 FROM agent_cli_grants WHERE actor=?1
	)`, id).Scan(&free)
	return free, e
}

func (s *Store) PurgeAgent(id string, expected int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	var revoked bool
	var revision int64
	e = tx.QueryRow("SELECT revoked,revision FROM agents WHERE id=?", id).Scan(&revoked, &revision)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if !revoked || revision != expected {
		return ErrConflict
	}
	free, e := agentUnreferenced(tx, id)
	if e != nil {
		return e
	}
	if !free {
		return fmt.Errorf("%w: agent has retained history", ErrConflict)
	}
	for _, table := range []string{"agent_tags", "change_scope_epochs"} {
		if _, e = tx.Exec("DELETE FROM "+table+" WHERE agent_id=?", id); e != nil {
			return e
		}
	}
	if _, e = tx.Exec("DELETE FROM agents WHERE id=?", id); e != nil {
		return e
	}
	return tx.Commit()
}

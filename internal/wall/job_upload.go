package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

const jobUploadPrefix = "wall_job_"
const jobUploadLifetime = 48 * time.Hour

var scriptJobID = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:-]{0,119}$`)

type JobUploadGrant struct {
	ID             string `json:"id"`
	Actor          string `json:"issuer_id"`
	CardID         string `json:"card_id"`
	JobID          string `json:"job_id"`
	Created        int64  `json:"created_ms"`
	Expires        int64  `json:"expires_ms"`
	ExpiresUTC     string `json:"expires_utc"`
	Revoked        bool   `json:"revoked"`
	PostID         int64  `json:"post_id,omitempty"`
	PostURL        string `json:"post_url,omitempty"`
	UploadURL      string `json:"upload_url,omitempty"`
	ReturnRevision int64  `json:"return_revision,omitempty"`
}

type JobUploadInput struct {
	CardID         string `json:"card_id"`
	JobID          string `json:"job_id"`
	Replace        bool   `json:"replace,omitempty"`
	ReturnRevision int64  `json:"return_revision,omitempty"`
}

type JobUploadSelector struct {
	CardID string `json:"card_id"`
	ID     string `json:"id"`
}

type JobUploadResult struct {
	ID          int64           `json:"id"`
	GrantID     string          `json:"grant_id"`
	JobID       string          `json:"job_id"`
	CardURL     string          `json:"card_url,omitempty"`
	PostURL     string          `json:"post_url,omitempty"`
	Attachments []AttachmentRef `json:"attachments,omitempty"`
	Replayed    bool            `json:"replayed"`
	Disposition string          `json:"disposition,omitempty"`
	IssuerID    string          `json:"issuer_id,omitempty"`
	ExpiresUTC  string          `json:"expires_utc,omitempty"`
}

const jobUploadColumns = "id,actor,card_id,job_id,created_ms,expires_ms,revoked_ms IS NOT NULL,COALESCE(post_id,0),COALESCE(return_revision,0)"

func scanJobUpload(row scanner) (v JobUploadGrant, err error) {
	err = row.Scan(&v.ID, &v.Actor, &v.CardID, &v.JobID, &v.Created, &v.Expires, &v.Revoked, &v.PostID, &v.ReturnRevision)
	if err == nil {
		v.ExpiresUTC = time.UnixMilli(v.Expires).UTC().Format(time.RFC3339Nano)
		if v.PostID != 0 {
			v.PostURL = postURL(v.CardID, v.PostID)
		}
	}
	return
}

// The issuing agent authorizes only an inert result submission on a scoped card.
// A lost issue response can be recovered by listing/revoking then explicitly
// replacing an unconsumed grant. Exact retries never expose a stored secret.
func (s *Store) issueJobUpload(p Principal, v JobUploadInput) (JobUploadGrant, string, error) {
	var out JobUploadGrant
	if p.Owner || v.ReturnRevision < 0 || !scriptJobID.MatchString(v.JobID) {
		return out, "", ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, "", err
	}
	defer tx.Rollback()
	if err = requireWrite(tx, p); err != nil {
		return out, "", err
	}
	card, err := getCard(tx, p, v.CardID)
	if err != nil {
		return out, "", err
	}
	if v.ReturnRevision > 0 {
		if card.Status != "inbox" || card.NextActor != NextOwner || card.Revision != v.ReturnRevision {
			return out, "", ErrConflict
		}
		if err = validateNextActor(tx, p, card, NextAssignedAgent); err != nil {
			return out, "", err
		}
	}
	out.ReturnRevision = v.ReturnRevision
	var guard any
	if v.ReturnRevision > 0 {
		guard = v.ReturnRevision
	}
	now := s.stamp()
	prior, err := scanJobUpload(tx.QueryRow("SELECT "+jobUploadColumns+" FROM job_upload_grants WHERE actor=? AND card_id=? AND job_id=?", p.ID, v.CardID, v.JobID))
	exists := err == nil
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return out, "", err
	}
	if exists {
		if !v.Replace || prior.PostID != 0 || (!prior.Revoked && prior.Expires > now) {
			return out, "", ErrConflict
		}
		out.ID = prior.ID
	} else {
		if v.Replace {
			return out, "", ErrNotFound
		}
		out.ID, err = randomID(16)
		if err != nil {
			return out, "", err
		}
	}
	secret, err := randomID(32)
	if err != nil {
		return out, "", err
	}
	token := jobUploadPrefix + secret
	out.Actor, out.CardID, out.JobID = p.ID, v.CardID, v.JobID
	out.Created = now
	out.Expires = now + jobUploadLifetime.Milliseconds()
	out.ExpiresUTC = time.UnixMilli(out.Expires).UTC().Format(time.RFC3339Nano)
	if exists {
		_, err = tx.Exec("UPDATE job_upload_grants SET token_hash=?,created_ms=?,expires_ms=?,revoked_ms=NULL,return_revision=? WHERE id=?", hash(token), out.Created, out.Expires, guard, out.ID)
	} else {
		_, err = tx.Exec("INSERT INTO job_upload_grants(id,actor,card_id,job_id,token_hash,created_ms,expires_ms,return_revision) VALUES(?,?,?,?,?,?,?,?)", out.ID, out.Actor, out.CardID, out.JobID, hash(token), out.Created, out.Expires, guard)
	}
	if err != nil {
		return JobUploadGrant{}, "", err
	}
	if err = tx.Commit(); err != nil {
		return JobUploadGrant{}, "", err
	}
	return out, token, nil
}

func (s *Store) listJobUploads(p Principal, card string) ([]JobUploadGrant, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !p.Owner {
		if _, err := getCard(s.db, p, card); err != nil {
			return nil, err
		}
	}
	query := "SELECT " + jobUploadColumns + " FROM job_upload_grants"
	var args []any
	if !p.Owner {
		query += " WHERE actor=? AND card_id=?"
		args = append(args, p.ID, card)
	}
	query += " ORDER BY created_ms DESC,id LIMIT 200"
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []JobUploadGrant{}
	for rows.Next() {
		v, err := scanJobUpload(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Owner revocation must come from a current authenticated session; MCP
// issuer revocation is limited to its own card and grant. No token is returned.
func (s *Store) revokeJobUpload(p Principal, session Session, v JobUploadSelector) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if p.Owner {
		var active int
		err = tx.QueryRow("SELECT COUNT(*) FROM sessions WHERE csrf=? AND expires>?", session.CSRF, s.stamp()).Scan(&active)
		if err != nil {
			return err
		}
		if active != 1 {
			return ErrScope
		}
	} else {
		if err = requireWrite(tx, p); err != nil {
			return err
		}
		if _, err = getCard(tx, p, v.CardID); err != nil {
			return err
		}
	}
	q := "UPDATE job_upload_grants SET revoked_ms=COALESCE(revoked_ms,?) WHERE id=?"
	args := []any{s.stamp(), v.ID}
	if !p.Owner {
		q += " AND actor=? AND card_id=?"
		args = append(args, p.ID, v.CardID)
	}
	r, err := tx.Exec(q, args...)
	if err != nil {
		return err
	}
	n, err := r.RowsAffected()
	if err != nil {
		return err
	}
	if n != 1 {
		return ErrNotFound
	}
	return tx.Commit()
}

// Server time and the current issuer write grant are authoritative. Check
// before reading a multipart body and again within the commit transaction.
func jobUploadAuth(q cardQueryer, id, token string, now int64) (JobUploadGrant, Principal, error) {
	var p Principal
	if !tenantKeyPattern.MatchString(id) || len(token) != len(jobUploadPrefix)+64 || !strings.HasPrefix(token, jobUploadPrefix) {
		return JobUploadGrant{}, p, ErrScope
	}
	v, err := scanJobUpload(q.QueryRow("SELECT "+jobUploadColumns+" FROM job_upload_grants WHERE id=? AND token_hash=? AND revoked_ms IS NULL AND expires_ms>?", id, hash(token), now))
	if errors.Is(err, sql.ErrNoRows) {
		return v, p, ErrScope
	}
	if err != nil {
		return v, p, err
	}
	p.ID = v.Actor
	err = q.QueryRow("SELECT name FROM agents WHERE id=? AND revoked=0", p.ID).Scan(&p.Name)
	if errors.Is(err, sql.ErrNoRows) {
		return v, p, ErrScope
	}
	if err != nil {
		return v, p, err
	}
	if err = requireWrite(q, p); err != nil {
		return v, p, err
	}
	if _, err = getCard(q, p, v.CardID); err != nil {
		return v, p, err
	}
	return v, p, nil
}

func (s *Store) authenticateJobUpload(id, token string) (JobUploadGrant, error) {
	v, _, err := jobUploadAuth(s.db, id, token, s.stamp())
	return v, err
}

func (s *Store) submitJobUpload(id, token, body string, files []FileInput, limits AttachmentLimits) (out JobUploadResult, err error) {
	body = strings.TrimSpace(body)
	if body == "" && len(files) == 0 {
		return out, ErrInvalid
	}
	digest, err := mutationDigest(id, struct {
		Body  string
		Files []FileInput
	}{body, files})
	if err != nil {
		return out, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	v, p, err := jobUploadAuth(tx, id, token, s.stamp())
	if err != nil {
		return out, err
	}
	if v.PostID != 0 {
		var prior, raw string
		if err = tx.QueryRow("SELECT digest,receipt FROM job_upload_grants WHERE id=?", id).Scan(&prior, &raw); err != nil {
			return out, err
		}
		if prior != digest {
			return out, ErrConflict
		}
		if err = json.Unmarshal([]byte(raw), &out); err != nil {
			return out, err
		}
		out.IssuerID = v.Actor
		out.ExpiresUTC = v.ExpiresUTC
		out.Replayed = true
		return out, nil
	}
	// Actor is the issuing agent, not the owner. An immutable generated header
	// makes the delegated evidence distinct from a verified agent report.
	body = fmt.Sprintf("**Unverified script result** · Job `%s` · Upload grant `%s`\n\n%s", v.JobID, v.ID, body)
	noAck := false
	var release func()
	defer func() {
		if release != nil {
			release()
		}
	}()
	post, err := s.appendEventMetadataFilesTx(tx, p, v.CardID, body, false, nil, files, id, nil, limits, PostMetadata{
		Kind:            CommentInformation,
		Labels:          []string{"job-result"},
		Acknowledgement: AppendAcknowledgement{AcknowledgePriorPosts: &noAck},
	}, false, &release)
	if err != nil {
		return out, err
	}
	out = JobUploadResult{ID: post.ID, GrantID: v.ID, JobID: v.JobID, Attachments: post.Attachments, IssuerID: v.Actor, ExpiresUTC: v.ExpiresUTC}
	if v.ReturnRevision > 0 {
		out.Disposition, err = s.applyJobReturn(tx, p, v)
		if err != nil {
			return out, err
		}
	}
	raw, err := json.Marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec("UPDATE job_upload_grants SET post_id=?,digest=?,receipt=? WHERE id=? AND post_id IS NULL", post.ID, digest, string(raw), id); err != nil {
		return out, err
	}
	return out, tx.Commit()
}

package wall

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const webhookPath = "/api/v1/action-webhooks/"

var webhookDeliveryID = regexp.MustCompile(`^[A-Za-z0-9._:-]{1,160}$`)

type ActionWebhookInput struct {
	CardID           string `json:"card_id"`
	RuleID           string `json:"rule_id,omitempty"`
	ExpectedRevision int64  `json:"expected_revision"`
	EventID          string `json:"event_id"`
	Label            string `json:"label,omitempty"`
	RuleText         string `json:"rule_text"`
	ExpiresMS        int64  `json:"expires_ms"`
}
type ActionWebhook struct {
	RuleID             string               `json:"rule_id"`
	RuleRevision       int64                `json:"rule_revision"`
	HookID             string               `json:"hook_id"`
	MetadataRevision   int64                `json:"metadata_revision"`
	CardID             string               `json:"card_id"`
	Creator            string               `json:"creator"`
	Label              string               `json:"label"`
	RuleText           string               `json:"rule_text"`
	Guard              Condition            `json:"guard"`
	Action             RelationAction       `json:"action"`
	Invalidation       RelationInvalidation `json:"invalidation"`
	CreatedMS          int64                `json:"created_ms"`
	ExpiresMS          int64                `json:"expires_ms"`
	RevokedMS          int64                `json:"revoked_ms,omitempty"`
	InvalidatedMS      int64                `json:"invalidated_ms,omitempty"`
	InvalidatedReason  string               `json:"invalidated_reason,omitempty"`
	AppliedCount       int64                `json:"applied_count"`
	State              string               `json:"state"`
	RegistrationStatus string               `json:"registration_status"`
	LastDeliveryMS     int64                `json:"last_delivery_ms,omitempty"`
	LastOutcome        string               `json:"last_outcome,omitempty"`
	URL                string               `json:"url,omitempty"`
	CanRevoke          bool                 `json:"can_revoke"`
	Runs               []ActionWebhookRun   `json:"runs,omitempty"`
}
type ActionWebhookCreation struct {
	ActionWebhook
	SigningSecret string `json:"signing_secret,omitempty"`
}
type ActionWebhookDelivery struct {
	ExpectedRevision int64  `json:"expected_revision,omitempty"`
	EvidenceURL      string `json:"evidence_url,omitempty"`
}
type ActionWebhookRun struct {
	DeliveryID   string `json:"delivery_id"`
	Outcome      string `json:"outcome"`
	GuardMatched bool   `json:"guard_matched"`
	CardRevision int64  `json:"card_revision"`
	CardStatus   string `json:"card_status"`
	AppliedCount int64  `json:"applied_count"`
	EvidenceURL  string `json:"evidence_url,omitempty"`
	CreatedMS    int64  `json:"created_ms"`
}

const webhookColumns = `r.id,t.id,r.target_id,r.creator,r.revision,t.metadata_revision,t.display_label,r.guard_json,r.action_json,r.invalidation_json,r.created,t.expires,COALESCE(t.revoked_at,0),COALESCE(r.invalidated_at,0),r.invalidated_reason,
 (SELECT count(*) FROM action_webhook_runs ar JOIN rule_triggers rt ON rt.id=ar.hook_id WHERE rt.action_rule_id=r.id AND ar.outcome='applied'),
 COALESCE((SELECT ar.created FROM action_webhook_runs ar WHERE ar.hook_id=t.id ORDER BY ar.rowid DESC LIMIT 1),0),
 COALESCE((SELECT ar.outcome FROM action_webhook_runs ar WHERE ar.hook_id=t.id ORDER BY ar.rowid DESC LIMIT 1),'')`
const webhookJoin = ` FROM action_webhook_rules r JOIN rule_triggers t ON t.action_rule_id=r.id AND t.kind='webhook' `

func scanWebhook(row scanner, now int64) (ActionWebhook, error) {
	var w ActionWebhook
	var g, a, i string
	if e := row.Scan(&w.RuleID, &w.HookID, &w.CardID, &w.Creator, &w.RuleRevision, &w.MetadataRevision, &w.Label, &g, &a, &i, &w.CreatedMS, &w.ExpiresMS, &w.RevokedMS, &w.InvalidatedMS, &w.InvalidatedReason, &w.AppliedCount, &w.LastDeliveryMS, &w.LastOutcome); e != nil {
		return w, e
	}
	for _, v := range []struct {
		raw string
		out any
	}{{g, &w.Guard}, {a, &w.Action}, {i, &w.Invalidation}} {
		if e := json.Unmarshal([]byte(v.raw), v.out); e != nil {
			return w, e
		}
	}
	w.RuleText = formatWebhookRule(w.HookID, webhookDefinition{w.Guard, w.Action, w.Invalidation})
	w.RegistrationStatus = "not_observed"
	if w.LastDeliveryMS != 0 {
		w.RegistrationStatus = "authenticated_delivery_observed"
	}
	w.State = "active"
	if w.RevokedMS != 0 {
		w.State = "revoked"
	} else if w.InvalidatedMS != 0 {
		w.State = "invalidated"
	} else if w.ExpiresMS <= now {
		w.State = "expired"
	}
	return w, nil
}
func getWebhook(q cardQueryer, id string, now int64) (ActionWebhook, error) {
	w, e := scanWebhook(q.QueryRow("SELECT "+webhookColumns+webhookJoin+"WHERE t.id=?", id), now)
	if errors.Is(e, sql.ErrNoRows) {
		e = ErrNotFound
	}
	return w, e
}
func webhookActor(id string) Principal {
	if id == owner.ID {
		return owner
	}
	return Principal{ID: id}
}
func checkWebhookGrant(q cardQueryer, p Principal, cardID string) error {
	if e := checkRelationGrant(q, p, cardID, cardID); e != nil {
		return e
	}
	_, e := relationCard(q, p, cardID)
	return e
}
func (s *Store) CreateActionWebhook(p Principal, in ActionWebhookInput) (ActionWebhookCreation, error) {
	var out ActionWebhookCreation
	if in.EventID == "" || in.ExpectedRevision < 1 || len(in.Label) > 160 || strings.ContainsAny(in.Label, "\r\n\x00") {
		return out, ErrInvalid
	}
	d, e := parseWebhookRule(in.RuleText)
	if e != nil {
		return out, e
	}
	digest, e := mutationDigest(in.EventID, in)
	if e != nil {
		return out, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = checkWebhookGrant(tx, p, in.CardID); e != nil {
		return out, e
	}
	var prior, oldDigest string
	e = tx.QueryRow("SELECT hook_id,digest FROM action_webhook_creations WHERE creator=? AND target_id=? AND event_id=?", p.ID, in.CardID, in.EventID).Scan(&prior, &oldDigest)
	if e == nil {
		if digest != oldDigest {
			return out, ErrConflict
		}
		out.ActionWebhook, e = getWebhook(tx, prior, s.stamp())
		out.CanRevoke = true
		return out, e
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	target, e := relationCard(tx, p, in.CardID)
	if e != nil {
		return out, e
	}
	if target.Revision != in.ExpectedRevision {
		return out, ErrConflict
	}
	now := s.stamp()
	if in.ExpiresMS <= now || in.ExpiresMS > now+int64(365*24*time.Hour/time.Millisecond) {
		return out, fmt.Errorf("%w: expiry must be within the next 365 days", ErrInvalid)
	}
	if !p.Owner && ownerStatus(d.Action.Status) {
		return out, ErrScope
	}
	// Scheduled status requires an existing timer, not this generic action.
	if d.Action.Status == "scheduled" {
		return out, ErrInvalid
	}
	if d.Action.NextActor != "" {
		if e = validateNextActor(tx, p, target, d.Action.NextActor); e != nil {
			return out, e
		}
	}
	if _, e = actionLabels(target, d.Action); e != nil {
		return out, e
	}
	var n int
	if e = tx.QueryRow("SELECT count(*) FROM rule_triggers t JOIN action_webhook_rules r ON r.id=t.action_rule_id WHERE t.revoked_at IS NULL AND r.invalidated_at IS NULL AND t.expires>?", now).Scan(&n); e != nil {
		return out, e
	}
	if n >= 128 {
		return out, ErrInvalid
	}
	rid := in.RuleID
	if rid == "" {
		rid, e = randomID(16)
		if e != nil {
			return out, e
		}
	} else {
		// Additional independent endpoint for the exact same immutable definition.
		priorRule, e := scanWebhook(tx.QueryRow("SELECT "+webhookColumns+webhookJoin+"WHERE r.id=? ORDER BY t.id LIMIT 1", rid), now)
		if errors.Is(e, sql.ErrNoRows) {
			return out, ErrNotFound
		}
		if e != nil {
			return out, e
		}
		if priorRule.CardID != in.CardID || priorRule.Creator != p.ID {
			return out, ErrNotFound
		}
		if priorRule.InvalidatedMS != 0 || formatWebhookRule("", webhookDefinition{priorRule.Guard, priorRule.Action, priorRule.Invalidation}) != formatWebhookRule("", d) {
			return out, ErrConflict
		}
	}
	hid, e := randomID(16)
	if e != nil {
		return out, e
	}
	key := make([]byte, 32)
	if _, e = rand.Read(key); e != nil {
		return out, e
	}
	g, _ := json.Marshal(d.Guard)
	a, _ := json.Marshal(d.Action)
	i, _ := json.Marshal(d.Invalidation)
	if in.RuleID == "" {
		if _, e = tx.Exec("INSERT INTO action_webhook_rules(id,target_id,creator,guard_json,action_json,invalidation_json,created) VALUES(?,?,?,?,?,?,?)", rid, in.CardID, p.ID, string(g), string(a), string(i), now); e != nil {
			return out, e
		}
	}
	if _, e = tx.Exec("INSERT INTO rule_triggers(id,kind,action_rule_id,signing_key,expires,display_label) VALUES(?,'webhook',?,?,?,?)", hid, rid, key, in.ExpiresMS, in.Label); e != nil {
		return out, e
	}
	if _, e = tx.Exec("INSERT INTO action_webhook_creations VALUES(?,?,?,?,?)", p.ID, in.CardID, in.EventID, digest, hid); e != nil {
		return out, e
	}
	if e = recordChange(tx, in.CardID, "card_updated", 0, "", ""); e != nil {
		return out, e
	}
	out.ActionWebhook, e = getWebhook(tx, hid, now)
	if e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return ActionWebhookCreation{}, e
	}
	out.SigningSecret = hex.EncodeToString(key)
	out.CanRevoke = true
	return out, nil
}
func (s *Store) RevokeActionWebhook(p Principal, cardID, hookID string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if e = checkWebhookGrant(tx, p, cardID); e != nil {
		return e
	}
	w, e := getWebhook(tx, hookID, s.stamp())
	if e != nil {
		return e
	}
	if w.CardID != cardID || !p.Owner && w.Creator != p.ID {
		return ErrNotFound
	}
	if w.RevokedMS != 0 {
		return nil
	}
	if _, e = tx.Exec("UPDATE rule_triggers SET revoked_at=?,metadata_revision=metadata_revision+1 WHERE id=?", s.stamp(), hookID); e != nil {
		return e
	}
	if e = recordChange(tx, cardID, "card_updated", 0, "", ""); e != nil {
		return e
	}
	return tx.Commit()
}
func (s *Store) ListActionWebhooks(p Principal, cardID string) ([]ActionWebhook, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := relationCard(s.db, p, cardID); e != nil {
		return nil, e
	}
	rows, e := s.db.Query("SELECT "+webhookColumns+webhookJoin+"WHERE r.target_id=? ORDER BY r.created,t.id", cardID)
	if e != nil {
		return nil, e
	}
	out := []ActionWebhook{}
	for rows.Next() {
		w, e := scanWebhook(rows, s.stamp())
		if e != nil {
			rows.Close()
			return nil, e
		}
		w.CanRevoke = p.Owner || w.Creator == p.ID
		if !p.Owner && w.Creator != p.ID {
			w.Creator = "agent"
		}
		out = append(out, w)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return nil, e
	}
	for i := range out {
		if !out[i].CanRevoke {
			continue
		}
		rs, e := s.db.Query("SELECT event_id,outcome,guard_matched,target_revision,target_status,applied_count,evidence_url,created FROM action_webhook_runs WHERE hook_id=? ORDER BY rowid DESC LIMIT 50", out[i].HookID)
		if e != nil {
			return nil, e
		}
		for rs.Next() {
			var r ActionWebhookRun
			if e = rs.Scan(&r.DeliveryID, &r.Outcome, &r.GuardMatched, &r.CardRevision, &r.CardStatus, &r.AppliedCount, &r.EvidenceURL, &r.CreatedMS); e != nil {
				rs.Close()
				return nil, e
			}
			out[i].Runs = append(out[i].Runs, r)
		}
		e = rs.Err()
		rs.Close()
		if e != nil {
			return nil, e
		}
	}
	return out, nil
}
func webhookSignature(key []byte, path, stamp, delivery string, body []byte) []byte {
	digest := sha256.Sum256(body)
	mac := hmac.New(sha256.New, key)
	fmt.Fprintf(mac, "wall-action-v1\nPOST\n%s\n%s\n%s\n%x", path, stamp, delivery, digest)
	return mac.Sum(nil)
}

// Receipts and actions commit together. Authenticate current scope before
// exposing even a historical receipt; never use a request-supplied action.
func (s *Store) deliverActionWebhook(hookID, path, stamp, delivery, signature string, body []byte, in ActionWebhookDelivery) (ActionWebhookRun, error) {
	var out ActionWebhookRun
	sec, e := strconv.ParseInt(stamp, 10, 64)
	if e != nil || strconv.FormatInt(sec, 10) != stamp || !webhookDeliveryID.MatchString(delivery) {
		return out, ErrScope
	}
	sig, e := hex.DecodeString(signature)
	if e != nil || len(sig) != sha256.Size {
		return out, ErrScope
	}
	now := s.now().Unix()
	if sec < now-300 || sec > now+300 {
		return out, ErrScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	w, e := getWebhook(tx, hookID, s.stamp())
	if errors.Is(e, ErrNotFound) {
		return out, ErrScope
	}
	if e != nil {
		return out, e
	}
	var key []byte
	if e = tx.QueryRow("SELECT signing_key FROM rule_triggers WHERE id=?", hookID).Scan(&key); e != nil {
		return out, e
	}
	if !hmac.Equal(sig, webhookSignature(key, path, stamp, delivery, body)) {
		return out, ErrScope
	}
	actor := webhookActor(w.Creator)
	if e = checkWebhookGrant(tx, actor, w.CardID); e != nil {
		return out, ErrScope
	}
	// Revocation/expiry terminate authorization entirely. A one-shot lifetime
	// may return its committed receipt on an authenticated retry but not fire.
	if w.RevokedMS != 0 || w.ExpiresMS <= s.stamp() {
		return out, ErrScope
	}
	digest := fmt.Sprintf("%x", sha256.Sum256(body))
	var prior string
	e = tx.QueryRow("SELECT digest,event_id,outcome,guard_matched,target_revision,target_status,applied_count,evidence_url,created FROM action_webhook_runs WHERE hook_id=? AND event_id=?", hookID, delivery).Scan(&prior, &out.DeliveryID, &out.Outcome, &out.GuardMatched, &out.CardRevision, &out.CardStatus, &out.AppliedCount, &out.EvidenceURL, &out.CreatedMS)
	if e == nil {
		if prior != digest {
			return ActionWebhookRun{}, ErrConflict
		}
		return out, nil
	}
	if !errors.Is(e, sql.ErrNoRows) {
		return out, e
	}
	if w.InvalidatedMS != 0 {
		return out, ErrScope
	}
	if in.ExpectedRevision < 0 || in.EvidenceURL != "" && !safeWebhookEvidence(in.EvidenceURL) {
		return out, ErrInvalid
	}
	target, e := relationCard(tx, actor, w.CardID)
	if e != nil {
		return out, e
	}
	out = ActionWebhookRun{DeliveryID: delivery, GuardMatched: w.Guard.matches(target), CardRevision: target.Revision, CardStatus: target.Status, AppliedCount: w.AppliedCount, EvidenceURL: in.EvidenceURL, CreatedMS: s.stamp(), Outcome: "target_condition_not_met"}
	if in.ExpectedRevision != 0 && target.Revision != in.ExpectedRevision {
		out.Outcome = "stale_revision"
	} else if out.GuardMatched {
		// Domain rejections from the common executor must not leak intermediate writes.
		if _, e = tx.Exec("SAVEPOINT webhook_action"); e != nil {
			return out, e
		}
		next, changed, applyErr := s.applyWorkflowAction(tx, target, w.Action, workflowStatusAuthority{Actor: actor, Source: "rule", OwnerAuthorized: actor.Owner, TimerEditorID: w.Creator})
		if applyErr != nil {
			if _, e = tx.Exec("ROLLBACK TO webhook_action"); e != nil {
				return out, e
			}
			switch {
			case errors.Is(applyErr, ErrOpenActions):
				out.Outcome = "open_actions"
			case errors.Is(applyErr, ErrWorkflowTransition) || errors.Is(applyErr, ErrScope) || errors.Is(applyErr, ErrConflict):
				out.Outcome = "status_transition_denied"
			case errors.Is(applyErr, ErrInvalid):
				out.Outcome = "invalid_target_action"
			default:
				return out, applyErr
			}
		} else if changed {
			out.Outcome = "applied"
			out.CardRevision = next.Revision
			out.CardStatus = next.Status
			out.AppliedCount++
			if e = s.applyRelations(tx, actor, target, next); e != nil {
				return out, e
			}
		} else {
			out.Outcome = "unchanged"
		}
		if _, e = tx.Exec("RELEASE webhook_action"); e != nil {
			return out, e
		}
	}
	if _, e = tx.Exec("INSERT INTO action_webhook_runs VALUES(?,?,?,?,?,?,?,?,?,?)", hookID, delivery, digest, out.Outcome, out.GuardMatched, out.CardRevision, out.CardStatus, out.AppliedCount, out.EvidenceURL, out.CreatedMS); e != nil {
		return out, e
	}
	if out.Outcome == "applied" {
		reason := ""
		if w.Invalidation.AfterApplied {
			reason = "after_applied"
		} else if w.Invalidation.AppliedLimit > 0 && out.AppliedCount >= w.Invalidation.AppliedLimit {
			reason = "applied_count_reached"
		}
		if reason != "" {
			if e = s.invalidateWebhook(tx, w.RuleID, reason); e != nil {
				return out, e
			}
		}
	}
	if e = recordChange(tx, w.CardID, "card_updated", 0, "", ""); e != nil {
		return out, e
	}
	return out, tx.Commit()
}
func (s *Store) invalidateWebhook(tx *sql.Tx, ruleID, reason string) error {
	_, e := tx.Exec("UPDATE action_webhook_rules SET invalidated_at=?,invalidated_reason=? WHERE id=? AND invalidated_at IS NULL", s.stamp(), reason, ruleID)
	return e
}
func (s *Store) invalidateWebhooksOnTransition(tx *sql.Tx, event cardTransition, restrictions []Principal) error {
	rows, e := tx.Query("SELECT "+webhookColumns+webhookJoin+"WHERE r.target_id=? AND r.invalidated_at IS NULL AND t.revoked_at IS NULL AND t.expires>?", event.after.ID, s.stamp())
	if e != nil {
		return e
	}
	var rules []ActionWebhook
	for rows.Next() {
		w, e := scanWebhook(rows, s.stamp())
		if e != nil {
			rows.Close()
			return e
		}
		rules = append(rules, w)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return e
	}
	for _, w := range rules {
		reason := invalidationTransition(Relation{TargetID: w.CardID, TargetCondition: w.Guard, Invalidation: &w.Invalidation}, event)
		if reason == "" {
			continue
		}
		allowed := true
		for _, p := range append(append([]Principal{}, restrictions...), webhookActor(w.Creator)) {
			if e = checkWebhookGrant(tx, p, w.CardID); e != nil {
				if errors.Is(e, ErrScope) || errors.Is(e, ErrNotFound) {
					allowed = false
					break
				}
				return e
			}
		}
		if allowed {
			if e = s.invalidateWebhook(tx, w.RuleID, reason); e != nil {
				return e
			}
		}
	}
	return nil
}

// Metadata edits never change the immutable definition, principal or key.
// An expired/revoked/invalidated callback cannot be revived by updating expiry.
type ActionWebhookMetadataInput struct {
	CardID           string  `json:"card_id"`
	HookID           string  `json:"hook_id"`
	ExpectedRevision int64   `json:"expected_revision"`
	Label            *string `json:"label,omitempty"`
	ExpiresMS        *int64  `json:"expires_ms,omitempty"`
}

func (s *Store) UpdateActionWebhookMetadata(p Principal, in ActionWebhookMetadataInput) (ActionWebhook, error) {
	var out ActionWebhook
	if in.ExpectedRevision < 1 || in.Label == nil && in.ExpiresMS == nil || in.Label != nil && (len(*in.Label) > 160 || strings.ContainsAny(*in.Label, "\r\n\x00")) {
		return out, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	if e = checkWebhookGrant(tx, p, in.CardID); e != nil {
		return out, e
	}
	now := s.stamp()
	w, e := getWebhook(tx, in.HookID, now)
	if e != nil {
		return out, e
	}
	if w.CardID != in.CardID || !p.Owner && w.Creator != p.ID {
		return out, ErrNotFound
	}
	if w.MetadataRevision != in.ExpectedRevision {
		return out, ErrConflict
	}
	label, expiry := w.Label, w.ExpiresMS
	if in.Label != nil {
		label = *in.Label
	}
	if in.ExpiresMS != nil {
		expiry = *in.ExpiresMS
		if w.State != "active" {
			return out, ErrConflict
		}
		if expiry <= now || expiry > now+int64(365*24*time.Hour/time.Millisecond) {
			return out, ErrInvalid
		}
	}
	if label != w.Label || expiry != w.ExpiresMS {
		if _, e = tx.Exec("UPDATE rule_triggers SET display_label=?,expires=?,metadata_revision=metadata_revision+1 WHERE id=? AND metadata_revision=?", label, expiry, in.HookID, in.ExpectedRevision); e != nil {
			return out, e
		}
		if e = recordChange(tx, in.CardID, "card_updated", 0, "", ""); e != nil {
			return out, e
		}
	}
	out, e = getWebhook(tx, in.HookID, now)
	if e != nil {
		return out, e
	}
	out.CanRevoke = true
	return out, tx.Commit()
}

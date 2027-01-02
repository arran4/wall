package wall

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"time"
)

const outboundSubscriptionTTL = 7 * 24 * time.Hour
const outboundMaxAttempts = 8
const outboundMaxSubscriptions = 16
const outboundTimeout = 10 * time.Second

type eventSubscription struct {
	ID, AgentID, Name, CardID, URL, Generation string
	Secret                                     []byte
	Expires, Cursor, NextAttempt, Attempts     int64
	Outcome                                    string
}

type eventNotification struct {
	ID        string `json:"eventId"`
	Name      string `json:"name"`
	Timestamp string `json:"timestamp"`
	Data      struct {
		CardID   string `json:"card_id"`
		Revision int64  `json:"revision"`
		Reason   string `json:"reason"`
	} `json:"data"`
	Cursor *string `json:"cursor"`
}

type eventSender func(context.Context, string, string, []byte, []byte, string, time.Time) ([]byte, error)

// Reject arbitrary / local destinations even when a hostile DNS name resolves
// to an internal address. Resolve each new request, pin the actual dial to
// a validated IP, preserve hostname for TLS and never follow redirects.
func publicCallbackIP(ip netip.Addr) bool {
	ip = ip.Unmap()
	if !ip.IsValid() || !ip.IsGlobalUnicast() || ip.IsPrivate() || ip.IsLoopback() || ip.IsLinkLocalUnicast() {
		return false
	}
	for _, n := range []string{"0.0.0.0/8", "100.64.0.0/10", "192.0.0.0/24", "192.0.2.0/24", "198.18.0.0/15", "198.51.100.0/24", "203.0.113.0/24", "240.0.0.0/4", "2001:db8::/32", "2001::/32", "2002::/16", "64:ff9b::/96", "64:ff9b:1::/48"} {
		if netip.MustParsePrefix(n).Contains(ip) {
			return false
		}
	}
	return true
}

func callbackURL(raw string) (*url.URL, error) {
	u, e := url.Parse(raw)
	if e != nil || len(raw) > 2048 || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.Fragment != "" || u.Opaque != "" {
		return nil, ErrInvalid
	}
	if port := u.Port(); port != "" && port != "443" {
		return nil, ErrInvalid
	}
	if ip, e := netip.ParseAddr(u.Hostname()); e == nil && !publicCallbackIP(ip) {
		return nil, ErrInvalid
	}
	if strings.EqualFold(u.Hostname(), "localhost") || strings.HasSuffix(strings.ToLower(u.Hostname()), ".localhost") {
		return nil, ErrInvalid
	}
	return u, nil
}

func standardWebhookHeaders(req *http.Request, sub, id string, secret, body []byte, now time.Time) {
	ts := strconv.FormatInt(now.Unix(), 10)
	m := hmac.New(sha256.New, secret)
	m.Write([]byte(id + "." + ts + "."))
	m.Write(body)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("webhook-id", id)
	req.Header.Set("webhook-timestamp", ts)
	req.Header.Set("webhook-signature", "v1,"+base64.StdEncoding.EncodeToString(m.Sum(nil)))
	req.Header.Set("X-MCP-Subscription-Id", sub)
}

func sendOutboundEvent(ctx context.Context, raw, sub string, secret, body []byte, id string, now time.Time) ([]byte, error) {
	u, e := callbackURL(raw)
	if e != nil {
		return nil, e
	}
	ctx, cancel := context.WithTimeout(ctx, outboundTimeout)
	defer cancel()
	ips, e := net.DefaultResolver.LookupNetIP(ctx, "ip", u.Hostname())
	if e != nil || len(ips) == 0 {
		return nil, errors.New("callback DNS unavailable")
	}
	for _, ip := range ips {
		if !publicCallbackIP(ip) {
			return nil, errors.New("callback DNS destination rejected")
		}
	}
	dial := &net.Dialer{Timeout: outboundTimeout}
	transport := &http.Transport{
		Proxy: nil, DisableKeepAlives: true, TLSHandshakeTimeout: outboundTimeout, ResponseHeaderTimeout: outboundTimeout,
		DialContext: func(ctx context.Context, network, addr string) (net.Conn, error) {
			host, port, e := net.SplitHostPort(addr)
			if e != nil || !strings.EqualFold(host, u.Hostname()) || port != "443" {
				return nil, errors.New("callback destination rejected")
			}
			return dial.DialContext(ctx, network, net.JoinHostPort(ips[0].String(), port))
		},
	}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: outboundTimeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, e := http.NewRequestWithContext(ctx, "POST", u.String(), bytes.NewReader(body))
	if e != nil {
		return nil, ErrInvalid
	}
	standardWebhookHeaders(req, sub, id, secret, body, now)
	resp, e := client.Do(req)
	if e != nil {
		return nil, errors.New("callback request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("callback HTTP %d", resp.StatusCode)
	}
	result, e := io.ReadAll(io.LimitReader(resp.Body, 4097))
	if e != nil || len(result) > 4096 {
		return nil, errors.New("callback response invalid")
	}
	return result, nil
}

func subscriptionID(agent, name, card, callback string) string {
	identity, _ := json.Marshal([]string{agent, name, card, callback})
	sum := sha256.Sum256(identity)
	return "sub_" + hex.EncodeToString(sum[:])
}

func webhookSigningSecret(raw string) ([]byte, error) {
	if len(raw) > 120 || !strings.HasPrefix(raw, "whsec_") {
		return nil, ErrInvalid
	}
	b, e := base64.StdEncoding.Strict().DecodeString(strings.TrimPrefix(raw, "whsec_"))
	if e != nil || len(b) < 24 || len(b) > 64 {
		return nil, ErrInvalid
	}
	return b, nil
}

func subscriptionCipher(q cardQueryer, id string, secret []byte, decrypt bool) ([]byte, error) {
	var key []byte
	if e := q.QueryRow("SELECT secret FROM change_cursor_key WHERE id=1").Scan(&key); e != nil {
		return nil, e
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("wall-outbound-subscription-v1"))
	a, e := changeAEAD(mac.Sum(nil))
	if e != nil {
		return nil, e
	}
	aad := []byte(id)
	if decrypt {
		if len(secret) < a.NonceSize()+a.Overhead() {
			return nil, ErrInvalid
		}
		return a.Open(nil, secret[:a.NonceSize()], secret[a.NonceSize():], aad)
	}
	nonce := make([]byte, a.NonceSize())
	if _, e = rand.Read(nonce); e != nil {
		return nil, e
	}
	return a.Seal(nonce, nonce, secret, aad), nil
}

func subscriptionAuthorized(q cardQueryer, p Principal, card string) error {
	if p.Owner || p.ID == "" {
		return ErrScope
	}
	var valid bool
	e := q.QueryRow("SELECT a.revoked=0 AND COALESCE(g.scope=?,a.can_write) FROM agents a LEFT JOIN oauth_grants g ON g.id=a.id WHERE a.id=?", oauthScope, p.ID).Scan(&valid)
	if errors.Is(e, sql.ErrNoRows) || e == nil && !valid {
		return ErrScope
	}
	if e != nil {
		return e
	}
	if card != "" {
		_, e = relationCard(q, p, card)
		if e != nil {
			return e
		}
	}
	return nil
}

func (s *Store) subscribeOutbound(ctx context.Context, p Principal, card, callback, rawSecret string, send eventSender) (eventSubscription, error) {
	var out eventSubscription
	if _, e := callbackURL(callback); e != nil {
		return out, e
	}
	secret, e := webhookSigningSecret(rawSecret)
	if e != nil {
		return out, e
	}
	s.mu.Lock()
	e = subscriptionAuthorized(s.db, p, card)
	if e == nil {
		e = eventSubscriptionLimit(s.db, p.ID, subscriptionID(p.ID, eventCardActionable, card, callback), s.stamp())
	}
	s.mu.Unlock()
	if e != nil {
		return out, e
	}
	id := subscriptionID(p.ID, eventCardActionable, card, callback)
	challenge, e := randomID(32)
	if e != nil {
		return out, e
	}
	verifyID, e := randomID(16)
	if e != nil {
		return out, e
	}
	body, _ := json.Marshal(map[string]string{"type": "verification", "challenge": challenge})
	resp, e := send(ctx, callback, id, secret, body, verifyID, s.now())
	if e != nil {
		return out, errEventCallback
	}
	var verified struct {
		Challenge string `json:"challenge"`
	}
	if e = json.Unmarshal(resp, &verified); e != nil || subtle.ConstantTimeCompare([]byte(challenge), []byte(verified.Challenge)) != 1 {
		return out, errEventCallback
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, e := s.db.Begin()
	if e != nil {
		return out, e
	}
	defer tx.Rollback()
	// Re-check after network I/O, before activating.
	if e = subscriptionAuthorized(tx, p, card); e != nil {
		return out, e
	}
	if e = eventSubscriptionLimit(tx, p.ID, id, s.stamp()); e != nil {
		return out, e
	}
	var cursor int64
	if e = tx.QueryRow("SELECT COALESCE((SELECT seq FROM sqlite_sequence WHERE name='outbound_events'),0)").Scan(&cursor); e != nil {
		return out, e
	}
	generation, e := randomID(16)
	if e != nil {
		return out, e
	}
	ciphertext, e := subscriptionCipher(tx, id, secret, false)
	if e != nil {
		return out, e
	}
	expires := s.stamp() + outboundSubscriptionTTL.Milliseconds()
	if _, e = tx.Exec(`INSERT INTO outbound_subscriptions(id,agent_id,name,card_id,callback_url,signing_secret,expires,cursor,generation)
VALUES(?,?,?,?,?,?,?,?,?) ON CONFLICT(id) DO UPDATE SET signing_secret=excluded.signing_secret,expires=excluded.expires,
cursor=CASE WHEN outbound_subscriptions.expires<=? THEN excluded.cursor ELSE outbound_subscriptions.cursor END,
next_attempt=0,attempt_count=0,generation=excluded.generation`, id, p.ID, eventCardActionable, card, callback, ciphertext, expires, cursor, generation, s.stamp()); e != nil {
		return out, e
	}
	if e = tx.Commit(); e != nil {
		return out, e
	}
	return eventSubscription{ID: id, Expires: expires}, nil
}

var errEventCallback = errors.New("callback verification failed")

func eventSubscriptionLimit(q cardQueryer, agent, id string, now int64) error {
	var count int
	if e := q.QueryRow("SELECT count(*) FROM outbound_subscriptions WHERE agent_id=? AND expires>? AND id<>?", agent, now, id).Scan(&count); e != nil {
		return e
	}
	if count >= outboundMaxSubscriptions {
		return ErrInvalid
	}
	return nil
}

func (s *Store) unsubscribeOutbound(p Principal, card, callback string) error {
	if _, e := callbackURL(callback); e != nil {
		return e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	// Revoked principals cannot reach MCP, but a narrowed card grant should
	// not prevent that same principal from stopping its own subscription.
	if p.Owner || p.ID == "" {
		return ErrScope
	}
	_, e := s.db.Exec("DELETE FROM outbound_subscriptions WHERE id=? AND agent_id=?", subscriptionID(p.ID, eventCardActionable, card, callback), p.ID)
	return e
}

func scanEventSubscription(row scanner) (eventSubscription, error) {
	var v eventSubscription
	e := row.Scan(&v.ID, &v.AgentID, &v.Name, &v.CardID, &v.URL, &v.Secret, &v.Expires, &v.Cursor, &v.NextAttempt, &v.Attempts, &v.Outcome, &v.Generation)
	return v, e
}

const outboundSubscriptionCols = "id,agent_id,name,card_id,callback_url,signing_secret,expires,cursor,next_attempt,attempt_count,last_outcome,generation"

func (s *Store) prepareOutbound(id string) (eventSubscription, outboundEvent, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	var ev outboundEvent
	sub, e := scanEventSubscription(s.db.QueryRow("SELECT "+outboundSubscriptionCols+" FROM outbound_subscriptions WHERE id=? AND expires>? AND next_attempt<=?", id, s.stamp(), s.stamp()))
	if e != nil {
		return sub, ev, e
	}
	p := Principal{ID: sub.AgentID}
	if e = subscriptionAuthorized(s.db, p, sub.CardID); e != nil {
		if errors.Is(e, ErrScope) || errors.Is(e, ErrNotFound) {
			_, e = s.db.Exec("DELETE FROM outbound_subscriptions WHERE id=? AND generation=?", sub.ID, sub.Generation)
			if e == nil {
				e = sql.ErrNoRows
			}
		}
		return sub, ev, e
	}
	e = s.db.QueryRow(`SELECT seq,id,card_id,card_revision,agent_id,name,reason,created FROM outbound_events
WHERE agent_id=? AND seq>? AND ( ?='' OR card_id=? ) ORDER BY seq LIMIT 1`, sub.AgentID, sub.Cursor, sub.CardID, sub.CardID).Scan(&ev.Seq, &ev.ID, &ev.CardID, &ev.Revision, &ev.AgentID, &ev.Name, &ev.Reason, &ev.Created)
	if e != nil {
		return sub, ev, e
	}
	agent, _, _, e := eligibleWakeAgent(s.db, ev.CardID)
	if e != nil && !errors.Is(e, sql.ErrNoRows) {
		return sub, ev, e
	}
	var newer bool
	if e = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM outbound_events WHERE agent_id=? AND card_id=? AND seq>?)", sub.AgentID, ev.CardID, ev.Seq).Scan(&newer); e != nil {
		return sub, ev, e
	}
	if agent != sub.AgentID || ev.Created < s.stamp()-outboundRetention.Milliseconds() || newer {
		_, e = s.db.Exec("UPDATE outbound_subscriptions SET cursor=?,last_outcome='stale',attempt_count=0,next_attempt=0 WHERE id=? AND generation=? AND cursor=?", ev.Seq, sub.ID, sub.Generation, sub.Cursor)
		if e == nil {
			e = sql.ErrNoRows
		}
		return sub, ev, e
	}
	sub.Secret, e = subscriptionCipher(s.db, sub.ID, sub.Secret, true)
	return sub, ev, e
}

func (s *Store) processOutboundEvents(ctx context.Context, send eventSender) error {
	// Only one local dispatcher at a time; no store lock is held during I/O.
	s.outboundMu.Lock()
	defer s.outboundMu.Unlock()
	s.mu.Lock()
	rows, e := s.db.Query("SELECT s.id FROM outbound_subscriptions s WHERE s.expires>? AND s.next_attempt<=? AND EXISTS (SELECT 1 FROM outbound_events e WHERE e.agent_id=s.agent_id AND e.seq>s.cursor AND (s.card_id='' OR e.card_id=s.card_id)) ORDER BY s.next_attempt,s.id LIMIT 32", s.stamp(), s.stamp())
	if e != nil {
		s.mu.Unlock()
		return e
	}
	var ids []string
	for rows.Next() {
		var id string
		if e = rows.Scan(&id); e != nil {
			rows.Close()
			s.mu.Unlock()
			return e
		}
		ids = append(ids, id)
	}
	e = rows.Err()
	rows.Close()
	s.mu.Unlock()
	if e != nil {
		return e
	}
	for _, id := range ids {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		sub, ev, e := s.prepareOutbound(id)
		if errors.Is(e, sql.ErrNoRows) {
			continue
		}
		if e != nil {
			return e
		}
		n := eventNotification{ID: ev.ID, Name: ev.Name, Timestamp: time.UnixMilli(ev.Created).UTC().Format(time.RFC3339Nano)}
		n.Data.CardID, n.Data.Revision, n.Data.Reason = ev.CardID, ev.Revision, ev.Reason
		body, e := json.Marshal(n)
		if e != nil {
			return e
		}
		_, deliveryErr := send(ctx, sub.URL, sub.ID, sub.Secret, body, ev.ID, s.now())
		s.mu.Lock()
		outcome, cursor, attempts, next := "delivered", ev.Seq, int64(0), s.stamp()+30000
		if deliveryErr != nil {
			outcome, cursor, attempts = "retry", sub.Cursor, sub.Attempts+1
			next = s.stamp() + (time.Duration(1<<min(attempts, 8)) * time.Minute).Milliseconds()
			if attempts >= outboundMaxAttempts {
				outcome, cursor, attempts = "delivery_failed", ev.Seq, 0
			}
		}
		_, e = s.db.Exec("UPDATE outbound_subscriptions SET cursor=?,attempt_count=?,next_attempt=?,last_outcome=? WHERE id=? AND generation=? AND cursor=?", cursor, attempts, next, outcome, sub.ID, sub.Generation, sub.Cursor)
		s.mu.Unlock()
		if e != nil {
			return e
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e = s.db.Exec("DELETE FROM outbound_events WHERE created<?", s.stamp()-outboundRetention.Milliseconds()); e != nil {
		return e
	}
	_, e = s.db.Exec(`DELETE FROM outbound_subscriptions WHERE expires<=?
OR NOT EXISTS (SELECT 1 FROM agents a LEFT JOIN oauth_grants g ON g.id=a.id WHERE a.id=outbound_subscriptions.agent_id AND a.revoked=0 AND COALESCE(g.scope=?,a.can_write))
OR (card_id<>'' AND NOT EXISTS(SELECT 1 FROM tags t JOIN agent_tags at ON at.tag=t.tag WHERE t.card_id=outbound_subscriptions.card_id AND at.agent_id=outbound_subscriptions.agent_id))`, s.stamp(), oauthScope)
	return e
}

// EventSubscriptionView intentionally omits the signing secret and callback
// URL/path (even a callback URL may contain sensitive credentials).
type EventSubscriptionView struct {
	ID            string `json:"id"`
	AgentID       string `json:"agent_id"`
	Name          string `json:"name"`
	CardID        string `json:"card_id,omitempty"`
	CallbackHost  string `json:"callback_host"`
	ExpiresMS     int64  `json:"expires_ms"`
	NextAttemptMS int64  `json:"next_attempt_ms,omitempty"`
	LastOutcome   string `json:"last_outcome,omitempty"`
}

func (s *Store) eventSubscriptions(p Principal) ([]EventSubscriptionView, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, e := s.db.Query("SELECT id,agent_id,name,card_id,callback_url,expires,next_attempt,last_outcome FROM outbound_subscriptions WHERE expires>? AND (? OR agent_id=?) ORDER BY id", s.stamp(), p.Owner, p.ID)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []EventSubscriptionView{}
	for rows.Next() {
		var v eventSubscription
		if e = rows.Scan(&v.ID, &v.AgentID, &v.Name, &v.CardID, &v.URL, &v.Expires, &v.NextAttempt, &v.Outcome); e != nil {
			return nil, e
		}
		endpoint, e := url.Parse(v.URL)
		if e != nil {
			return nil, e
		}
		out = append(out, EventSubscriptionView{v.ID, v.AgentID, v.Name, v.CardID, endpoint.Hostname(), v.Expires, v.NextAttempt, v.Outcome})
	}
	if e = rows.Err(); e != nil {
		return nil, e
	}
	return out, nil
}
func (s *Store) revokeEventSubscription(p Principal, id string) error {
	if !p.Owner {
		return ErrScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, e := s.db.Exec("DELETE FROM outbound_subscriptions WHERE id=?", id)
	return e
}

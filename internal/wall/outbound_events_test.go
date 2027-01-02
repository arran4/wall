package wall

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	wallDB "github.com/arran4/wall/internal/db"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func outboundCount(t *testing.T, s *Store, id string) int {
	t.Helper()
	var n int
	if e := s.db.QueryRow("SELECT count(*) FROM outbound_events WHERE card_id=?", id).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}
func outboundCard(t *testing.T, s *Store, p Principal, status string) Card {
	t.Helper()
	c := relationPut(t, s, "Receiver card", status, "project:outbound")
	c, e := s.SetAssignment(owner, c.ID, c.Revision, &CardAssignment{AgentID: p.ID, Tag: "project:outbound"}, false)
	if e != nil {
		t.Fatal(e)
	}
	return c
}
func TestOutboundContextualRuleAndNoFeedback(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "receiver", "project:outbound")
	target := outboundCard(t, s, a, "blocked")
	src := relationPut(t, s, "Prerequisite", "inbox", "project:outbound")
	text := `if
 - Source: Status(done)
 - Target: Status(blocked)
then
 - Target.SetStatus(inbox)
 - Target.SetNextActor(assigned_agent)
 - Target.EmitEvent("wall.card.actionable")`
	guard, targetGuard, action, e := parseRuleDSL(text)
	if e != nil || action.EmitEvent != eventCardActionable || !strings.Contains(formatRuleDSL(guard, targetGuard, action), "Target.EmitEvent") {
		t.Fatal(action, e)
	}
	if _, _, _, e = parseRuleDSL(strings.ReplaceAll(text, eventCardActionable, "https://attacker.example")); e == nil {
		t.Fatal("arbitrary callout accepted")
	}
	relationAdd(t, s, Relation{SourceID: src.ID, TargetID: target.ID, Condition: guard, TargetCondition: targetGuard, Action: action})
	done := "done"
	relationUpdate(t, s, owner, Update{ID: src.ID, Status: &done})
	target = relationGet(t, s, target.ID)
	if target.Status != "inbox" || target.NextActor != NextAssignedAgent || outboundCount(t, s, target.ID) != 1 {
		t.Fatal(target)
	}
	var recipient string
	var rev int64
	if e = s.db.QueryRow("SELECT agent_id,card_revision FROM outbound_events WHERE card_id=?", target.ID).Scan(&recipient, &rev); e != nil || recipient != a.ID || rev != target.Revision {
		t.Fatal(recipient, rev, e)
	}
	title := "Unrelated title edit"
	relationUpdate(t, s, owner, Update{ID: target.ID, Title: &title})
	if _, e = s.Append(a, target.ID, "Own progress", false, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(a, target.ID, "Own private note", true, nil); e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithMetadata(owner, target.ID, "Informational", false, nil, "info", PostMetadata{Kind: CommentInformation}); e != nil {
		t.Fatal(e)
	}
	if outboundCount(t, s, target.ID) != 1 {
		t.Fatal("feedback loop")
	}
	if _, e = s.Append(owner, target.ID, "New request", false, nil); e != nil {
		t.Fatal(e)
	}
	if outboundCount(t, s, target.ID) != 2 {
		t.Fatal("missing incoming reply")
	}
}

func TestOutboundSubscriptionDeliveryAndRevocation(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "receiver", "project:outbound")
	b, _ := agent(t, s, "other", "project:other")
	c := outboundCard(t, s, a, "blocked")
	secret := base64.StdEncoding.EncodeToString([]byte(strings.Repeat("k", 32)))
	callback := "https://callback.example.com/receiver"
	var deliveries []eventNotification
	fail := false
	send := func(_ context.Context, url, id string, key, body []byte, eventID string, stamp time.Time) ([]byte, error) {
		if url != callback || id == "" || len(key) != 32 {
			t.Fatal("bad delivery scope")
		}
		req := httptest.NewRequest(http.MethodPost, url, nil)
		standardWebhookHeaders(req, id, eventID, key, body, stamp)
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(eventID + "." + req.Header.Get("webhook-timestamp") + "."))
		mac.Write(body)
		if req.Header.Get("webhook-signature") != "v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)) {
			t.Fatal("signature")
		}
		var x struct{ Type, Challenge string }
		if e := json.Unmarshal(body, &x); e != nil {
			t.Fatal(e)
		}
		if x.Type == "verification" {
			return json.Marshal(map[string]string{"challenge": x.Challenge})
		}
		var n eventNotification
		if e := json.Unmarshal(body, &n); e != nil {
			t.Fatal(e)
		}
		deliveries = append(deliveries, n)
		if fail {
			return nil, errors.New("fixture network failure")
		}
		return []byte("{}"), nil
	}
	if _, e := s.subscribeOutbound(context.Background(), b, c.ID, callback, "whsec_"+secret, send); !errors.Is(e, ErrNotFound) {
		t.Fatal("inaccessible card", e)
	}
	sub, e := s.subscribeOutbound(context.Background(), a, c.ID, callback, "whsec_"+secret, send)
	if e != nil {
		t.Fatal(e)
	}
	refreshed, e := s.subscribeOutbound(context.Background(), a, c.ID, callback, "whsec_"+secret, send)
	if e != nil || sub.ID != refreshed.ID {
		t.Fatal(sub, refreshed, e)
	}
	var saved []byte
	if e = s.db.QueryRow("SELECT signing_secret FROM outbound_subscriptions WHERE id=?", sub.ID).Scan(&saved); e != nil || strings.Contains(string(saved), strings.Repeat("k", 32)) {
		t.Fatal("plaintext secret saved", e)
	}
	inbox, next := "inbox", NextAssignedAgent
	c = relationUpdate(t, s, owner, Update{ID: c.ID, Status: &inbox, NextActor: &next, ExpectedRevision: &c.Revision, EventID: "route-event"})
	fail = true
	if e = s.processOutboundEvents(context.Background(), send); e != nil {
		t.Fatal(e)
	}
	if len(deliveries) != 1 || deliveries[0].Data.CardID != c.ID {
		t.Fatal(deliveries)
	}
	*now = now.Add(3 * time.Minute)
	fail = false
	if e = s.processOutboundEvents(context.Background(), send); e != nil {
		t.Fatal(e)
	}
	if len(deliveries) != 2 || deliveries[0].ID != deliveries[1].ID {
		t.Fatal("retry ID changed", deliveries)
	}
	// A new agent reply does not wake itself, and blocked/stale events do not deliver.
	if _, e = s.Append(owner, c.ID, "Incoming", false, nil); e != nil {
		t.Fatal(e)
	}
	blocked := "blocked"
	c = relationUpdate(t, s, owner, Update{ID: c.ID, Status: &blocked, StatusReason: "waiting"})
	*now = now.Add(time.Minute)
	if e = s.processOutboundEvents(context.Background(), send); e != nil || len(deliveries) != 2 {
		t.Fatal("stale delivery", deliveries, e)
	}
	c = relationUpdate(t, s, owner, Update{ID: c.ID, Status: &inbox})
	if e = s.Revoke(a.ID); e != nil {
		t.Fatal(e)
	}
	*now = now.Add(time.Minute)
	if e = s.processOutboundEvents(context.Background(), send); e != nil || len(deliveries) != 2 {
		t.Fatal("revoked delivery", deliveries, e)
	}
	var count int
	if e = s.db.QueryRow("SELECT count(*) FROM outbound_subscriptions WHERE id=?", sub.ID).Scan(&count); e != nil || count != 0 {
		t.Fatal("revoked subscription retained", count, e)
	}
}

func TestOutboundCallbackValidation(t *testing.T) {
	for _, value := range []string{"http://example.com", "https://localhost/x", "https://127.0.0.1/x", "https://[::1]/x", "https://user:password@example.com", "https://example.com:8443", "https://100.64.1.1", "https://192.168.1.1"} {
		if _, e := callbackURL(value); e == nil {
			t.Fatal("accepted", value)
		}
	}
	for _, value := range []string{"::ffff:127.0.0.1", "169.254.169.254", "100.64.0.1", "10.0.0.1", "2001:db8::1", "64:ff9b::a00:1", "::"} {
		if publicCallbackIP(netip.MustParseAddr(value)) {
			t.Fatal("non-public accepted", value)
		}
	}
	if !publicCallbackIP(netip.MustParseAddr("1.1.1.1")) {
		t.Fatal("public rejected")
	}
}

func TestOutboundMCPDiscovery(t *testing.T) {
	s, _ := newStore(t)
	if e := s.BootstrapAccount("synthetic-owner", "synthetic-password-123"); e != nil {
		t.Fatal(e)
	}
	_, tok := agent(t, s, "receiver", "project:outbound")
	_, read, e := s.AddAgent("reader", []string{"project:outbound"}, false)
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewUnstartedServer(nil)
	base := "http://" + server.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	server.Config.Handler = app.Handler()
	server.Start()
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	connect := func(token string) *mcp.ClientSession {
		client := mcp.NewClient(&mcp.Implementation{Name: "events-fixture", Version: "1"}, nil)
		if e := mcp.AddSendingCustomMethod[*eventsListArgs, *eventsListResult](client, "events/list"); e != nil {
			t.Fatal(e)
		}
		session, e := client.Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { session.Close() })
		return session
	}
	session := connect(tok)
	if _, ok := session.InitializeResult().Capabilities.Extensions[mcpEventsExtension]; !ok {
		t.Fatal("missing extension")
	}
	list, e := mcp.CallCustomMethod[*eventsListArgs, *eventsListResult](ctx, session, "events/list", &eventsListArgs{})
	if e != nil || len(list.Events) != 1 || list.Events[0].Name != eventCardActionable {
		t.Fatal(list, e)
	}
	readonly := connect(read)
	if _, ok := readonly.InitializeResult().Capabilities.Extensions[mcpEventsExtension]; ok {
		t.Fatal("read-only advertised writable queue event")
	}
}

func TestOutboundEmitOnlyAndMigrationNoReplay(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "receiver", "project:outbound")
	c := outboundCard(t, s, a, "inbox")
	next := NextAssignedAgent
	c = relationUpdate(t, s, owner, Update{ID: c.ID, NextActor: &next, ExpectedRevision: &c.Revision, EventID: "initial-route"})
	before := outboundCount(t, s, c.ID)
	// Recreate the additive migration on a pre-existing populated database
	// (drop only the new experimental tables in this isolated fixture).
	if _, e := s.db.Exec("DROP TABLE outbound_subscriptions; DROP TABLE outbound_events; DROP TABLE agent_wake_state"); e != nil {
		t.Fatal(e)
	}
	all, e := wallDB.Migrations()
	if e != nil {
		t.Fatal(e)
	}
	raw, e := fs.ReadFile(all, "00057_outbound_events.sql")
	if e != nil {
		t.Fatal(e)
	}
	up, _, _ := strings.Cut(string(raw), "-- +goose Down")
	if _, e = s.db.Exec(up); e != nil {
		t.Fatal(e)
	}
	if outboundCount(t, s, c.ID) != 0 || before != 1 {
		t.Fatal("migration replayed")
	}
	title := "No new work"
	c = relationUpdate(t, s, owner, Update{ID: c.ID, Title: &title})
	if outboundCount(t, s, c.ID) != 0 {
		t.Fatal("baseline missing")
	}
	source := relationPut(t, s, "Further trigger", "inbox", "project:outbound")
	rule := relationAdd(t, s, Relation{SourceID: source.ID, TargetID: c.ID, Condition: Condition{Status: "done"}, Action: RelationAction{EmitEvent: eventCardActionable}, Invalidation: &RelationInvalidation{AppliedLimit: 1}})
	done := "done"
	relationUpdate(t, s, owner, Update{ID: source.ID, Status: &done})
	if outboundCount(t, s, c.ID) != 1 {
		t.Fatal("explicit emission missing")
	}
	got := invalidationView(t, s, c.ID, rule.ID)
	if got.AppliedCount == nil || *got.AppliedCount != 1 || got.Enabled {
		t.Fatal("application count/expiry", got)
	}
}

func TestOutboundMCPSubscribeLifecycle(t *testing.T) {
	s, _ := newStore(t)
	if e := s.BootstrapAccount("synthetic-owner", "synthetic-password-123"); e != nil {
		t.Fatal(e)
	}
	p, _ := agent(t, s, "receiver", "project:outbound")
	app, e := NewApp(s, Config{BaseURL: "https://wall.example.com", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	server := app.mcpServer(p, true)
	// Inject the fake verified receiver only for this isolated real MCP
	// transport test; never bypass the production endpoint validation.
	app.registerOutboundEvents(server, p, func(_ context.Context, _ string, _ string, _ []byte, body []byte, _ string, _ time.Time) ([]byte, error) {
		var data struct{ Challenge string }
		if e := json.Unmarshal(body, &data); e != nil {
			return nil, e
		}
		return json.Marshal(map[string]string{"challenge": data.Challenge})
	})
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	srvT, clientT := mcp.NewInMemoryTransports()
	ss, e := server.Connect(ctx, srvT, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer ss.Close()
	client := mcp.NewClient(&mcp.Implementation{Name: "events-fixture", Version: "1"}, nil)
	if e = mcp.AddSendingCustomMethod[*eventSubscriptionArgs, *eventSubscriptionResult](client, "events/subscribe"); e != nil {
		t.Fatal(e)
	}
	if e = mcp.AddSendingCustomMethod[*eventSubscriptionArgs, *eventUnsubscribeResult](client, "events/unsubscribe"); e != nil {
		t.Fatal(e)
	}
	cs, e := client.Connect(ctx, clientT, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer cs.Close()
	in := &eventSubscriptionArgs{Name: eventCardActionable, Arguments: map[string]json.RawMessage{}}
	in.Delivery.Mode, in.Delivery.URL, in.Delivery.Secret = "webhook", "https://callback.example.com/private-path", "whsec_"+base64.StdEncoding.EncodeToString([]byte(strings.Repeat("s", 32)))
	res, e := mcp.CallCustomMethod[*eventSubscriptionArgs, *eventSubscriptionResult](ctx, cs, "events/subscribe", in)
	if e != nil || res.ID == "" || res.Cursor != nil || res.RefreshBefore == "" {
		t.Fatal(res, e)
	}
	visible, e := s.eventSubscriptions(owner)
	if e != nil || len(visible) != 1 || visible[0].ID != res.ID || visible[0].CallbackHost != "callback.example.com" {
		t.Fatal(visible, e)
	}
	visibleJSON, _ := json.Marshal(visible)
	if strings.Contains(string(visibleJSON), "private-path") || strings.Contains(string(visibleJSON), "whsec_") {
		t.Fatal("secret metadata exposed")
	}
	in.Delivery.Secret = ""
	if _, e = mcp.CallCustomMethod[*eventSubscriptionArgs, *eventUnsubscribeResult](ctx, cs, "events/unsubscribe", in); e != nil {
		t.Fatal(e)
	}
	if _, e = mcp.CallCustomMethod[*eventSubscriptionArgs, *eventUnsubscribeResult](ctx, cs, "events/unsubscribe", in); e != nil {
		t.Fatal("non-idempotent unsubscribe", e)
	}
	visible, e = s.eventSubscriptions(owner)
	if e != nil || len(visible) != 0 {
		t.Fatal(visible, e)
	}
}

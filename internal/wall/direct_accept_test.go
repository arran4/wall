package wall

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestDirectAcceptLegacyAndConcurrentClaim(t *testing.T) {
	s, _ := newStore(t)
	a, _ := agent(t, s, "a", "project:accept")
	b, _ := agent(t, s, "b", "project:accept")
	outsider, _ := agent(t, s, "out", "project:out")
	card := relationPut(t, s, "direct", "inbox", "project:accept")
	stale := DirectAcceptInput{card.ID, card.Revision + 1, "wrong"}
	if _, e := s.AcceptCard(a, stale); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if _, e := s.AcceptCard(outsider, DirectAcceptInput{card.ID, card.Revision, "foreign"}); e == nil {
		t.Fatal("wrong exact grant accepted")
	}
	type result struct {
		p   Principal
		in  DirectAcceptInput
		out DirectAcceptReceipt
		err error
	}
	results := make(chan result, 2)
	start := make(chan struct{})
	for _, p := range []Principal{a, b} {
		go func(p Principal) {
			<-start
			in := DirectAcceptInput{card.ID, card.Revision, "accept-" + p.ID}
			out, e := s.AcceptCard(p, in)
			results <- result{p, in, out, e}
		}(p)
	}
	close(start)
	first, second := <-results, <-results
	if first.err != nil {
		first, second = second, first
	}
	if first.err != nil || !first.out.CurrentOwnership || !first.out.Queued || second.err == nil {
		t.Fatal(first, second)
	}
	c := relationGet(t, s, card.ID)
	if c.Assignment == nil || c.Assignment.AgentID != first.p.ID || c.NextActor != NextAssignedAgent || len(c.Tags) != 1 || c.Revision != card.Revision+1 {
		t.Fatal(c)
	}
	q, e := s.List(first.p, Filter{Status: "all", Search: "ActionFor(me)"})
	if e != nil || len(q.Cards) != 1 || q.Cards[0].ID != card.ID {
		t.Fatal(q, e)
	}
	if _, e = s.AcceptCard(second.p, DirectAcceptInput{card.ID, c.Revision, "steal"}); !errors.Is(e, ErrScope) {
		t.Fatal("peer takeover", e)
	}
	retry, e := s.AcceptCard(first.p, first.in)
	if e != nil || !retry.Replayed || !retry.CurrentOwnership || retry.AcceptedRevision != first.out.AcceptedRevision {
		t.Fatal(retry, e)
	}
	if _, e = s.SetAssignment(owner, c.ID, c.Revision, &CardAssignment{AgentID: second.p.ID, Tag: "project:accept"}, false); e != nil {
		t.Fatal(e)
	}
	retry, e = s.AcceptCard(first.p, first.in)
	if e != nil || retry.CurrentOwnership || retry.Queued || retry.Card.Assignment != nil {
		t.Fatal(retry, e)
	}
}

func TestDirectAcceptPreservesPendingOwnerAndOffer(t *testing.T) {
	s, now := newStore(t)
	a, _ := agent(t, s, "a", "project:accept")
	b, _ := agent(t, s, "b", "project:accept")
	c := relationPut(t, s, "owner still needed", "inbox", "project:accept")
	post, e := s.AppendEventWithMetadata(a, c.ID, "Owner must verify this", false, nil, "question", PostMetadata{Kind: CommentAction, OwnerAttention: true})
	if e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	out, e := s.AcceptCard(a, DirectAcceptInput{c.ID, c.Revision, "accept-pending"})
	if e != nil || !out.CurrentOwnership || out.Queued || out.OwnerActionsPending != 1 || out.Card.NextActor != NextOwner {
		t.Fatal(out, e)
	}
	c = relationGet(t, s, c.ID)
	if !c.OwnerAttention || c.OpenActions != 1 || c.NextActor != NextOwner {
		t.Fatal(c)
	}
	if e = s.SetPostDoneWithEvidence(a, c.ID, post.ID, true, "Actual owner result verified"); e != nil {
		t.Fatal(e)
	}
	c = relationGet(t, s, c.ID)
	out, e = s.AcceptCard(a, DirectAcceptInput{c.ID, c.Revision, "accept-after-proof"})
	if e != nil || !out.Queued || out.OwnerActionsPending != 0 {
		t.Fatal(out, e)
	}
	c = relationGet(t, s, c.ID)
	if !c.OwnerAttention {
		t.Fatal("attention changed by acceptance")
	}
	offered := relationPut(t, s, "offered", "inbox", "project:accept")
	if _, e = s.appendBrowserReply(offered.ID, "Any agent", "offer", PostMetadata{Kind: CommentInformation, ReplyDisposition: ReplyQueueAgent, ReplyAgent: firstAvailableAgent, ExpectedRevision: &offered.Revision}, nil, DefaultAttachmentLimits()); e != nil {
		t.Fatal(e)
	}
	offered = relationGet(t, s, offered.ID)
	if _, e = s.AcceptCard(a, DirectAcceptInput{offered.ID, offered.Revision, "skip-offer"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	if r, e := s.ClaimCard(b, ClaimCardInput{offered.ID, offered.Revision, "offer-claim"}); e != nil || !r.CurrentOwnership {
		t.Fatal(r, e)
	}
	planned := relationPut(t, s, "planned", "planned", "project:accept")
	if _, e = s.AcceptCard(a, DirectAcceptInput{planned.ID, planned.Revision, "planned"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	timer := relationPut(t, s, "timer", "inbox", "project:accept")
	scheduled, e := s.ScheduleCard(a, ScheduleInput{CardID: timer.ID, ExpectedRevision: timer.Revision, EventID: "timer", DueMS: now.Add(time.Hour).UnixMilli(), Action: RelationAction{Status: "inbox", NextActor: NextOwner}})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AcceptCard(a, DirectAcceptInput{timer.ID, scheduled.Card.Revision, "timer-accept"}); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
}

func TestDirectAcceptMCPTool(t *testing.T) {
	s, _ := newStore(t)
	if e := s.BootstrapAccount("synthetic-owner", "synthetic-password-123"); e != nil {
		t.Fatal(e)
	}
	a, tok := agent(t, s, "a", "project:accept")
	_, read, e := s.AddAgent("reader", []string{"project:accept"}, false)
	if e != nil {
		t.Fatal(e)
	}
	c := relationPut(t, s, "direct", "inbox", "project:accept")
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
		t.Helper()
		session, e := mcp.NewClient(&mcp.Implementation{Name: "accept", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { session.Close() })
		return session
	}
	input := DirectAcceptInput{c.ID, c.Revision, "direct-mcp"}
	if r, e := connect(read).CallTool(ctx, &mcp.CallToolParams{Name: "wall_accept_card", Arguments: input}); e == nil && r != nil && !r.IsError {
		t.Fatal("read-only accepted", r)
	}
	client := connect(tok)
	r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_accept_card", Arguments: input})
	if e != nil || r.IsError {
		t.Fatal(r, e)
	}
	data, e := json.Marshal(r.StructuredContent)
	if e != nil {
		t.Fatal(e)
	}
	var out DirectAcceptReceipt
	if e = json.Unmarshal(data, &out); e != nil || !out.Queued || out.Card.Assignment == nil || out.Card.Assignment.AgentID != a.ID || out.Card.URL != base+"/cards/"+c.ID {
		t.Fatal(out, e)
	}
	if e = s.Revoke(a.ID); e != nil {
		t.Fatal(e)
	}
	if r, e = client.CallTool(ctx, &mcp.CallToolParams{Name: "wall_accept_card", Arguments: input}); e == nil && r != nil && !r.IsError {
		t.Fatal("revoked replay accepted", r)
	}
}

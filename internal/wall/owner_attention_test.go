package wall

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestOwnerAttentionIsIndependentOfRoutingAndRead(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-password"); e != nil {
		t.Fatal(e)
	}
	p, token := agent(t, s, "writer", "project:notice")
	peer, _ := agent(t, s, "peer", "project:notice")
	c, e := s.PutWithInitialPostKind(p, Put{Title: "Closing notice", Namespace: "project:notice", ExternalID: "notice", Tags: []string{"project:notice"}, NextActor: NextAssignedAgent}, "Agent work", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	done := "done"
	c, e = s.Update(p, Update{ID: c.ID, Status: &done})
	if e != nil {
		t.Fatal(e)
	}
	other, e := s.Put(owner, Put{Title: "Owner action", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	appServer := httptest.NewUnstartedServer(nil)
	base := "http://" + appServer.Listener.Addr().String()
	app, e := NewApp(s, Config{BaseURL: base})
	if e != nil {
		t.Fatal(e)
	}
	appServer.Config.Handler = app.Handler()
	appServer.Start()
	defer appServer.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	client, e := mcp.NewClient(&mcp.Implementation{Name: "notice-test", Version: "1"}, nil).Connect(ctx, &mcp.StreamableClientTransport{Endpoint: base + "/mcp", HTTPClient: &http.Client{Transport: bearerTransport{token}}, DisableStandaloneSSE: true}, nil)
	if e != nil {
		t.Fatal(e)
	}
	defer client.Close()
	call := func(name string, args map[string]any, fail bool) *mcp.CallToolResult {
		t.Helper()
		r, e := client.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
		if fail {
			if e == nil && (r == nil || !r.IsError) {
				t.Fatal(name, "expected rejection", r)
			}
			return r
		}
		if e != nil || r.IsError {
			t.Fatal(name, r, e)
		}
		return r
	}
	appendPost := func(body, event string, attention bool) Post {
		t.Helper()
		r := call("wall_append_post", map[string]any{"id": c.ID, "kind": "information", "body": body, "event_id": event, "owner_attention": attention}, false)
		b, e := json.Marshal(r.StructuredContent)
		if e != nil {
			t.Fatal(e)
		}
		var post Post
		if e = json.Unmarshal(b, &post); e != nil {
			t.Fatal(e)
		}
		return post
	}
	inbox, e := queueViewSearch("inbox", "")
	if e != nil {
		t.Fatal(e)
	}
	check := func(q string, want ...string) {
		t.Helper()
		page, e := s.List(owner, Filter{Status: "all", Search: q})
		if e != nil || len(page.Cards) != len(want) {
			t.Fatal(q, page, e)
		}
		for _, id := range want {
			found := false
			for _, v := range page.Cards {
				found = found || v.ID == id
			}
			if !found {
				t.Fatal(q, id, page)
			}
		}
	}
	ordinary := appendPost("Routine closing report", "ordinary", false)
	check(inbox, other.ID)
	check("New()", c.ID)
	check("AttentionFor(owner)")
	directed := appendPost("Closing report owner needs to see", "directed", true)
	if !directed.OwnerAttention || directed.Done || directed.CardStatus != "done" || directed.NextActor != NextNone || directed.ID == ordinary.ID {
		t.Fatal(directed)
	}
	// Exact retry returns original notice. Changing attention is a conflict.
	retry := appendPost("Closing report owner needs to see", "directed", true)
	if retry.ID != directed.ID {
		t.Fatal(retry)
	}
	call("wall_append_post", map[string]any{"id": c.ID, "kind": "information", "body": "Closing report owner needs to see", "event_id": "directed", "owner_attention": false}, true)
	call("wall_append_post", map[string]any{"id": c.ID, "kind": "information", "body": "Private", "event_id": "private", "owner_attention": true, "agent_note": true}, true)
	call("wall_list_cards", map[string]any{"status": "all", "search": "AttentionFor(owner)"}, true)
	check(inbox, other.ID)
	closedUnread, e := queueViewSearch("completed-unread", "")
	if e != nil {
		t.Fatal(e)
	}
	check(closedUnread, c.ID)
	check("ActionFor(owner)", other.ID)
	check("AttentionFor(owner)", c.ID)
	ownerView, e := s.Get(owner, c.ID, 0, 100)
	if e != nil || !ownerView.Card.OwnerAttention {
		t.Fatal(ownerView, e)
	}
	for _, principal := range []Principal{p, peer} {
		thread, e := s.Get(principal, c.ID, 0, 100)
		if e != nil || thread.Card.OwnerAttention || !thread.Posts[len(thread.Posts)-1].OwnerAttention {
			t.Fatal(thread, e)
		}
	}
	// A newer notice arriving after the observed snapshot survives acknowledgment.
	newer := appendPost("New directed notice", "newer", true)
	if e = s.MarkOpened(owner, c.ID, ownerView.ReadThrough, ownerView.AttentionPosts); e != nil {
		t.Fatal(e)
	}
	check("AttentionFor(owner)", c.ID)
	ackNoticePage(t, s, c.ID, 0, ownerView.AttentionPosts)
	check("AttentionFor(owner)", c.ID)
	if e = s.MarkOpened(owner, c.ID, newer.ID, []int64{newer.ID}); e != nil {
		t.Fatal(e)
	}
	check("AttentionFor(owner)", c.ID)
	ackNoticePage(t, s, c.ID, 0, []int64{newer.ID})
	check("AttentionFor(owner)")
	check(inbox, other.ID)
	if e = s.MarkUnread(owner, c.ID); e != nil {
		t.Fatal(e)
	}
	check("New()", c.ID)
	check("AttentionFor(owner)")
	after := appendPost("Another routine status", "routine-2", false)
	check(inbox, other.ID)
	check("AttentionFor(owner)")
	if after.OwnerAttention {
		t.Fatal(after)
	}
	// Agent read acknowledgment never modifies the private owner waterline.
	final := appendPost("Fresh notice", "fresh", true)
	if e = s.MarkRead(p, c.ID, final.ID); e != nil {
		t.Fatal(e)
	}
	check("AttentionFor(owner)", c.ID)
	ownerToken, _, e := s.Login("synthetic-password")
	if e != nil {
		t.Fatal(e)
	}
	r := httptest.NewRequest("GET", base+"/", nil)
	r.AddCookie(&http.Cookie{Name: "wall_session", Value: ownerToken})
	w := httptest.NewRecorder()
	app.Handler().ServeHTTP(w, r)
	if w.Code != 200 || strings.Contains(w.Body.String(), "Closing notice") || !strings.Contains(w.Body.String(), "Owner action") {
		t.Fatal(w.Code, w.Body.String())
	}
	// The same closed notice remains visible by its dedicated preset and explicit attention query.
	for _, q := range []string{closedUnread, "AttentionFor(owner)"} {
		request := httptest.NewRequest("GET", base+queueSearchURL(q), nil)
		request.AddCookie(&http.Cookie{Name: "wall_session", Value: ownerToken})
		response := httptest.NewRecorder()
		app.Handler().ServeHTTP(response, request)
		if response.Code != 200 || !strings.Contains(response.Body.String(), "Closing notice") || !strings.Contains(response.Body.String(), "Directed unread owner notice") {
			t.Fatal(response.Code, response.Body.String())
		}
	}
	// Evidence, reference and relationship tabs render the card header but not
	// the actual notice. They must not send an acknowledgment for hidden posts.
	for _, tab := range []string{"reference", "evidence", "relationships", "discussion"} {
		req := httptest.NewRequest("GET", base+"/cards/"+c.ID+"?tab="+tab, nil)
		req.AddCookie(&http.Cookie{Name: "wall_session", Value: ownerToken})
		res := httptest.NewRecorder()
		app.Handler().ServeHTTP(res, req)
		expected := ""
		if tab == "discussion" {
			expected = strconv.FormatInt(final.ID, 10)
		}
		if res.Code != 200 || !strings.Contains(res.Body.String(), `data-attention-posts="`+expected+`"`) {
			t.Fatalf("tab %s exposed wrong notice waterline: %d", tab, res.Code)
		}
	}
	check("AttentionFor(owner)", c.ID)

	// A directed notice on a still-open, agent-routed card belongs in Inbox.
	open, e := s.PutWithInitialPostKind(p, Put{Title: "Open notice", Namespace: "project:notice", ExternalID: "open", Tags: []string{"project:notice"}, NextActor: NextAssignedAgent}, "Agent working", CommentInformation)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.AppendEventWithMetadata(p, open.ID, "Directed open notice", false, nil, "open-notice", PostMetadata{Kind: CommentInformation, OwnerAttention: true}); e != nil {
		t.Fatal(e)
	}
	check(inbox, other.ID, open.ID)
	check(closedUnread, c.ID)
	check("AttentionFor(owner)", open.ID, c.ID)
}

func TestOwnerAttentionDeepLinkDoesNotAcknowledgeUnrenderedPage(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "writer", "project:attention")
	c := relationPut(t, s, "Paged notice", "blocked", "project:attention")
	notice := func(body string) Post {
		t.Helper()
		post, e := s.AppendEventWithMetadata(p, c.ID, body, false, nil, body, PostMetadata{Kind: CommentInformation, OwnerAttention: true})
		if e != nil {
			t.Fatal(e)
		}
		return post
	}
	first, second, third := notice("one"), notice("two"), notice("three")
	page, e := s.Get(owner, c.ID, second.ID-1, 1)
	if e != nil || len(page.AttentionPosts) != 1 || page.AttentionPosts[0] != second.ID {
		t.Fatal(page, e)
	}
	if e = s.MarkOpened(owner, c.ID, page.ReadThrough, page.AttentionPosts); e != nil {
		t.Fatal(e)
	}
	ackNoticePage(t, s, c.ID, second.ID-1, page.AttentionPosts)
	page, e = s.Get(owner, c.ID, 0, 1)
	if e != nil || !page.Card.OwnerAttention || len(page.AttentionPosts) != 1 || page.AttentionPosts[0] != first.ID || page.Card.OwnerAttentionPostURL != postURL(c.ID, first.ID) {
		t.Fatal(page, e)
	}
	if e = s.MarkReadThrough(owner, c.ID, third.ID); e != nil {
		t.Fatal(e)
	}
	page, e = s.Get(owner, c.ID, 0, 1)
	if e != nil || !page.Card.OwnerAttention || page.Card.Unread {
		t.Fatal(page, e)
	}
	if e = s.MarkOpened(owner, c.ID, page.ReadThrough, page.AttentionPosts); e != nil {
		t.Fatal(e)
	}
	ackNoticePage(t, s, c.ID, 0, page.AttentionPosts)
	page, e = s.Get(owner, c.ID, third.ID-1, 1)
	if e != nil || len(page.AttentionPosts) != 1 || page.AttentionPosts[0] != third.ID || page.Card.OwnerAttentionPostURL != postURL(c.ID, third.ID) {
		t.Fatal(page, e)
	}
	if e = s.MarkOpened(owner, c.ID, page.ReadThrough, page.AttentionPosts); e != nil {
		t.Fatal(e)
	}
	ackNoticePage(t, s, c.ID, third.ID-1, page.AttentionPosts)
	if e = s.MarkUnread(owner, c.ID); e != nil {
		t.Fatal(e)
	}
	page, e = s.Get(owner, c.ID, 0, 10)
	if e != nil || page.Card.OwnerAttention || !page.Card.Unread {
		t.Fatal(page, e)
	}
}

func ackNoticePage(t *testing.T, s *Store, id string, after int64, ids []int64) {
	t.Helper()
	page, e := s.Get(owner, id, after, 100)
	if e != nil {
		t.Fatal(e)
	}
	_, e = s.applyOptionDisposition(id, "ack-"+strconv.FormatInt(ids[0], 10), optionDispositionInput{Revision: page.Card.Revision, Disposition: ReplyUnchanged, Navigation: navStay, NoticeIDs: ids, PageAfter: after})
	if e != nil {
		t.Fatal(e)
	}
}

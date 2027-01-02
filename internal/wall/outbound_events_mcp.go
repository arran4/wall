package wall

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const mcpEventsExtension = "io.modelcontextprotocol/events"

type eventsListArgs struct{ mcp.ParamsBase }
type eventsListResult struct {
	mcp.ResultBase
	Events []eventDefinition `json:"events"`
}
type eventDefinition struct {
	Name          string         `json:"name"`
	Description   string         `json:"description"`
	Delivery      []string       `json:"delivery"`
	InputSchema   map[string]any `json:"inputSchema"`
	PayloadSchema map[string]any `json:"payloadSchema"`
}
type eventSubscriptionArgs struct {
	mcp.ParamsBase
	Name      string                     `json:"name"`
	Arguments map[string]json.RawMessage `json:"arguments"`
	Delivery  struct {
		Mode   string `json:"mode"`
		URL    string `json:"url"`
		Secret string `json:"secret,omitempty"`
	} `json:"delivery"`
	Cursor *string `json:"cursor"`
}
type eventSubscriptionResult struct {
	mcp.ResultBase
	ID            string  `json:"id"`
	RefreshBefore string  `json:"refreshBefore"`
	Cursor        *string `json:"cursor"`
	Truncated     bool    `json:"truncated"`
}
type eventUnsubscribeResult struct{ mcp.ResultBase }

func eventCatalog() []eventDefinition {
	return []eventDefinition{{
		Name: eventCardActionable, Description: "A card became actionable for the authenticated agent, or received a relevant incoming reply. Re-check the current queue and normal claim/assignment before acting.",
		Delivery:    []string{"webhook"},
		InputSchema: map[string]any{"type": "object", "properties": map[string]any{"card_id": map[string]any{"type": "string", "description": "Optional scoped card ID; omit to monitor your own actionable queue."}}, "additionalProperties": false},
		PayloadSchema: map[string]any{"type": "object", "properties": map[string]any{
			"card_id": map[string]any{"type": "string"}, "revision": map[string]any{"type": "integer"}, "reason": map[string]any{"type": "string", "enum": []string{"queue_transition", "reply", "rule"}},
		}, "required": []string{"card_id", "revision", "reason"}, "additionalProperties": false},
	}}
}

func parseEventSubscription(in *eventSubscriptionArgs) (string, error) {
	if in == nil || in.Name != eventCardActionable || in.Delivery.Mode != "webhook" || in.Cursor != nil || len(in.Arguments) > 1 {
		return "", ErrInvalid
	}
	var card string
	for key, value := range in.Arguments {
		if key != "card_id" || json.Unmarshal(value, &card) != nil || card == "" || len(card) > 128 {
			return "", ErrInvalid
		}
	}
	return card, nil
}
func eventRPCError(e error) error {
	if errors.Is(e, errEventCallback) {
		return &jsonrpc.Error{Code: -32015, Message: "Callback verification failed"}
	}
	if errors.Is(e, ErrScope) || errors.Is(e, ErrNotFound) {
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Event subscription unavailable for this scope"}
	}
	if errors.Is(e, ErrInvalid) {
		return &jsonrpc.Error{Code: jsonrpc.CodeInvalidParams, Message: "Invalid event subscription arguments"}
	}
	return &jsonrpc.Error{Code: jsonrpc.CodeInternalError, Message: "Event subscription storage unavailable"}
}

func (a *App) registerOutboundEvents(srv *mcp.Server, p Principal, send eventSender) {
	// Custom methods use the SDK's authenticated transport and advertised
	// extension capability rather than pretending they are ordinary tools.
	must := func(e error) {
		if e != nil {
			panic(e)
		}
	}
	must(mcp.AddReceivingCustomMethod(srv, "events/list", func(_ context.Context, _ *mcp.ServerSession, _ *eventsListArgs) (*eventsListResult, error) {
		return &eventsListResult{Events: eventCatalog()}, nil
	}))
	must(mcp.AddReceivingCustomMethod(srv, "events/subscribe", func(ctx context.Context, _ *mcp.ServerSession, in *eventSubscriptionArgs) (*eventSubscriptionResult, error) {
		card, e := parseEventSubscription(in)
		if e != nil {
			return nil, eventRPCError(e)
		}
		v, e := a.store.subscribeOutbound(ctx, p, card, in.Delivery.URL, in.Delivery.Secret, send)
		if e != nil {
			return nil, eventRPCError(e)
		}
		return &eventSubscriptionResult{ID: v.ID, RefreshBefore: time.UnixMilli(v.Expires).UTC().Format(time.RFC3339Nano)}, nil
	}))
	must(mcp.AddReceivingCustomMethod(srv, "events/unsubscribe", func(_ context.Context, _ *mcp.ServerSession, in *eventSubscriptionArgs) (*eventUnsubscribeResult, error) {
		card, e := parseEventSubscription(in)
		if e != nil {
			return nil, eventRPCError(e)
		}
		if e = a.store.unsubscribeOutbound(p, card, in.Delivery.URL); e != nil {
			return nil, eventRPCError(e)
		}
		return &eventUnsubscribeResult{}, nil
	}))
}

// A separate worker avoids delaying the existing due timer processor when an
// external callback is slow. No subscription means no outbound network I/O.
func (i *Installation) RunOutboundEvents(ctx context.Context) {
	tick := time.NewTicker(5 * time.Second)
	defer tick.Stop()
	for {
		i.mu.Lock()
		boundary := i.boundary
		i.mu.Unlock()
		for a := range boundary.handlers {
			if e := a.store.processOutboundEvents(ctx, sendOutboundEvent); e != nil && ctx.Err() == nil {
				slog.Warn("Outbound event processing failed")
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}

// The published OpenAI webhook adapter documents the earlier direct "events"
// capability on both initialize and discover. Advertise it alongside the
// standard extension, without changing SDK negotiation or transport handling.
type legacyEventCapabilityResult struct {
	mcp.Result
	raw json.RawMessage
}

func (r legacyEventCapabilityResult) MarshalJSON() ([]byte, error) { return r.raw, nil }
func legacyEventCapability(next mcp.MethodHandler) mcp.MethodHandler {
	return func(ctx context.Context, method string, req mcp.Request) (mcp.Result, error) {
		result, e := next(ctx, method, req)
		if e != nil || result == nil || (method != "initialize" && method != "server/discover") {
			return result, e
		}
		raw, e := json.Marshal(result)
		if e != nil {
			return nil, e
		}
		var fields map[string]json.RawMessage
		if e = json.Unmarshal(raw, &fields); e != nil {
			return nil, e
		}
		var caps map[string]json.RawMessage
		if e = json.Unmarshal(fields["capabilities"], &caps); e != nil || caps == nil {
			return result, nil
		}
		caps["events"] = json.RawMessage("{}")
		fields["capabilities"], e = json.Marshal(caps)
		if e != nil {
			return nil, e
		}
		raw, e = json.Marshal(fields)
		if e != nil {
			return nil, e
		}
		return legacyEventCapabilityResult{Result: result, raw: raw}, nil
	}
}

func (a *App) revokeEventSubscriptionBrowser(w http.ResponseWriter, r *http.Request, _ Session) {
	if e := a.store.revokeEventSubscription(owner, r.PathValue("id")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	http.Redirect(w, r, settingsAgentsPath, 303)
}

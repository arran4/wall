package wall

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"time"

	"golang.org/x/net/websocket"
)

const maxWallFragment = 4 << 20

var cardFragmentPath = regexp.MustCompile("^/cards/([a-f0-9]{32})$")

type fragmentSubscription struct {
	Type       string `json:"type"`
	Path       string `json:"path"`
	Generation uint64 `json:"generation"`
	Origin     string `json:"origin,omitempty"`
}

type fragmentEvent struct {
	Type       string `json:"type"`
	Path       string `json:"path,omitempty"`
	Generation uint64 `json:"generation,omitempty"`
	HTML       string `json:"html,omitempty"`
}

type fragmentResponse struct {
	header   http.Header
	body     bytes.Buffer
	status   int
	overflow bool
}

func (w *fragmentResponse) Header() http.Header { return w.header }
func (w *fragmentResponse) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
	}
}
func (w *fragmentResponse) Write(p []byte) (int, error) {
	if w.status == 0 {
		w.status = http.StatusOK
	}
	if len(p) > maxWallFragment-w.body.Len() {
		w.overflow = true
		return 0, errors.New("fragment exceeds limit")
	}
	return w.body.Write(p)
}

func validFragmentPath(path string) (*url.URL, string, error) {
	if path == "" {
		return nil, "", nil
	}
	u, e := url.ParseRequestURI(path)
	if e != nil || u.IsAbs() || u.Host != "" || u.Fragment != "" || len(path) > 30000 {
		return nil, "", ErrInvalid
	}
	if _, ok := collectionPathLabel(u); ok {
		return u, "", nil
	}
	if _, ok := groupPathID(u); ok {
		return u, "", nil
	}
	if u.RawPath != "" {
		return nil, "", ErrInvalid
	}
	switch u.Path {
	case "/", "/guidance", settingsGuidancePath, "/projects", "/groups":
		return u, "", nil
	}
	if m := cardFragmentPath.FindStringSubmatch(u.Path); len(m) == 2 {
		return u, m[1], nil
	}
	return nil, "", ErrInvalid
}

// Use the same embedded templates and read-only view functions as HTTP.
func (a *App) renderWallFragment(r *http.Request, s Session, sub fragmentSubscription) fragmentEvent {
	event := fragmentEvent{Type: "fragment_error", Path: sub.Path, Generation: sub.Generation}
	u, id, e := validFragmentPath(sub.Path)
	if e != nil || u == nil {
		return event
	}
	request := r.Clone(r.Context())
	request.Method = http.MethodGet
	request.URL = u
	request.Header.Set("X-Wall-Fragment", "1")
	request.Header.Del("X-Wall-Origin")
	if id != "" && sub.Origin != "" {
		request.Header.Set("X-Wall-Origin", sub.Origin)
	}
	w := &fragmentResponse{header: make(http.Header)}
	switch u.Path {
	case "/":
		a.list(w, request, s)
	case "/guidance", settingsGuidancePath:
		a.guidance(w, request, s)
	case "/projects":
		a.projects(w, request, s)
	case "/groups":
		a.groups(w, request, s)
	default:
		if gid, ok := groupPathID(u); ok {
			request.SetPathValue("id", gid)
			a.group(w, request, s)
			break
		}
		if label, ok := collectionPathLabel(u); ok {
			request.SetPathValue("label", label)
			a.collection(w, request, s)
			break
		}
		request.SetPathValue("id", id)
		a.card(w, request, s)
	}
	if w.status != http.StatusOK || w.overflow {
		return event
	}
	event.Type = "fragment"
	event.HTML = w.body.String()
	return event
}

func (a *App) ws(w http.ResponseWriter, r *http.Request) {
	if _, e := a.session(r); e != nil || !a.sameOrigin(r) {
		http.Error(w, "not authorized", 403)
		return
	}
	server := websocket.Server{Handshake: func(*websocket.Config, *http.Request) error { return nil }, Handler: func(ws *websocket.Conn) {
		ws.MaxPayloadBytes = 32768
		changes := make(chan string, 1)
		a.mu.Lock()
		a.clients[changes] = true
		a.mu.Unlock()
		defer func() { a.mu.Lock(); delete(a.clients, changes); a.mu.Unlock(); ws.Close() }()
		done := make(chan struct{})
		subscriptions := make(chan fragmentSubscription, 1)
		go func() {
			defer close(done)
			for {
				var message string
				ws.SetReadDeadline(time.Now().Add(65 * time.Second))
				if e := websocket.Message.Receive(ws, &message); e != nil {
					return
				}
				if message == "ping" {
					continue
				}
				var next fragmentSubscription
				if json.Unmarshal([]byte(message), &next) != nil || next.Type != "subscribe" {
					return
				}
				if _, _, e := validFragmentPath(next.Path); e != nil || len(next.Origin) > 24000 {
					return
				}
				select {
				case subscriptions <- next:
				default:
					select {
					case <-subscriptions:
					default:
					}
					select {
					case subscriptions <- next:
					default:
					}
				}
			}
		}()
		tick := time.NewTicker(30 * time.Second)
		defer tick.Stop()
		var sub fragmentSubscription
		var activityRevision, activityExpiry int64
		send := func(event fragmentEvent) error {
			ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
			return websocket.JSON.Send(ws, event)
		}
		render := func() bool {
			session, e := a.session(r)
			if e != nil {
				return false
			}
			if sub.Path == "" {
				return true
			}
			activityRevision, activityExpiry, _ = a.store.activityState()
			event := a.renderWallFragment(r, session, sub)
			if _, e = a.session(r); e != nil {
				return false
			}
			return send(event) == nil
		}
		for {
			select {
			case sub = <-subscriptions:
				if !render() {
					return
				}
			case <-changes:
				if !render() {
					return
				}
			case <-tick.C:
				if _, e := a.session(r); e != nil {
					return
				}
				if rev, _, err := a.store.activityState(); err == nil && sub.Path != "" && (rev != activityRevision || (activityExpiry > 0 && activityExpiry <= a.store.stamp())) {
					if !render() {
						return
					}
				}
				if send(fragmentEvent{Type: "heartbeat"}) != nil {
					return
				}
			case <-done:
				return
			}
		}
	}}
	server.ServeHTTP(w, r)
}

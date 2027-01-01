package wallscenario

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/arran4/wall/internal/wall"
)

// Manifest is intentionally written only to a private local file; generated
// synthetic credentials never appear in diagnostics or the scenario archive.
type Manifest struct {
	Scenario string               `json:"scenario"`
	Username string               `json:"username"`
	Password string               `json:"password"`
	Cards    map[string]string    `json:"cards"`
	Posts    map[string]int64     `json:"posts"`
	Agents   map[string]DemoAgent `json:"agents"`
}
type DemoAgent struct {
	ID    string `json:"id"`
	Token string `json:"token"`
}

func secret() (string, error) {
	b := make([]byte, 24)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}
func openDB(dir string, clock ...func() time.Time) (*wall.Store, error) {
	db, e := sql.Open("sqlite", filepath.Join(dir, "wall.sqlite"))
	if e != nil {
		return nil, e
	}
	s, e := wall.OpenStore(db, clock...)
	if e != nil {
		db.Close()
		return nil, e
	}
	return s, nil
}
func newDB(dir string, clock func() time.Time) (*wall.Store, error) {
	f, e := os.OpenFile(filepath.Join(dir, "wall.sqlite"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return nil, e
	}
	if e = f.Close(); e != nil {
		return nil, e
	}
	return openDB(dir, clock)
}
func writeManifest(dir string, m Manifest) error {
	f, e := os.OpenFile(filepath.Join(dir, "scenario-result.json"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if e != nil {
		return e
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	e = enc.Encode(m)
	return errors.Join(e, f.Close())
}
func applyInto(s *Scenario, dir string) (Manifest, error) {
	manifest := Manifest{Scenario: s.Name, Cards: map[string]string{}, Posts: map[string]int64{}, Agents: map[string]DemoAgent{}}
	now := s.Anchor
	store, e := newDB(dir, func() time.Time { return now })
	if e != nil {
		return manifest, e
	}
	defer store.Close()
	owner := wall.Principal{ID: "owner", Name: "Owner", Owner: true}
	actors := map[string]wall.Principal{}
	agents := map[string]wall.Agent{}
	get := func(ref string) (wall.Thread, error) { return store.Get(owner, manifest.Cards[ref], 0, 1) }
	for index, event := range s.Events {
		now = event.At
		f := event.Fields
		name := f["Ref"]
		op := f["Op"]
		var err error
		switch op {
		case "owner.bootstrap":
			manifest.Username = f["Username"]
			manifest.Password, err = secret()
			if err == nil {
				err = store.BootstrapAccount(manifest.Username, manifest.Password)
			}
			actors[name] = owner
		case "agent.create":
			var a wall.Agent
			var tok string
			a, tok, err = store.AddAgent(f["Name"], words(f["Tags"]))
			if err == nil {
				agents[name] = a
				actors[name] = wall.Principal{ID: a.ID, Name: a.Name}
				manifest.Agents[name] = DemoAgent{a.ID, tok}
			}
		case "card.create":
			var c wall.Card
			c, err = store.Put(owner, wall.Put{Title: f["Title"], Tags: words(f["Tags"]), Labels: words(f["Labels"]), Status: "inbox"})
			if err == nil {
				manifest.Cards[name] = c.ID
				_, err = store.AppendEventWithMetadata(owner, c.ID, event.Body, false, nil, "", wall.PostMetadata{Kind: wall.CommentInformation})
			}
		case "comment.append":
			kind := f["Kind"]
			if kind == "" {
				kind = wall.CommentInformation
			}
			var p wall.Post
			p, err = store.AppendEventWithMetadata(actors[f["Actor"]], manifest.Cards[f["Card"]], event.Body, false, nil, "", wall.PostMetadata{Kind: kind, Labels: words(f["Labels"])})
			if err == nil {
				manifest.Posts[name] = p.ID
			}
		case "card.assign":
			var t wall.Thread
			t, err = get(f["Card"])
			if err == nil {
				a := agents[f["Agent"]]
				_, err = store.SetAssignment(owner, t.Card.ID, t.Card.Revision, &wall.CardAssignment{AgentID: a.ID, Tag: f["Tag"]}, false)
			}
		case "card.route":
			var t wall.Thread
			t, err = get(f["Card"])
			if err == nil {
				next := f["Next"]
				_, err = store.Update(owner, wall.Update{ID: t.Card.ID, ExpectedRevision: &t.Card.Revision, NextActor: &next})
			}
		case "card.status":
			var t wall.Thread
			t, err = get(f["Card"])
			if err == nil {
				status := f["Status"]
				_, err = store.Update(owner, wall.Update{ID: t.Card.ID, ExpectedRevision: &t.Card.Revision, Status: &status, StatusReason: f["Reason"]})
			}
		case "card.note":
			var t wall.Thread
			t, err = get(f["Card"])
			if err == nil {
				description, body := f["Description"], event.Body
				_, err = store.UpdateCardReference(owner, wall.CardReferenceInput{ID: t.Card.ID, ExpectedRevision: &t.Reference.Revision, Description: &description, Body: &body})
			}
		case "card.evidence":
			asset := s.Assets[f["Asset"]]
			if f["Encoding"] == "base64" {
				asset, err = base64.StdEncoding.DecodeString(strings.TrimSpace(string(asset)))
			}
			if err == nil {
				digest := sha256.Sum256(asset)
				_, err = store.AddCardEvidence(owner, manifest.Cards[f["Card"]], fmt.Sprintf("scenario-%d", index), []wall.FileInput{{Name: path.Base(f["Asset"]), Size: int64(len(asset)), SHA256: hex.EncodeToString(digest[:]), Reader: bytes.NewReader(asset)}}, nil, wall.DefaultAttachmentLimits())
			}
		case "card.read":
			id := manifest.Cards[f["Card"]]
			actor := actors[f["Actor"]]
			var through, after int64
			var notices []int64
			for {
				var t wall.Thread
				t, err = store.Get(actor, id, after, 100)
				if err != nil {
					break
				}
				for _, p := range t.Posts {
					if p.ID > through {
						through = p.ID
					}
				}
				notices = append(notices, t.AttentionPosts...)
				if t.NextAfter == 0 {
					break
				}
				if t.NextAfter <= after {
					err = fmt.Errorf("non-advancing discussion cursor")
					break
				}
				after = t.NextAfter
			}
			if err == nil {
				err = store.MarkOpened(actor, id, through, notices)
			}
		case "card.schedule":
			var t wall.Thread
			t, err = get(f["Card"])
			if err == nil {
				due, _ := when(f["Due"], s.Anchor)
				_, err = store.ScheduleCard(owner, wall.ScheduleInput{CardID: t.Card.ID, ExpectedRevision: t.Card.Revision, EventID: fmt.Sprintf("scenario-%d", index), DueMS: due.UnixMilli(), Action: wall.RelationAction{Status: "inbox", NextActor: f["Next"]}})
			}
		case "card.relate":
			_, err = store.CreateRelation(owner, wall.Relation{SourceID: manifest.Cards[f["Source"]], TargetID: manifest.Cards[f["Target"]], Condition: wall.Condition{Status: f["SourceStatus"]}, TargetCondition: wall.Condition{Status: f["TargetStatus"]}, Action: wall.RelationAction{Status: f["Status"], NextActor: f["Next"]}, Enabled: true})
		case "expect.visible", "expect.hidden":
			_, err = store.Get(actors[f["Actor"]], manifest.Cards[f["Card"]], 0, 1)
			if op == "expect.hidden" {
				if errors.Is(err, wall.ErrNotFound) || errors.Is(err, wall.ErrScope) {
					err = nil
				} else if err == nil {
					err = fmt.Errorf("expected card to be hidden")
				}
			}
		default:
			err = fmt.Errorf("unimplemented operation")
		}
		if err != nil {
			return Manifest{}, fmt.Errorf("%s (%s): %w", event.File, op, err)
		}
	}
	return manifest, nil
}

// Validate includes a real domain replay on a disposable migrated store. No
// configured database, external assets, user credentials or services are read.
func Validate(s *Scenario) error {
	d, e := os.MkdirTemp("", "wall-scenario-check-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(d)
	_, e = applyInto(s, d)
	return e
}

// Apply is deliberately create-only, even for an empty existing directory.
// Validate first; on failure only the directory created by this invocation is removed.
func Apply(s *Scenario, dir string) (string, error) {
	if dir == "" {
		return "", fmt.Errorf("--data-dir is required; choose a new directory")
	}
	if e := Validate(s); e != nil {
		return "", e
	}
	target, e := filepath.Abs(dir)
	if e != nil {
		return "", e
	}
	if e = os.Mkdir(target, 0700); e != nil {
		return "", fmt.Errorf("scenario target must not exist: %w", e)
	}
	success := false
	defer func() {
		if !success {
			_ = os.RemoveAll(target)
		}
	}()
	m, e := applyInto(s, target)
	if e != nil {
		return "", e
	}
	if e = writeManifest(target, m); e != nil {
		return "", e
	}
	success = true
	return filepath.Join(target, "scenario-result.json"), nil
}

func loopbackListen(v string) (net.Listener, string, error) {
	if v == "" {
		v = "localhost:8081"
	}
	h, _, e := net.SplitHostPort(v)
	if e != nil {
		return nil, "", e
	}
	if h != "localhost" {
		ip := net.ParseIP(h)
		if ip == nil || !ip.IsLoopback() {
			return nil, "", fmt.Errorf("scenario serve must listen on loopback")
		}
	}
	ln, e := net.Listen("tcp", v)
	if e != nil {
		return nil, "", e
	}
	a, ok := ln.Addr().(*net.TCPAddr)
	if !ok || !a.IP.IsLoopback() {
		ln.Close()
		return nil, "", fmt.Errorf("scenario listener is not loopback")
	}
	return ln, "http://" + net.JoinHostPort(h, fmt.Sprint(a.Port)), nil
}

// Serve ignores all normal Wall configuration and uses fresh, process-local
// data. The only externally observable output is a local URL and manifest path.
func Serve(ctx context.Context, s *Scenario, listen, version string, out io.Writer) error {
	ln, base, e := loopbackListen(listen)
	if e != nil {
		return e
	}
	defer ln.Close()
	dir, e := os.MkdirTemp("", "wall-scenario-serve-")
	if e != nil {
		return e
	}
	defer os.RemoveAll(dir)
	m, e := applyInto(s, dir)
	if e != nil {
		return e
	}
	if e = writeManifest(dir, m); e != nil {
		return e
	}
	store, e := openDB(dir)
	if e != nil {
		return e
	}
	app, e := wall.NewInstallation(store, wall.Config{BaseURL: base, Version: version, Attachments: wall.DefaultAttachmentLimits()}, dir)
	if e != nil {
		store.Close()
		return e
	}
	defer app.Close()
	srv := &http.Server{Handler: app.Handler(), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	timers := make(chan struct{})
	go func() { defer close(timers); app.RunTimedActions(ctx) }()
	defer func() { cancel(); <-timers }()
	fmt.Fprintf(out, "Wall scenario %s: %s\nSynthetic login and named card routes: %s\nDisposable data removed on normal shutdown.\n", s.Name, base, filepath.Join(dir, "scenario-result.json"))
	go func() {
		<-ctx.Done()
		shutdown, stop := context.WithTimeout(context.Background(), 10*time.Second)
		defer stop()
		_ = srv.Shutdown(shutdown)
	}()
	e = srv.Serve(ln)
	if errors.Is(e, http.ErrServerClosed) {
		return nil
	}
	return e
}

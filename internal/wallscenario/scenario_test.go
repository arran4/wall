package wallscenario

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/arran4/wall/internal/wall"
)

func TestDemonstration(t *testing.T) {
	s, e := Load("demonstration", time.Now())
	if e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(t.TempDir(), "data")
	manifest, e := Apply(s, target)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = Apply(s, target); e == nil {
		t.Fatal("existing target accepted")
	}
	st, e := os.Stat(manifest)
	if e != nil || st.Mode().Perm() != 0600 {
		t.Fatalf("unsafe manifest: %v", e)
	}
	b, e := os.ReadFile(manifest)
	if e != nil {
		t.Fatal(e)
	}
	var m Manifest
	if e = json.Unmarshal(b, &m); e != nil {
		t.Fatal(e)
	}
	if len(m.Cards) != 6 || len(m.Agents) != 2 || m.Password == "" {
		t.Fatalf("unexpected manifest shape")
	}
	store, e := openDB(target)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	if _, _, e = store.LoginAccount(m.Username, m.Password); e != nil {
		t.Fatal(e)
	}
	owner := wall.Principal{ID: "owner", Name: "Owner", Owner: true}
	q, e := store.Get(owner, m.Cards["acceptance"], 0, 20)
	if e != nil || q.Reference.Description == "" || len(q.Posts) < 2 {
		t.Fatalf("acceptance state %v", e)
	}
	if _, e = store.Get(wall.Principal{ID: m.Agents["morgan"].ID}, m.Cards["build"], 0, 1); e == nil {
		t.Fatal("cross-agent leak")
	}
	scheduled, e := store.Get(owner, m.Cards["follow-up"], 0, 1)
	if e != nil || scheduled.Card.Schedule == nil || scheduled.Card.Schedule.DueMS <= time.Now().UnixMilli() {
		t.Fatalf("scheduled state: %v", e)
	}
	blocked, e := store.Get(owner, m.Cards["publication"], 0, 1)
	if e != nil || blocked.Card.Status != "blocked" {
		t.Fatalf("blocked state: %v", e)
	}
	done := "done"
	if _, e = store.Update(owner, wall.Update{ID: q.Card.ID, Status: &done, ExpectedRevision: &q.Card.Revision}); e != nil {
		t.Fatal(e)
	}
	promoted, e := store.Get(owner, m.Cards["publication"], 0, 1)
	if e != nil || promoted.Card.Status != "inbox" {
		t.Fatalf("dependency promotion: %v %s", e, promoted.Card.Status)
	}
}
func TestValidateRejectsBeforeApply(t *testing.T) {
	src, _ := readArchive("demonstration")
	for _, mutation := range [][2]string{{"Actor: avery", "Actor: missing"}, {"Ref: acceptance-report", "Ref: acceptance"}, {"Asset: attachments/staging-smoke.log", "Asset: attachments/missing"}, {"At: -35h", "At: -49h"}, {"Op: card.read", "Op: unknown"}, {"attachments/staging-smoke.log --", "../escape --"}} {
		if _, e := Parse(bytes.Replace(src, []byte(mutation[0]), []byte(mutation[1]), 1), time.Now()); e == nil {
			t.Errorf("accepted %s", mutation[1])
		}
	}
	s, e := Parse(bytes.Replace(src, []byte("Tag: agent:avery\nAt: -23h"), []byte("Tag: agent:morgan\nAt: -23h"), 1), time.Now())
	if e != nil {
		t.Fatal(e)
	}
	target := filepath.Join(t.TempDir(), "not-created")
	if _, e = Apply(s, target); e == nil {
		t.Fatal("invalid domain scenario accepted")
	}
	if _, e = os.Stat(target); !os.IsNotExist(e) {
		t.Fatal("preflight created configured target")
	}
}
func TestScenarioServe(t *testing.T) {
	s, e := Load("demonstration", time.Now())
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = loopbackListen("0.0.0.0:0"); e == nil {
		t.Fatal("public binding allowed")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	r, w, e := os.Pipe()
	if e != nil {
		t.Fatal(e)
	}
	defer r.Close()
	defer w.Close()
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, s, "localhost:0", "test", w); w.Close() }()
	buf := make([]byte, 4096)
	n, e := r.Read(buf)
	if e != nil {
		t.Fatal(e)
	}
	lines := strings.Split(string(buf[:n]), "\n")
	if len(lines) < 3 {
		t.Fatal("serve startup output incomplete")
	}
	base := strings.TrimPrefix(lines[0], "Wall scenario demonstration: ")
	manifest := strings.TrimPrefix(lines[1], "Synthetic login and named card routes: ")
	resp, e := http.Get(base + "/healthz")
	if e != nil {
		t.Fatal(e)
	}
	resp.Body.Close()
	if resp.StatusCode != 200 {
		t.Fatal(resp.StatusCode)
	}
	if _, e = os.Stat(manifest); e != nil {
		t.Fatal(e)
	}
	cancel()
	select {
	case e = <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("serve failed to stop")
	}
	if _, e = os.Stat(filepath.Dir(manifest)); !os.IsNotExist(e) {
		t.Fatal("disposable data not cleaned")
	}
}

func TestEveryEmbeddedScenario(t *testing.T) {
	names, e := Names()
	if e != nil {
		t.Fatal(e)
	}
	if len(names) < 2 {
		t.Fatal("missing fixture catalogue")
	}
	for _, name := range names {
		t.Run(name, func(t *testing.T) {
			s, e := Load(name, time.Now())
			if e != nil {
				t.Fatal(e)
			}
			if e = Validate(s); e != nil {
				t.Fatal(e)
			}
		})
	}
}

func TestExternalDirectory(t *testing.T) {
	data, e := readArchive("minimal")
	if e != nil {
		t.Fatal(e)
	}
	dir := t.TempDir()
	p := filepath.Join(dir, "scenario.txtar")
	if e = os.WriteFile(p, data, 0600); e != nil {
		t.Fatal(e)
	}
	for _, input := range []string{dir, p} {
		s, e := Load(input, time.Now())
		if e != nil || s.Name != "minimal" {
			t.Fatalf("external input: %v", e)
		}
		if e = Validate(s); e != nil {
			t.Fatal(e)
		}
	}
}

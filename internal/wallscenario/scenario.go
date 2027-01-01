// Package wallscenario constructs semantic Wall state using the current Store
// operations. It never reads an existing installation or writes raw SQL rows.
package wallscenario

import (
	"bytes"
	"embed"
	"encoding/base64"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"

	"golang.org/x/tools/txtar"
)

//go:embed scenarios/*.txtar
var builtins embed.FS

const maxArchive = 8 << 20
const maxEvents = 200

var symbol = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)
var tag = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.:/@+\-]{0,95}$`)

type Event struct {
	File   string
	Fields map[string]string
	Body   string
	At     time.Time
}
type Scenario struct {
	Name, Description string
	Events            []Event
	Assets            map[string][]byte
	Anchor            time.Time
}

type opSpec struct {
	required, optional string
	result             string
	refs               map[string]string
	body               bool
}

var operations = map[string]opSpec{
	"owner.bootstrap": {"Ref Username", "", "actor", nil, false},
	"agent.create":    {"Ref Name Tags", "", "actor", nil, false},
	"card.create":     {"Ref Title", "Tags Labels", "card", nil, true},
	"comment.append":  {"Ref Actor Card", "Kind Labels", "post", map[string]string{"Actor": "actor", "Card": "card"}, true},
	"card.assign":     {"Card Agent Tag", "", "", map[string]string{"Card": "card", "Agent": "actor"}, false},
	"card.route":      {"Card Next", "", "", map[string]string{"Card": "card"}, false},
	"card.status":     {"Card Status", "Reason", "", map[string]string{"Card": "card"}, false},
	"card.note":       {"Card Description", "", "", map[string]string{"Card": "card"}, true},
	"card.evidence":   {"Card Asset", "Encoding", "", map[string]string{"Card": "card"}, false},
	"card.read":       {"Card Actor", "", "", map[string]string{"Card": "card", "Actor": "actor"}, false},
	"card.schedule":   {"Card Due Next", "", "", map[string]string{"Card": "card"}, false},
	"card.relate":     {"Source Target SourceStatus TargetStatus Next Status", "", "", map[string]string{"Source": "card", "Target": "card"}, false},
	"expect.visible":  {"Actor Card", "", "", map[string]string{"Actor": "actor", "Card": "card"}, false},
	"expect.hidden":   {"Actor Card", "", "", map[string]string{"Actor": "actor", "Card": "card"}, false},
}

func Names() ([]string, error) {
	es, e := fs.ReadDir(builtins, "scenarios")
	if e != nil {
		return nil, e
	}
	var out []string
	for _, v := range es {
		if !v.IsDir() {
			out = append(out, strings.TrimSuffix(v.Name(), ".txtar"))
		}
	}
	sort.Strings(out)
	return out, nil
}
func readArchive(name string) ([]byte, error) {
	if symbol.MatchString(name) {
		if b, e := builtins.ReadFile("scenarios/" + name + ".txtar"); e == nil {
			return b, nil
		}
	}
	info, e := os.Lstat(name)
	if e != nil {
		return nil, e
	}
	if info.IsDir() {
		name = filepath.Join(name, "scenario.txtar")
		info, e = os.Lstat(name)
		if e != nil {
			return nil, e
		}
	}
	if !info.Mode().IsRegular() || info.Size() > maxArchive {
		return nil, fmt.Errorf("scenario must be a regular file of at most %d bytes", maxArchive)
	}
	f, e := os.Open(name)
	if e != nil {
		return nil, e
	}
	defer f.Close()
	b, e := io.ReadAll(io.LimitReader(f, maxArchive+1))
	if e != nil {
		return nil, e
	}
	if len(b) > maxArchive {
		return nil, fmt.Errorf("scenario too large")
	}
	return b, nil
}
func Load(name string, anchor time.Time) (*Scenario, error) {
	b, e := readArchive(name)
	if e != nil {
		return nil, e
	}
	return Parse(b, anchor)
}
func headers(data []byte) (map[string]string, string, error) {
	text := strings.ReplaceAll(string(data), "\r\n", "\n")
	h, body, _ := strings.Cut(text, "\n\n")
	m := map[string]string{}
	for _, line := range strings.Split(strings.TrimSuffix(h, "\n"), "\n") {
		k, v, ok := strings.Cut(line, ":")
		if !ok || k == "" || strings.TrimSpace(k) != k || strings.TrimSpace(v) == "" {
			return nil, "", fmt.Errorf("invalid header %q", line)
		}
		if _, ok := m[k]; ok {
			return nil, "", fmt.Errorf("duplicate header %s", k)
		}
		m[k] = strings.TrimSpace(v)
	}
	return m, strings.TrimSuffix(body, "\n"), nil
}
func when(v string, anchor time.Time) (time.Time, error) {
	if v == "" {
		return time.Time{}, fmt.Errorf("explicit time is required")
	}
	if strings.HasPrefix(v, "+") || strings.HasPrefix(v, "-") || v == "0s" {
		d, e := time.ParseDuration(v)
		if e != nil {
			return time.Time{}, e
		}
		return anchor.Add(d), nil
	}
	t, e := time.Parse(time.RFC3339, v)
	return t, e
}
func words(s string) []string {
	if s == "" {
		return nil
	}
	return strings.Fields(s)
}
func tags(v string) error {
	ts := words(v)
	if len(ts) > 40 {
		return fmt.Errorf("too many tags or labels")
	}
	for _, t := range ts {
		if !tag.MatchString(t) || strings.HasPrefix(t, "defer:") {
			return fmt.Errorf("invalid tag or label %q", t)
		}
	}
	return nil
}
func validStatus(v string) bool {
	return v == "inbox" || v == "blocked" || v == "done" || v == "hold" || v == "planned" || v == "failed" || v == "abandoned" || v == "skipped"
}
func validNext(v string) bool { return v == "owner" || v == "assigned_agent" || v == "none" }
func validPath(v string) bool {
	return v != "" && path.IsAbs(v) == false && path.Clean(v) == v && !strings.HasPrefix(v, "../") && v != ".." && !strings.Contains(v, "\\")
}
func Parse(data []byte, anchor time.Time) (*Scenario, error) {
	if len(data) > maxArchive {
		return nil, fmt.Errorf("scenario too large")
	}
	a := txtar.Parse(data)
	s := &Scenario{Description: strings.TrimSpace(string(a.Comment)), Assets: map[string][]byte{}, Anchor: anchor.UTC()}
	if s.Description == "" {
		return nil, fmt.Errorf("scenario description/preamble required")
	}
	seen := map[string]bool{}
	var inputs []txtar.File
	for _, f := range a.Files {
		if !validPath(f.Name) || seen[f.Name] {
			return nil, fmt.Errorf("unsafe or duplicate archive path %q", f.Name)
		}
		seen[f.Name] = true
		switch {
		case f.Name == "scenario.meta":
			m, b, e := headers(f.Data)
			if e != nil {
				return nil, e
			}
			if len(m) != 2 || m["Format"] != "wall-scenario/v1" || !symbol.MatchString(m["Name"]) || b != "" {
				return nil, fmt.Errorf("invalid scenario.meta")
			}
			s.Name = m["Name"]
		case strings.HasPrefix(f.Name, "events/") && strings.HasSuffix(f.Name, ".event"):
			inputs = append(inputs, f)
		case strings.HasPrefix(f.Name, "attachments/"):
			s.Assets[f.Name] = bytes.Clone(f.Data)
		default:
			return nil, fmt.Errorf("unknown scenario file %q", f.Name)
		}
	}
	if s.Name == "" || len(inputs) == 0 || len(inputs) > maxEvents {
		return nil, fmt.Errorf("scenario.meta and 1–%d events required", maxEvents)
	}
	sort.Slice(inputs, func(i, j int) bool { return inputs[i].Name < inputs[j].Name })
	refs := map[string]string{}
	ownerRef := ""
	var prior time.Time
	for _, f := range inputs {
		m, b, e := headers(f.Data)
		if e != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, e)
		}
		op := m["Op"]
		spec, ok := operations[op]
		if !ok {
			return nil, fmt.Errorf("%s: unknown operation %q", f.Name, op)
		}
		allowed := map[string]bool{"Op": true, "At": true}
		for _, k := range words(spec.required) {
			allowed[k] = true
			if m[k] == "" {
				return nil, fmt.Errorf("%s: missing %s", f.Name, k)
			}
		}
		for _, k := range words(spec.optional) {
			allowed[k] = true
		}
		for k := range m {
			if !allowed[k] {
				return nil, fmt.Errorf("%s: unknown header %s", f.Name, k)
			}
		}
		if spec.body != (strings.TrimSpace(b) != "") {
			return nil, fmt.Errorf("%s: unexpected or missing body", f.Name)
		}
		t, e := when(m["At"], s.Anchor)
		if e != nil || (!prior.IsZero() && t.Before(prior)) {
			return nil, fmt.Errorf("%s: invalid or out-of-order At", f.Name)
		}
		prior = t
		if ownerRef == "" && op != "owner.bootstrap" {
			return nil, fmt.Errorf("%s: owner.bootstrap must be first", f.Name)
		}
		if op == "owner.bootstrap" {
			if ownerRef != "" {
				return nil, fmt.Errorf("%s: only one owner per scenario", f.Name)
			}
			ownerRef = m["Ref"]
		}
		for k, typ := range spec.refs {
			if refs[m[k]] != typ {
				return nil, fmt.Errorf("%s: %s must refer to an earlier %s", f.Name, k, typ)
			}
		}
		if spec.result != "" {
			ref := m["Ref"]
			if !symbol.MatchString(ref) || refs[ref] != "" {
				return nil, fmt.Errorf("%s: invalid or duplicate Ref", f.Name)
			}
			refs[ref] = spec.result
		}
		if e = tags(m["Tags"]); e != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, e)
		}
		if e = tags(m["Labels"]); e != nil {
			return nil, fmt.Errorf("%s: %w", f.Name, e)
		}
		if x := m["Next"]; x != "" && !validNext(x) {
			return nil, fmt.Errorf("%s: invalid Next", f.Name)
		}
		for _, k := range []string{"Status", "SourceStatus", "TargetStatus"} {
			if x := m[k]; x != "" && !validStatus(x) {
				return nil, fmt.Errorf("%s: invalid %s", f.Name, k)
			}
		}
		if op == "card.assign" && m["Agent"] == ownerRef {
			return nil, fmt.Errorf("%s: Agent must be an agent", f.Name)
		}
		if op == "comment.append" && m["Kind"] != "" && m["Kind"] != "information" && m["Kind"] != "action" {
			return nil, fmt.Errorf("%s: invalid Kind", f.Name)
		}
		if op == "card.schedule" {
			d, e := when(m["Due"], s.Anchor)
			if e != nil || !d.After(t) {
				return nil, fmt.Errorf("%s: Due must be after At", f.Name)
			}
		}
		if op == "card.evidence" {
			asset, ok := s.Assets[m["Asset"]]
			if !ok {
				return nil, fmt.Errorf("%s: missing attachment asset", f.Name)
			}
			switch m["Encoding"] {
			case "", "text":
			case "base64":
				if _, e = base64.StdEncoding.DecodeString(strings.TrimSpace(string(asset))); e != nil {
					return nil, fmt.Errorf("%s: invalid base64 asset", f.Name)
				}
			default:
				return nil, fmt.Errorf("%s: invalid encoding", f.Name)
			}
		}
		s.Events = append(s.Events, Event{f.Name, m, b, t})
	}
	return s, nil
}

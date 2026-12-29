package wall

import (
	"bytes"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/csv"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"sort"
	"strconv"
	"strings"
)

const maxShortcutCSV = 256 << 10
const maxShortcutPlan = 768 << 10

// Built-in packs use the same canonical default shortcuts as the queue;
// Minimal selects the small everyday subset without a second query catalog.
func shortcutPack(group bool, name string) ([]QueueShortcut, error) {
	all := shortcutDefaults(group)
	switch name {
	case "default":
		return all, nil
	case "minimal":
		names := []string{"Inbox", "Agent queues", "Blocked", "All"}
		if group {
			names = []string{"All", "Open", "Closed"}
		}
		out := []QueueShortcut{}
		for _, n := range names {
			for _, r := range all {
				if r.Name == n {
					out = append(out, r)
					break
				}
			}
		}
		return out, nil
	default:
		return nil, ErrInvalid
	}
}

// Every exported text cell begins with an apostrophe, including plain names.
// Spreadsheet applications therefore treat formula-looking expressions as
// text. The importer strips exactly this prefix (double an intended leading
// apostrophe); it never evaluates spreadsheet formulas.
func shortcutCSVText(v string) string {
	return "'" + strings.NewReplacer("\\", "\\\\", "\r", "\\r").Replace(v)
}
func decodeShortcutCSVText(v string) string {
	if !strings.HasPrefix(v, "'") {
		return v
	}
	return strings.NewReplacer("\\\\", "\\", "\\r", "\r").Replace(v[1:])
}
func exportShortcutCSV(rows []QueueShortcut) ([]byte, error) {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	if e := w.Write([]string{"name", "position", "query"}); e != nil {
		return nil, e
	}
	for i, r := range rows {
		q, e := effectiveShortcut(r)
		if e != nil {
			return nil, e
		}
		if e = w.Write([]string{shortcutCSVText(r.Name), strconv.Itoa(i + 1), shortcutCSVText(q)}); e != nil {
			return nil, e
		}
	}
	w.Flush()
	return b.Bytes(), w.Error()
}
func importShortcutCSV(raw string) ([]QueueShortcut, error) {
	if len(raw) > maxShortcutCSV {
		return nil, ErrInvalid
	}
	r := csv.NewReader(strings.NewReader(strings.TrimPrefix(raw, "\ufeff")))
	r.FieldsPerRecord = 3
	header, e := r.Read()
	if e != nil || !slices.Equal(header, []string{"name", "position", "query"}) {
		return nil, ErrInvalid
	}
	type positioned struct {
		row      QueueShortcut
		position int
	}
	data := []positioned{}
	for {
		fields, e := r.Read()
		if e == io.EOF {
			break
		}
		if e != nil || len(data) >= 24 {
			return nil, ErrInvalid
		}
		pos, e := strconv.Atoi(fields[1])
		if e != nil || pos < 1 || pos > 24 {
			return nil, ErrInvalid
		}
		data = append(data, positioned{QueueShortcut{Name: strings.TrimSpace(decodeShortcutCSVText(fields[0])), View: "all", Search: decodeShortcutCSVText(fields[2])}, pos})
	}
	sort.Slice(data, func(i, j int) bool { return data[i].position < data[j].position })
	rows := []QueueShortcut{}
	for i, d := range data {
		if d.position != i+1 || shortcutDuplicate(rows, d.row.Name, "__none__") {
			return nil, ErrInvalid
		}
		rows = append(rows, d.row)
	}
	return rows, validateQueueShortcuts(rows)
}

type shortcutLoadPlan struct {
	Scope, Mode, Before string
	Rows                []QueueShortcut
}
type shortcutLoadPreview struct {
	Mode  string
	Rows  []shortcutShortcutPreviewRow
	Token string
}
type shortcutShortcutPreviewRow struct {
	Name, Query string
	Position    int
}

func (s *Store) shortcutPlanSignature(raw []byte) ([]byte, error) {
	var key []byte
	if e := s.db.QueryRow("SELECT secret FROM change_cursor_key WHERE id=1").Scan(&key); e != nil {
		return nil, e
	}
	if len(key) != 32 {
		return nil, ErrInvalid
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("wall-shortcut-load-v1\x00"))
	mac.Write(raw)
	return mac.Sum(nil), nil
}
func (s *Store) planShortcutLoad(p Principal, group bool, mode string, incoming []QueueShortcut) (shortcutLoadPreview, error) {
	if !p.Owner {
		return shortcutLoadPreview{}, ErrScope
	}
	if mode != "replace" && mode != "append" || len(incoming) == 0 || len(incoming) > 24 {
		return shortcutLoadPreview{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	raw, e := s.shortcuts(p, group)
	if e != nil {
		return shortcutLoadPreview{}, e
	}
	before, e := shortcutIdentities(raw, shortcutKey(p, group))
	if e != nil {
		return shortcutLoadPreview{}, e
	}
	rows := []QueueShortcut{}
	if mode == "append" {
		rows = slices.Clone(before)
	}
	for _, r := range incoming {
		q, e := effectiveShortcut(r)
		if e != nil {
			return shortcutLoadPreview{}, e
		}
		if shortcutDuplicate(rows, r.Name, "__none__") {
			return shortcutLoadPreview{}, ErrInvalid
		}
		id, e := randomID(16)
		if e != nil {
			return shortcutLoadPreview{}, e
		}
		rows = append(rows, QueueShortcut{ID: id, Revision: 1, Name: r.Name, View: "all", Search: q})
	}
	if e = validateQueueShortcuts(rows); e != nil {
		return shortcutLoadPreview{}, e
	}
	if e = validateShortcutAliases(s.db, rows); e != nil {
		return shortcutLoadPreview{}, e
	}
	plan := shortcutLoadPlan{Scope: shortcutKey(p, group), Mode: mode, Before: shortcutSnapshot(before), Rows: rows}
	encoded, e := json.Marshal(plan)
	if e != nil {
		return shortcutLoadPreview{}, e
	}
	sig, e := s.shortcutPlanSignature(encoded)
	if e != nil {
		return shortcutLoadPreview{}, e
	}
	token := base64.RawURLEncoding.EncodeToString(encoded) + "." + base64.RawURLEncoding.EncodeToString(sig)
	if len(token) > maxShortcutPlan {
		return shortcutLoadPreview{}, ErrInvalid
	}
	preview := shortcutLoadPreview{Mode: mode, Rows: []shortcutShortcutPreviewRow{}, Token: token}
	for i, row := range rows {
		q, e := effectiveShortcut(row)
		if e != nil {
			return shortcutLoadPreview{}, e
		}
		preview.Rows = append(preview.Rows, shortcutShortcutPreviewRow{row.Name, q, i + 1})
	}
	return preview, nil
}
func (s *Store) applyShortcutLoad(p Principal, group bool, token string) error {
	if !p.Owner {
		return ErrScope
	}
	if len(token) > maxShortcutPlan {
		return ErrInvalid
	}
	body, signature, ok := strings.Cut(token, ".")
	if !ok {
		return ErrInvalid
	}
	raw, e := base64.RawURLEncoding.DecodeString(body)
	if e != nil {
		return ErrInvalid
	}
	sig, e := base64.RawURLEncoding.DecodeString(signature)
	if e != nil {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	expected, e := s.shortcutPlanSignature(raw)
	if e != nil {
		return e
	}
	if !hmac.Equal(sig, expected) {
		return ErrInvalid
	}
	var plan shortcutLoadPlan
	if e = json.Unmarshal(raw, &plan); e != nil || plan.Scope != shortcutKey(p, group) || (plan.Mode != "append" && plan.Mode != "replace") {
		return ErrInvalid
	}
	current, e := s.shortcuts(p, group)
	if e != nil {
		return e
	}
	rows, e := shortcutIdentities(current, shortcutKey(p, group))
	if e != nil {
		return e
	}
	// Replay of the already confirmed exact result never duplicates settings.
	snapshot := shortcutSnapshot(rows)
	if snapshot == shortcutSnapshot(plan.Rows) {
		return nil
	}
	if snapshot != plan.Before {
		return ErrConflict
	}
	return s.saveShortcutsLocked(p, plan.Rows, group)
}
func (a *App) previewShortcutLoad(w http.ResponseWriter, r *http.Request, _ Session, group bool) {
	var rows []QueueShortcut
	var e error
	switch r.PostForm.Get("source") {
	case "pack":
		rows, e = shortcutPack(group, r.PostForm.Get("pack"))
	case "csv":
		csvText := r.PostForm.Get("csv")
		// A non-JS multipart form may submit a file instead of the pasted text.
		if r.MultipartForm != nil && len(r.MultipartForm.File["file"]) > 1 {
			shortcutJSON(w, nil, ErrInvalid)
			return
		}
		if r.MultipartForm != nil && len(r.MultipartForm.File["file"]) == 1 {
			if csvText != "" {
				shortcutJSON(w, nil, ErrInvalid)
				return
			}
			file, e2 := r.MultipartForm.File["file"][0].Open()
			if e2 != nil {
				shortcutJSON(w, nil, ErrInvalid)
				return
			}
			data, e2 := io.ReadAll(io.LimitReader(file, maxShortcutCSV+1))
			closeErr := file.Close()
			if e2 != nil || closeErr != nil || len(data) > maxShortcutCSV {
				shortcutJSON(w, nil, ErrInvalid)
				return
			}
			csvText = string(data)
		}
		rows, e = importShortcutCSV(csvText)
	default:
		e = ErrInvalid
	}
	if e != nil {
		shortcutJSON(w, nil, e)
		return
	}
	result, e := a.store.planShortcutLoad(owner, group, r.PostForm.Get("mode"), rows)
	shortcutJSON(w, result, e)
}
func (a *App) applyShortcutLoad(w http.ResponseWriter, r *http.Request, s Session, group bool) {
	if r.PostForm.Get("confirm") != "1" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if e := a.store.applyShortcutLoad(owner, group, r.PostForm.Get("plan")); e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	dest := "/settings/queue"
	if group {
		dest = "/settings/groups"
		if value := r.PostForm.Get("group"); value != "" {
			dest += "?" + url.Values{"group": {value}}.Encode()
		}
	}
	http.Redirect(w, r, dest, http.StatusSeeOther)
}
func (a *App) exportShortcuts(w http.ResponseWriter, _ *http.Request, _ Session, group bool) {
	rows, e := a.store.shortcuts(owner, group)
	if e != nil {
		http.Error(w, "Filters unavailable", http.StatusInternalServerError)
		return
	}
	raw, e := exportShortcutCSV(rows)
	if e != nil {
		http.Error(w, "Filters unavailable", http.StatusInternalServerError)
		return
	}
	filename := "wall-queue-filters.csv"
	if group {
		filename = "wall-group-filters.csv"
	}
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition", "attachment; filename="+filename)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(raw)
}

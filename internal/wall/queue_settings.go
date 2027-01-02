package wall

import (
	"context"
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/arran4/wall/internal/db/sqlc"
)

//go:embed schema-queue-settings.sql
var schemaQueueSettings string

type QueueShortcut struct {
	ID                               string `json:"ID,omitempty"`
	Revision                         int64  `json:"Revision,omitempty"`
	Name, View, Search, Tags, Labels string
	// CarrySearch preserves the current search and filters when changing views.
	CarrySearch bool
}

type queueShortcutRow struct {
	QueueShortcut
	Position int
	New      bool
}

type queueButton struct {
	Name, URL                           string
	Help, AgentID, AgentName, MenuLabel string
	Current                             bool
	Count                               *queueCount
	ReportCount                         *int
}

func (v queueButton) PendingReportCount() int {
	if v.ReportCount == nil {
		return 0
	}
	return *v.ReportCount
}

var queueViews = []string{"inbox", "agent-queues", "blocked", "scheduled", "hold", "planned", "backlog", "done", "abandoned", "failed", "skipped", "all", "triage", "completed-unread", "completed-reports"}

// Legacy views are translated into the same editable formula as every saved
// button. The store receives Status=all; authorization remains independent.
func queueViewSearch(view, search string) (string, error) {
	switch view {
	case "all", "queue":
		return search, nil
	case "inbox":
		q, order, e := canonicalCardSearch(search)
		if e != nil {
			return "", e
		}
		return withCardSort(combineSearchParts(q, `status("inbox")`, `OR(actionfor("owner") attentionfor("owner"))`), order), nil
	case "agent-queues":
		return addCardSearchTerm(search, "actionfor", NextAssignedAgent, false)
	case "unread":
		return addCardSearchTerm(search, "new", "", false)
	case "completed-reports":
		q, order, e := canonicalCardSearch(search)
		if e != nil {
			return "", e
		}
		return withCardSort(combineSearchParts(q, `status("done")`, `attentionfor("owner")`), order), nil
	case "completed-unread", "closed-unread":
		q, e := addCardSearchTerm(search, "status", "done", false)
		if e != nil {
			return "", e
		}
		return addCardSearchTerm(q, "new", "", false)
	case "deferred":
		return addCardSearchTerm(search, "deferred", "", false)
	case "triage":
		return addCardSearchTerm(search, "triagepending", "", false)
	default:
		if !statusValid(view) {
			return "", ErrInvalid
		}
		return addCardSearchTerm(search, "status", view, false)
	}
}

func effectiveShortcut(shortcut QueueShortcut) (string, error) {
	q, e := combineLegacySearch(shortcut.Search, shortcut.Tags, shortcut.Labels)
	if e != nil {
		return "", e
	}
	return queueViewSearch(shortcut.View, q)
}

func defaultQueueShortcuts() []QueueShortcut {
	shortcuts := make([]QueueShortcut, 0, len(queueViews))
	for _, view := range queueViews {
		name := strings.ToUpper(view[:1]) + view[1:]
		if view == "agent-queues" {
			name = "Agent queues"
		} else if view == "completed-unread" {
			name = "Closed unread"
		} else if view == "completed-reports" {
			name = "Completed reports"
		} else if view == "done" {
			name = "Closed"
		}
		q, _ := queueViewSearch(view, "")
		shortcuts = append(shortcuts, QueueShortcut{Name: name, View: "all", Search: q})
	}
	return shortcuts
}

// Separate owner-internal preference key, preserving the existing per-owner
// settings table and legacy array representation (including on older binaries).
const groupShortcutSuffix = ":group-shortcuts"

func defaultGroupShortcuts() []QueueShortcut {
	terminal := `OR(Status(done) Status(skipped) Status(abandoned) Status(failed))`
	return []QueueShortcut{{Name: "All", View: "all"}, {Name: "Open", View: "all", Search: "=NOT(" + terminal + ")"}, {Name: "Closed", View: "all", Search: "=Status(done)"}, {Name: "Blocked", View: "all", Search: "=Status(blocked)"}, {Name: "Planned / backlog", View: "all", Search: "=OR(Status(planned) Status(backlog))"}, {Name: "Agent", View: "all", Search: "=ActionFor(assigned_agent)"}, {Name: "Owner", View: "all", Search: `=OR(ActionFor(owner) AttentionFor(owner))`}}
}
func shortcutKey(p Principal, group bool) string {
	if group {
		return p.ID + groupShortcutSuffix
	}
	return p.ID
}
func shortcutDefaults(group bool) []QueueShortcut {
	if group {
		return defaultGroupShortcuts()
	}
	return defaultQueueShortcuts()
}
func validateQueueShortcuts(v []QueueShortcut) error {
	if len(v) > 24 {
		return ErrInvalid
	}
	for _, shortcut := range v {
		if len(shortcut.Name) == 0 || len(shortcut.Name) > 60 || len(shortcut.Search) > maxCardSearch ||
			(!statusValid(shortcut.View) && shortcut.View != "all" && shortcut.View != "deferred" && shortcut.View != "unread") {
			return ErrInvalid
		}
		if shortcut.CarrySearch && (shortcut.Search != "" || shortcut.Tags != "" || shortcut.Labels != "") {
			return ErrInvalid
		}
		if shortcut.Search != "" {
			if _, _, err := compileCardSearch(owner, shortcut.Search, 0); err != nil {
				return err
			}
		}
		if _, _, err := compileTagQuery(shortcut.Tags, false); err != nil {
			return err
		}
		if _, _, err := compileTagQuery(shortcut.Labels, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) queueShortcuts(p Principal) ([]QueueShortcut, error) { return s.shortcuts(p, false) }
func (s *Store) groupShortcuts(p Principal) ([]QueueShortcut, error) { return s.shortcuts(p, true) }
func (s *Store) shortcuts(p Principal, group bool) ([]QueueShortcut, error) {
	if !p.Owner {
		return nil, ErrScope
	}
	raw, err := s.queries.GetQueueShortcuts(context.Background(), shortcutKey(p, group))
	if errors.Is(err, sql.ErrNoRows) {
		return shortcutDefaults(group), nil
	}
	if err != nil {
		return nil, err
	}
	shortcuts := []QueueShortcut{}
	if err = json.Unmarshal([]byte(raw), &shortcuts); err != nil {
		return nil, err
	}
	return shortcuts, validateQueueShortcuts(shortcuts)
}

func (s *Store) saveQueueShortcuts(p Principal, shortcuts []QueueShortcut) error {
	return s.saveShortcuts(p, shortcuts, false)
}
func (s *Store) saveGroupShortcuts(p Principal, shortcuts []QueueShortcut) error {
	return s.saveShortcuts(p, shortcuts, true)
}
func (s *Store) saveShortcuts(p Principal, shortcuts []QueueShortcut, group bool) error {
	if !p.Owner {
		return ErrScope
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.saveShortcutsLocked(p, shortcuts, group)
}
func (s *Store) saveShortcutsLocked(p Principal, shortcuts []QueueShortcut, group bool) error {
	if err := validateQueueShortcuts(shortcuts); err != nil {
		return err
	}
	if err := validateShortcutAliases(s.db, shortcuts); err != nil {
		return err
	}
	raw, err := json.Marshal(shortcuts)
	if err != nil {
		return err
	}
	return s.queries.SaveQueueShortcuts(context.Background(), sqlc.SaveQueueShortcutsParams{Principal: shortcutKey(p, group), Shortcuts: string(raw)})
}

func queueSearchURL(search string) string {
	return "/?" + (url.Values{"q": {search}}).Encode()
}

func queueButtons(shortcuts []QueueShortcut, view, search, tags, labels string) []queueButton {
	if q, e := combineLegacySearch(search, tags, labels); e == nil {
		if combined, e := queueViewSearch(view, q); e == nil {
			search = combined
		}
	}
	current, currentOrder, currentErr := canonicalCardSearch(search)
	buttons := make([]queueButton, 0, len(shortcuts))
	active := false
	for _, shortcut := range shortcuts {
		q, e := effectiveShortcut(shortcut)
		if e != nil {
			continue
		}
		predicate, order, e := canonicalCardSearch(q)
		selected := !active && currentErr == nil && e == nil && predicate == current && order == currentOrder
		buttons = append(buttons, queueButton{Name: shortcut.Name, URL: queueSearchURL(q), Current: selected, Help: queueButtonHelp(q)})
		active = active || selected
	}
	return buttons
}

// Keep custom saved filters exactly as stored. Existing installations also
// gain the built-in report view without rewriting their preferences; if a
// saved shortcut already opens the same expression, no duplicate is shown.
func ownerQueueButtons(shortcuts []QueueShortcut, view, search, tags, labels string) []queueButton {
	for _, shortcut := range shortcuts {
		if q, e := effectiveShortcut(shortcut); e == nil && completedReportsQuery(q) {
			return queueButtons(shortcuts, view, search, tags, labels)
		}
	}
	q, _ := queueViewSearch("completed-reports", "")
	shortcuts = append(append([]QueueShortcut(nil), shortcuts...), QueueShortcut{Name: "Completed reports", View: "all", Search: q})
	return queueButtons(shortcuts, view, search, tags, labels)
}

func completedReportsQuery(q string) bool {
	expected, _ := queueViewSearch("completed-reports", "")
	want, _, e := canonicalCardSearch(expected)
	if e != nil {
		return false
	}
	got, _, e := canonicalCardSearch(q)
	return e == nil && want == got
}

func (a *App) settings(w http.ResponseWriter, r *http.Request, s Session) {
	a.draw(w, r, pageData{Title: "Settings", View: "settings", CSRF: s.CSRF})
}

func (a *App) queueSettings(w http.ResponseWriter, r *http.Request, s Session) {
	group := r.URL.Path == "/settings/groups"
	data, e := a.shortcutEditorPage(group, r.URL.Query().Get("group"), s)
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.draw(w, r, data)
}
func (a *App) saveSettings(w http.ResponseWriter, r *http.Request, s Session) {
	group := r.URL.Path == "/settings/groups"
	shortcuts := []QueueShortcut{}
	switch r.FormValue("operation") {
	case "save-one", "add-one", "remove-one":
		a.editShortcutHandler(w, r, s, group)
		return
	case "reset":
		shortcuts = shortcutDefaults(group)
	case "save":
		count, err := strconv.Atoi(r.FormValue("count"))
		if err != nil || count < 1 || count > 25 {
			a.browserFail(w, r, ErrInvalid)
			return
		}
		rows := make([]queueShortcutRow, 0, count)
		for i := 0; i < count; i++ {
			prefix := strconv.Itoa(i) + "-"
			if r.FormValue(prefix+"remove") == "1" {
				continue
			}
			shortcut := QueueShortcut{
				Name: strings.TrimSpace(r.FormValue(prefix + "name")), View: r.FormValue(prefix + "view"),
				Search: r.FormValue(prefix + "search"), Tags: r.FormValue(prefix + "tags"), Labels: r.FormValue(prefix + "labels"),
				CarrySearch: r.FormValue(prefix+"carry") == "1",
			}
			if shortcut.View == "" {
				shortcut.View = "all"
			}
			// The final row is an optional new shortcut.
			if i == count-1 && shortcut.Name == "" && shortcut.Search == "" && shortcut.Tags == "" && shortcut.Labels == "" {
				continue
			}
			position, e := strconv.Atoi(r.FormValue(prefix + "position"))
			if e != nil || position < 1 || position > 25 {
				a.browserFail(w, r, ErrInvalid)
				return
			}
			if e := validateQueueShortcuts([]QueueShortcut{shortcut}); e != nil {
				a.browserFail(w, r, e)
				return
			}
			q, e := effectiveShortcut(shortcut)
			if e != nil {
				a.browserFail(w, r, e)
				return
			}
			shortcut = QueueShortcut{Name: shortcut.Name, View: "all", Search: q}
			rows = append(rows, queueShortcutRow{QueueShortcut: shortcut, Position: position})
		}
		sort.SliceStable(rows, func(i, j int) bool { return rows[i].Position < rows[j].Position })
		for _, row := range rows {
			shortcuts = append(shortcuts, row.QueueShortcut)
		}
	default:
		a.browserFail(w, r, ErrInvalid)
		return
	}
	if err := a.store.saveShortcuts(owner, shortcuts, group); err != nil {
		a.browserFail(w, r, err)
		return
	}
	a.changed("")
	http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
}

func queueButtonHelp(q string) string {
	if completedReportsQuery(q) {
		return "Completed cards with unacknowledged directed reports, independent of ordinary read state"
	}
	t, order, e := canonicalCardSearch(q)
	if e != nil {
		return "Open this saved filter"
	}
	for _, v := range []struct{ view, help string }{{"inbox", "Actionable cards routed to your queue or with pending directed notices"}, {"agent-queues", "Actionable cards routed to active assigned agents"}, {"triage", "Cards with an assignment pending triage"}} {
		query, _ := queueViewSearch(v.view, "")
		pred, sort, e := canonicalCardSearch(query)
		if e == nil && t == pred && order == sort {
			return v.help
		}
	}
	return "Open this saved filter"
}

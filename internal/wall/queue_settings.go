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
}

var queueViews = []string{"inbox", "agent-queues", "blocked", "scheduled", "hold", "planned", "backlog", "done", "abandoned", "failed", "skipped", "all", "triage", "completed-unread"}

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
		return withCardSort(combineSearchParts(q, `OR(actionfor("owner") attentionfor("owner"))`), order), nil
	case "agent-queues":
		return addCardSearchTerm(search, "actionfor", NextAssignedAgent, false)
	case "unread":
		return addCardSearchTerm(search, "new", "", false)
	case "completed-unread":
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
			name = "Completed unread"
		}
		q, _ := queueViewSearch(view, "")
		shortcuts = append(shortcuts, QueueShortcut{Name: name, View: "all", Search: q})
	}
	return shortcuts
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

func (s *Store) queueShortcuts(p Principal) ([]QueueShortcut, error) {
	if !p.Owner {
		return nil, ErrScope
	}
	raw, err := s.queries.GetQueueShortcuts(context.Background(), p.ID)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultQueueShortcuts(), nil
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
	if !p.Owner {
		return ErrScope
	}
	if err := validateQueueShortcuts(shortcuts); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := validateShortcutAliases(s.db, shortcuts); err != nil {
		return err
	}
	raw, err := json.Marshal(shortcuts)
	if err != nil {
		return err
	}
	return s.queries.SaveQueueShortcuts(context.Background(), sqlc.SaveQueueShortcutsParams{Principal: p.ID, Shortcuts: string(raw)})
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

func (a *App) settings(w http.ResponseWriter, r *http.Request, s Session) {
	a.draw(w, r, pageData{Title: "Settings", View: "settings", CSRF: s.CSRF})
}

func (a *App) queueSettings(w http.ResponseWriter, r *http.Request, s Session) {
	shortcuts, err := a.store.queueShortcuts(owner)
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	rows := make([]queueShortcutRow, 0, len(shortcuts)+1)
	for i, shortcut := range shortcuts {
		q, e := effectiveShortcut(shortcut)
		if e != nil {
			a.browserFail(w, r, e)
			return
		}
		rows = append(rows, queueShortcutRow{QueueShortcut: QueueShortcut{Name: shortcut.Name, View: "all", Search: q}, Position: i + 1})
	}
	rows = append(rows, queueShortcutRow{QueueShortcut: QueueShortcut{View: "all"}, Position: len(shortcuts) + 1, New: true})
	a.draw(w, r, pageData{Title: "Queue filter buttons", View: "queue-settings", CSRF: s.CSRF, QueueShortcuts: rows})
}

func (a *App) saveSettings(w http.ResponseWriter, r *http.Request, s Session) {
	shortcuts := []QueueShortcut{}
	switch r.FormValue("operation") {
	case "reset":
		shortcuts = defaultQueueShortcuts()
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
	if err := a.store.saveQueueShortcuts(owner, shortcuts); err != nil {
		a.browserFail(w, r, err)
		return
	}
	a.changed("")
	http.Redirect(w, r, r.URL.Path, http.StatusSeeOther)
}

func queueButtonHelp(q string) string {
	t, order, e := canonicalCardSearch(q)
	if e != nil {
		return "Open this saved filter"
	}
	for _, v := range []struct{ view, help string }{{"inbox", "Owner's actionable Inbox and pending owner notices"}, {"agent-queues", "Actionable Inbox cards routed to active assigned agents"}, {"triage", "Cards with an assignment pending triage"}} {
		query, _ := queueViewSearch(v.view, "")
		pred, sort, e := canonicalCardSearch(query)
		if e == nil && t == pred && order == sort {
			return v.help
		}
	}
	return "Open this saved filter"
}

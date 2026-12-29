package wall

import (
	"database/sql"
	_ "embed"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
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
	Name, URL string
	Current   bool
}

var queueViews = []string{"inbox", "unread", "blocked", "scheduled", "deferred", "done", "all"}

func defaultQueueShortcuts() []QueueShortcut {
	shortcuts := make([]QueueShortcut, 0, len(queueViews))
	for _, view := range queueViews {
		shortcuts = append(shortcuts, QueueShortcut{Name: strings.ToUpper(view[:1]) + view[1:], View: view, CarrySearch: true})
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
	var raw string
	err := s.db.QueryRow("SELECT shortcuts FROM queue_settings WHERE principal=?", p.ID).Scan(&raw)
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
	raw, err := json.Marshal(shortcuts)
	if err != nil {
		return err
	}
	_, err = s.db.Exec("INSERT INTO queue_settings(principal,shortcuts) VALUES(?,?) ON CONFLICT(principal) DO UPDATE SET shortcuts=excluded.shortcuts", p.ID, string(raw))
	return err
}

func queueButtons(shortcuts []QueueShortcut, view, search, tags, labels string) []queueButton {
	if q, e := combineLegacySearch(search, tags, labels); e == nil {
		search, tags, labels = q, "", ""
	}
	buttons := make([]queueButton, 0, len(shortcuts))
	active := -1
	for i, shortcut := range shortcuts {
		q, t, l := shortcut.Search, shortcut.Tags, shortcut.Labels
		if combined, e := combineLegacySearch(q, t, l); e == nil {
			q, t, l = combined, "", ""
		}
		if shortcut.CarrySearch {
			q, t, l = search, tags, labels
		}
		values := url.Values{"view": {shortcut.View}, "q": {q}, "tags": {t}, "labels": {l}}
		buttons = append(buttons, queueButton{Name: shortcut.Name, URL: "/?" + values.Encode()})
		if shortcut.View == view && q == search && t == tags && l == labels &&
			(active < 0 || (shortcuts[active].CarrySearch && !shortcut.CarrySearch)) {
			active = i
		}
	}
	if active >= 0 {
		buttons[active].Current = true
	}
	return buttons
}

func (a *App) settings(w http.ResponseWriter, r *http.Request, s Session) {
	shortcuts, err := a.store.queueShortcuts(owner)
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	rows := make([]queueShortcutRow, 0, len(shortcuts)+1)
	for i, shortcut := range shortcuts {
		if q, e := combineLegacySearch(shortcut.Search, shortcut.Tags, shortcut.Labels); e == nil {
			shortcut.Search, shortcut.Tags, shortcut.Labels = q, "", ""
		}
		rows = append(rows, queueShortcutRow{QueueShortcut: shortcut, Position: i + 1})
	}
	rows = append(rows, queueShortcutRow{QueueShortcut: QueueShortcut{View: "all"}, Position: len(shortcuts) + 1, New: true})
	a.draw(w, r, pageData{Title: "Settings", View: "settings", CSRF: s.CSRF, QueueShortcuts: rows, QueueViews: queueViews})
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
			// The final row is an optional new shortcut.
			if i == count-1 && shortcut.Name == "" && shortcut.Search == "" && shortcut.Tags == "" && shortcut.Labels == "" {
				continue
			}
			position, e := strconv.Atoi(r.FormValue(prefix + "position"))
			if e != nil || position < 1 || position > 25 {
				a.browserFail(w, r, ErrInvalid)
				return
			}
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
	http.Redirect(w, r, "/settings", http.StatusSeeOther)
}

package wall

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
)

type tagCatalogEntry struct {
	Name, URL                   string
	Cards, Agents, ActiveAgents int64
}

func (s *Store) tagCatalog(p Principal, labels bool) ([]tagCatalogEntry, error) {
	if !p.Owner {
		return nil, ErrScope
	}
	var entries []tagCatalogEntry
	if labels {
		rows, err := s.queries.GetLabelCatalog(context.Background())
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			entries = append(entries, tagCatalogEntry{Name: row.Label, Cards: row.Cards})
		}
	} else {
		rows, err := s.queries.GetTagCatalog(context.Background())
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			entries = append(entries, tagCatalogEntry{Name: row.Tag, Cards: row.Cards, Agents: row.Agents, ActiveAgents: row.ActiveAgents})
		}
	}
	field := "tags"
	if labels {
		field = "labels"
	}
	for i := range entries {
		values := url.Values{"view": {"all"}, field: {strconv.Quote(entries[i].Name)}}
		entries[i].URL = "/?" + values.Encode()
	}
	return entries, nil
}

func (a *App) tagsPage(w http.ResponseWriter, r *http.Request, s Session) {
	a.drawTags(w, r, s, nil, "")
}
func (a *App) drawTags(w http.ResponseWriter, r *http.Request, s Session, preview *TagRenamePreview, message string) {
	tags, err := a.store.tagCatalog(owner, false)
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	labels, err := a.store.tagCatalog(owner, true)
	if err != nil {
		a.browserFail(w, r, err)
		return
	}
	a.draw(w, r, pageData{Title: "Tags & labels", View: "tags", CSRF: s.CSRF, AccessTagCatalog: tags, LabelCatalog: labels, TagRename: preview, Error: message})
}

func (a *App) previewTagRename(w http.ResponseWriter, r *http.Request, s Session) {
	preview, e := a.store.PreviewAccessTagRename(owner, r.PostForm.Get("source"), r.PostForm.Get("destination"))
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.drawTags(w, r, s, &preview, "")
}
func (a *App) confirmTagRename(w http.ResponseWriter, r *http.Request, s Session) {
	if r.PostForm.Get("confirm") != "rename" {
		a.browserFail(w, r, ErrInvalid)
		return
	}
	source, destination := r.PostForm.Get("source"), r.PostForm.Get("destination")
	e := a.store.RenameAccessTag(owner, source, destination, r.PostForm.Get("snapshot"))
	if errors.Is(e, ErrConflict) {
		preview, err := a.store.PreviewAccessTagRename(owner, source, destination)
		if err != nil {
			a.browserFail(w, r, err)
			return
		}
		a.drawTags(w, r, s, &preview, "The inventory changed or a collision was detected. Review a fresh preview; no changes were made.")
		return
	}
	if e != nil {
		a.browserFail(w, r, e)
		return
	}
	a.changed("")
	http.Redirect(w, r, settingsTagsPath, 303)
}

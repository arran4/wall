package wall

import (
	"context"
	"net/http"
	"net/url"
	"strconv"
)

type tagCatalogEntry struct {
	Name, URL                   string
	Cards, Agents, ActiveAgents int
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
			entries = append(entries, tagCatalogEntry{Name: row.Label, Cards: int(row.Cards)})
		}
	} else {
		rows, err := s.queries.GetTagCatalog(context.Background())
		if err != nil {
			return nil, err
		}
		for _, row := range rows {
			entries = append(entries, tagCatalogEntry{Name: row.Tag, Cards: int(row.Cards), Agents: int(row.Agents), ActiveAgents: int(row.ActiveAgents)})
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
	a.draw(w, r, pageData{Title: "Tags & labels", View: "tags", CSRF: s.CSRF, AccessTagCatalog: tags, LabelCatalog: labels})
}

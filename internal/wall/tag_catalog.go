package wall

import (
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
	query := `WITH names AS (SELECT tag FROM tags UNION SELECT tag FROM agent_tags)
SELECT tag,
       (SELECT COUNT(*) FROM tags WHERE tags.tag=names.tag),
       (SELECT COUNT(*) FROM agent_tags WHERE agent_tags.tag=names.tag),
       (SELECT COUNT(*) FROM agent_tags JOIN agents ON agents.id=agent_tags.agent_id WHERE agent_tags.tag=names.tag AND agents.revoked=0)
FROM names ORDER BY tag`
	if labels {
		query = "SELECT label,COUNT(*),0,0 FROM card_labels GROUP BY label ORDER BY label"
	}
	rows, err := s.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var entries []tagCatalogEntry
	for rows.Next() {
		var entry tagCatalogEntry
		if err = rows.Scan(&entry.Name, &entry.Cards, &entry.Agents, &entry.ActiveAgents); err != nil {
			return nil, err
		}
		field := "tags"
		if labels {
			field = "labels"
		}
		values := url.Values{"view": {"all"}, field: {strconv.Quote(entry.Name)}}
		entry.URL = "/?" + values.Encode()
		entries = append(entries, entry)
	}
	return entries, rows.Err()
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

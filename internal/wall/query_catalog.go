package wall

// The same tenant-scoped catalog supplies the live queue and settings editor.
// For a group, suggestions are narrowed to its membership, not the current
// editable search, so adding predicates does not silently hide valid choices.
func (a *App) queryCatalog(d *pageData) {
	d.QueryStatuses = workflowStatuses
	if d.View == "queue-settings" {
		d.AccessTagCatalog, _ = a.store.tagCatalog(owner, false)
		d.LabelCatalog, _ = a.store.tagCatalog(owner, true)
		d.AssignmentChoices, _ = a.store.assignmentChoices()
	}
	if d.PostLabelCatalog == nil {
		d.PostLabelCatalog, _ = a.store.postLabelCatalog()
	}
	agents := map[string]bool{}
	for _, c := range d.AssignmentChoices {
		if !agents[c.AgentID] {
			agents[c.AgentID] = true
			d.QueryAgents = append(d.QueryAgents, c)
		}
	}
	membership := ""
	if d.Group != nil {
		membership = d.Group.EffectiveQuery
	}
	if d.Collection != nil {
		membership, _ = addCardSearchTerm("", "label", d.Collection.Label, false)
	}
	if membership == "" {
		return
	}
	pred, args, e := compileCardSearch(owner, membership, a.store.stamp())
	if e != nil {
		return
	}
	if pred == "" {
		return
	}
	selectNames := func(join, column string) map[string]bool {
		out := map[string]bool{}
		rows, e := a.store.db.Query("SELECT DISTINCT "+column+" FROM cards c "+join+" WHERE "+pred, args...)
		if e != nil {
			return out
		}
		defer rows.Close()
		for rows.Next() {
			var v string
			if rows.Scan(&v) == nil {
				out[v] = true
			}
		}
		return out
	}
	tags := selectNames("JOIN tags t ON t.card_id=c.id", "t.tag")
	labels := selectNames("JOIN card_labels l ON l.card_id=c.id", "l.label")
	posts := selectNames("JOIN posts p ON p.card_id=c.id JOIN post_labels l ON l.post_id=p.id", "l.label")
	filter := func(items []tagCatalogEntry, allowed map[string]bool) []tagCatalogEntry {
		out := []tagCatalogEntry{}
		for _, item := range items {
			if allowed[item.Name] {
				out = append(out, item)
			}
		}
		return out
	}
	d.AccessTagCatalog = filter(d.AccessTagCatalog, tags)
	d.LabelCatalog = filter(d.LabelCatalog, labels)
	filtered := []string{}
	for _, label := range d.PostLabelCatalog {
		if posts[label] {
			filtered = append(filtered, label)
		}
	}
	d.PostLabelCatalog = filtered
}

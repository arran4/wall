package wall

// RelationshipsCount counts distinct cards in the already-authorized
// Relationships projection, not rules or external provider references.
func (d pageData) RelationshipsCount() int {
	related := make(map[string]struct{})
	add := func(id string) {
		if id != "" && id != d.Card.ID {
			related[id] = struct{}{}
		}
	}
	if d.Parent != nil {
		add(d.Parent.ID)
	}
	for _, c := range d.Children {
		add(c.ID)
	}
	for _, r := range d.Relations {
		if r.TargetID == d.Card.ID {
			add(r.SourceID)
		}
		if r.SourceID == d.Card.ID {
			add(r.TargetID)
		}
	}
	for _, g := range d.Prerequisites {
		add(g.TargetID)
		for _, m := range g.Members {
			add(m.SourceID)
		}
	}
	return len(related)
}

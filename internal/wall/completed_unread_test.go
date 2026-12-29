package wall

import "testing"

func TestCompletedUnreadIsIndependentOfTaskStatus(t *testing.T) {
	s, _ := newStore(t)
	card, e := s.Put(owner, Put{Title: "Closing report", Status: "inbox"})
	if e != nil {
		t.Fatal(e)
	}
	agentPrincipal, _ := agent(t, s, "reviewer", "agent:reviewer")
	tags := []string{"agent:reviewer"}
	card, e = s.Update(owner, Update{ID: card.ID, Tags: &tags})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.Append(agentPrincipal, card.ID, "Closing report for owner", false, nil); e != nil {
		t.Fatal(e)
	}
	status := "done"
	card, e = s.Update(agentPrincipal, Update{ID: card.ID, Status: &status})
	if e != nil {
		t.Fatal(e)
	}
	q, e := queueViewSearch("completed-unread", "")
	if e != nil {
		t.Fatal(e)
	}
	found := false
	for _, preset := range defaultQueueShortcuts() {
		if preset.Name == "Completed unread" && preset.Search == q {
			found = true
		}
	}
	if !found {
		t.Fatal("missing default Completed unread preset")
	}
	list, e := s.List(owner, Filter{Status: "all", Search: q})
	if e != nil || len(list.Cards) != 1 || list.Cards[0].ID != card.ID || !list.Cards[0].Unread || list.Cards[0].Status != "done" {
		t.Fatal(list, e)
	}
	if e = s.MarkReadThrough(owner, card.ID, list.ReadThrough[card.ID]); e != nil {
		t.Fatal(e)
	}
	list, e = s.List(owner, Filter{Status: "all", Search: q})
	if e != nil || len(list.Cards) != 0 {
		t.Fatal(list, e)
	}
	thread, e := s.Get(owner, card.ID, 0, 1)
	if e != nil || thread.Card.Status != "done" || thread.Card.Unread {
		t.Fatal(thread, e)
	}
}

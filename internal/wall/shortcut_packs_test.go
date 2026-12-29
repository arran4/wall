package wall

import (
	"encoding/csv"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestShortcutCSVExactAndSafe(t *testing.T) {
	rows := []QueueShortcut{{Name: "=formula", View: "all", Search: "=AND(Status(inbox)\r\nText(\"a,b\"))"}, {Name: "'literal", View: "all", Search: "path \\name"}}
	out, e := exportShortcutCSV(rows)
	if e != nil {
		t.Fatal(e)
	}
	records, e := csv.NewReader(strings.NewReader(string(out))).ReadAll()
	if e != nil {
		t.Fatal(e)
	}
	if records[1][0] != "'=formula" || !strings.HasPrefix(records[1][2], "'=") || records[2][0] != "''literal" {
		t.Fatal(records)
	}
	got, e := importShortcutCSV(string(out))
	if e != nil {
		t.Fatal(e)
	}
	for i, row := range got {
		q, e := effectiveShortcut(rows[i])
		if e != nil || row.Name != rows[i].Name || row.Search != q {
			t.Fatal(row, q, e)
		}
	}
	for _, raw := range []string{"bad,position,query\nA,1,test", "name,position,query\nA,2,test", "name,position,query\nA,1,test\na,2,test", "name,position,query\nA,1,test\nB,1,test", "name,position,query\nA,1,=HYPERLINK()"} {
		if _, e = importShortcutCSV(raw); e == nil {
			t.Fatal("accepted", raw)
		}
	}
}
func TestShortcutPackPlanAtomicAndScoped(t *testing.T) {
	s, _ := newStore(t)
	if e := s.saveQueueShortcuts(owner, []QueueShortcut{{Name: "Existing", View: "all"}}); e != nil {
		t.Fatal(e)
	}
	raw, _ := s.queueShortcuts(owner)
	before, _ := shortcutIdentities(raw, shortcutKey(owner, false))
	incoming := []QueueShortcut{{Name: "Added", View: "all", Search: "=Status(blocked)"}}
	p, e := s.planShortcutLoad(owner, false, "append", incoming)
	if e != nil {
		t.Fatal(e)
	}
	if len(p.Rows) != 2 {
		t.Fatal(p)
	}
	unchanged, _ := s.queueShortcuts(owner)
	if !reflect.DeepEqual(raw, unchanged) {
		t.Fatal("preview mutated")
	}
	if e = s.applyShortcutLoad(owner, true, p.Token); e == nil {
		t.Fatal("cross scope")
	}
	if e = s.applyShortcutLoad(owner, false, "X"+p.Token); e == nil {
		t.Fatal("tamper")
	}
	if e = s.applyShortcutLoad(Principal{ID: "agent"}, false, p.Token); !errors.Is(e, ErrScope) {
		t.Fatal(e)
	}
	for i := 0; i < 2; i++ {
		if e = s.applyShortcutLoad(owner, false, p.Token); e != nil {
			t.Fatal(e)
		}
	}
	got, _ := s.queueShortcuts(owner)
	if len(got) != 2 || got[0].ID != before[0].ID || got[0].Revision != before[0].Revision {
		t.Fatal(got)
	}
	if _, e = s.planShortcutLoad(owner, false, "append", incoming); e == nil {
		t.Fatal("duplicate")
	}
	minimal, e := shortcutPack(true, "minimal")
	if e != nil || len(minimal) != 3 {
		t.Fatal(minimal, e)
	}
	stale, e := s.planShortcutLoad(owner, true, "replace", minimal)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.saveGroupShortcuts(owner, []QueueShortcut{{Name: "Other", View: "all"}}); e != nil {
		t.Fatal(e)
	}
	if e = s.applyShortcutLoad(owner, true, stale.Token); !errors.Is(e, ErrConflict) {
		t.Fatal(e)
	}
	fresh, e := s.planShortcutLoad(owner, true, "replace", minimal)
	if e != nil {
		t.Fatal(e)
	}
	if e = s.applyShortcutLoad(owner, true, fresh.Token); e != nil {
		t.Fatal(e)
	}
	group, _ := s.groupShortcuts(owner)
	after, _ := s.queueShortcuts(owner)
	if len(group) != 3 || !reflect.DeepEqual(got, after) {
		t.Fatal(group, after)
	}
}

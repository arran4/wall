package wall

import (
	"strings"
	"testing"
)

func TestVisualQueryProjectionAndOrdering(t *testing.T) {
	raw := `=OR(AND(Tag("agent:a") NOT(Label("hold"))) Text("OrderBy(created,asc) inside literal")) OrderBy(updated,desc)`
	v, e := visualQueryOperation(raw, "inspect", "")
	if e != nil || v.Query != raw || v.Tree.Op != "OR" || v.Tree.Children[0].Op != "AND" || v.Tree.Children[1].Value != "OrderBy(created,asc) inside literal" || v.SortField != "updated" {
		t.Fatal(v, e)
	}
	replaced, e := composeShortcutQuery(raw, "order", "title", "asc")
	if e != nil || !strings.HasSuffix(replaced, "OrderBy(title,asc)") || !strings.Contains(replaced, `text("OrderBy(created,asc) inside literal")`) {
		t.Fatal(replaced, e)
	}
	v, e = visualQueryOperation(replaced, "remove", "0.1")
	if e != nil || v.Tree.Children[0].Op != "tag" || v.SortField != "title" || !strings.Contains(v.Query, `tag("agent:a")`) {
		t.Fatal(v, e)
	}
	v, e = visualQueryOperation(v.Query, "negate", "0")
	if e != nil || v.Tree.Children[0].Op != "NOT" {
		t.Fatal(v, e)
	}
	v, e = visualQueryOperation(v.Query, "negate", "0")
	if e != nil || v.Tree.Children[0].Op != "tag" {
		t.Fatal(v, e)
	}
	v, e = visualQueryOperation(v.Query, "clear-order", "")
	if e != nil || v.SortField != "" || strings.HasSuffix(v.Query, "OrderBy(title,asc)") {
		t.Fatal(v, e)
	}
	for _, q := range []string{"", "ordinary plain text", "=OrderBy(created,asc)", "=Text(\"OrderBy(title,asc)\")"} {
		x, e := composeShortcutQuery(q, "order", "status", "desc")
		if e != nil || !strings.HasSuffix(x, "OrderBy(status,desc)") {
			t.Fatal(q, x, e)
		}
		v, e := visualQueryOperation(x, "inspect", "")
		if e != nil || v.SortField != "status" {
			t.Fatal(v, e)
		}
	}
	if _, e = visualQueryOperation("=AND(Status(inbox) OrderBy(title,asc))", "inspect", ""); e == nil {
		t.Fatal("nested sort accepted")
	}
	if _, e = visualQueryOperation("=Status(inbox)", "remove", "2"); e == nil {
		t.Fatal("invalid path accepted")
	}
	empty, e := visualQueryOperation("=Status(inbox) OrderBy(title,desc)", "remove", "")
	if e != nil || empty.Tree != nil || empty.Query != "=OrderBy(title,desc)" {
		t.Fatal(empty, e)
	}
}

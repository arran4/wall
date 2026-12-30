package wall

import (
	"reflect"
	"testing"
)

func TestBareEqualsSearch(t *testing.T) {
	sql, args, sort, e := compileCardSearchOrder(owner, "playlist", 0)
	if e != nil {
		t.Fatal(e)
	}
	for _, raw := range []string{"=playlist", "= playlist", "= TEXT(playlist)", "=Text(\"playlist\")"} {
		gotSQL, gotArgs, gotSort, e := compileCardSearchOrder(owner, raw, 0)
		if e != nil || gotSQL != sql || !reflect.DeepEqual(gotArgs, args) || gotSort != sort {
			t.Fatalf("%q did not compile as plain text: %q %v %v", raw, gotSQL, gotArgs, e)
		}
		v, e := visualQueryOperation(raw, "inspect", "")
		if e != nil || v.Tree == nil || v.Tree.Op != "text" || v.Tree.Value != "playlist" || v.Query != raw {
			t.Fatalf("%q did not project as text: %+v %v", raw, v, e)
		}
	}
	for _, raw := range []string{"=", "=TEXT", "=TEXT(", "=AND", "=OR", "=NOT", "=OrderBy", "=Link.Host", "=Unknown(playlist)", "=playlist()", "=playlist AND"} {
		if _, _, _, e := compileCardSearchOrder(owner, raw, 0); e == nil {
			t.Fatalf("%q: incomplete or invalid formula accepted", raw)
		}
		if _, _, e := canonicalCardSearch(raw); e == nil {
			t.Fatalf("%q: invalid formula canonicalized", raw)
		}
	}
	plain, changed, collision, e := rewriteCardTagQuery("=playlist", "agent:a", "agent:b")
	if e != nil || changed || collision || plain != "=playlist" {
		t.Fatalf("bare text was treated as a tag formula: %q %v %v %v", plain, changed, collision, e)
	}
}

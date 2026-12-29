package wall

import "testing"

func TestLabelCategory(t *testing.T) {
	if got := labelCategory("review"); got != "" {
		t.Fatal(got)
	}
	if a, b := labelCategory("project:alpha"), labelCategory("project:beta"); a == "" || a != b {
		t.Fatal(a, b)
	}
	if a, b := labelCategory("project:alpha"), labelCategory("agent:example"); a == b {
		t.Fatal(a, b)
	}
}

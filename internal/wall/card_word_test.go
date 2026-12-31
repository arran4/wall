package wall

import (
	"errors"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestCardWordMatches(t *testing.T) {
	for _, tc := range []struct {
		body, word string
		want       bool
	}{
		{"cat", "cat", true}, {"Cats", "cat", true}, {"cat", "CATS", true},
		{"category catfish concatenate scat", "cat", false},
		{"cat-friendly", "cat", true}, {"(cat's)", "cat", true},
		{"cat_file cat2", "cat", false}, {"cat_file", "cat_file", true},
		{"CAFÉ", "cafe\u0301", true}, {"cafe", "café", false},
		{"Σ", "ς", true}, {"КОТ", "кот", true}, {"猫", "猫", true}, {"黑猫", "猫", false},
		{"cafés", "café", false}, {"22", "22", true}, {"122", "22", false},
		{"buses", "bus", true}, {"bus", "bu", false}, {"news", "new", false},
		{"statuses", "status", true}, {"status", "statu", false},
		{"classes", "class", true}, {"class", "clas", false},
		{"axes", "axis", false}, {"species", "specie", false}, {"series", "serie", false},
		{"berries", "berry", true}, {"berry", "berries", true},
		{"running ran", "run", false}, {"children", "child", false},
		{"cat", "", false}, {"cat cat", "cat cat", false}, {"cat", "cat!", false},
	} {
		if got := cardWordMatches(tc.body, tc.word, true); got != tc.want {
			t.Errorf("Word(%q) in %q = %v, want %v", tc.word, tc.body, got, tc.want)
		}
	}
}

func TestExactCardWordMatches(t *testing.T) {
	for _, tc := range []struct {
		body, word string
		want       bool
	}{{"cat", "cat", true}, {"cats", "cat", false}, {"cat", "cats", false}, {"CAT", "cat", true}, {"cat-friendly", "cat", true}, {"cat_file", "cat", false}, {"CAFÉ", "cafe\u0301", true}} {
		if got := cardWordMatches(tc.body, tc.word, false); got != tc.want {
			t.Errorf("ExactWord(%q) in %q = %v", tc.word, tc.body, got)
		}
	}
}

func TestWordQueryParserAndVisual(t *testing.T) {
	for _, bad := range []string{"=Word()", "=Word(cat dog)", `=Word("cat dog")`, "=Word(cat-fish)", `=Word(" ")`, `=Word("cat's")`, "=Word(cat", "=ExactWord(cat dog)", "=ExactWord()"} {
		if _, _, e := compileCardSearch(owner, bad, 0); !errors.Is(e, ErrInvalid) {
			t.Errorf("accepted %q: %v", bad, e)
		}
	}
	for _, good := range []string{"Word(cat)", "=WORD(CATS)", "=AND(Word(cat) NOT(Word(dog)))", "=Word(café)", "=ExactWord(cat)"} {
		if _, _, e := compileCardSearch(owner, good, 0); e != nil {
			t.Fatal(good, e)
		}
	}
	node, _, e := visualQuery("=Word(cat)")
	if e != nil || node.Op != "word" || node.Value != "cat" {
		t.Fatal(node, e)
	}
	combined, e := addCardSearchTerm("cat", "word", "cats", false)
	if e != nil {
		t.Fatal(e)
	}
	if _, _, e = visualQuery(combined); e != nil {
		t.Fatal(combined, e)
	}
	bare, _, e := canonicalCardSearch("=word")
	plain, _, e2 := canonicalCardSearch("word")
	if e != nil || e2 != nil || bare != plain {
		t.Fatal(bare, plain, e, e2)
	}
	if _, e := compileConditionQuery("Word(cat)"); !errors.Is(e, ErrInvalid) {
		t.Fatal("Word unexpectedly allowed in rule:", e)
	}
}

func TestWordSearchFieldsAndScope(t *testing.T) {
	s, _ := newStore(t)
	p, _ := agent(t, s, "reader", "project:a")
	p2, _ := agent(t, s, "other", "project:a")
	put := func(title, tag, external string) Card {
		t.Helper()
		namespace := ""
		if external != "" {
			namespace = tag
		}
		v, e := s.Put(owner, Put{Title: title, Namespace: namespace, ExternalID: external, Tags: []string{tag}})
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	for _, title := range []string{"Cat", "Cats", "Catfish", "Category", "Concatenate", "Cat_file", "Cat2"} {
		put(title, "project:a", "")
	}
	put("Hidden cat", "project:b", "")
	note := put("Note", "project:a", "")
	external := put("External", "project:a", "cat")
	resource := put("Resource", "project:a", "")
	linked := put("Linked", "project:a", "")
	posted := put("Posted", "project:a", "")
	attached := put("Attachment", "project:a", "")
	private := put("Private", "project:a", "")
	_ = external
	zero := int64(0)
	body, desc := "cat archive", "summary"
	if _, e := s.UpdateCardReference(owner, CardReferenceInput{ID: note.ID, ExpectedRevision: &zero, Description: &desc, Body: &body}); e != nil {
		t.Fatal(e)
	}
	body, desc = "current", "cats summary"
	one := int64(1)
	if _, e := s.UpdateCardReference(owner, CardReferenceInput{ID: note.ID, ExpectedRevision: &one, Description: &desc, Body: &body}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.CreateResource(owner, Resource{CardID: resource.ID, Provider: "github", Repository: "example/cat", Kind: "issue", Identifier: "42"}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.PutLink(owner, SetCardLink{CardID: linked.ID, Relationship: "source", URL: "https://example.com/dogs", Label: "cats"}); e != nil {
		t.Fatal(e)
	}
	if _, e := s.Append(owner, posted.ID, "The cat purrs", false, nil); e != nil {
		t.Fatal(e)
	}
	if _, e := s.AddCardEvidence(owner, attached.ID, "attach", []FileInput{evidenceFile("cats.txt", []byte("content"))}, nil, DefaultAttachmentLimits()); e != nil {
		t.Fatal(e)
	}
	if _, e := s.appendEventMetadataFiles(p, private.ID, "private velvets", true, nil, []FileInput{evidenceFile("hidden-kittens.txt", []byte("content"))}, "private-attach", nil, DefaultAttachmentLimits(), PostMetadata{}); e != nil {
		t.Fatal(e)
	}
	names := func(pr Principal, q string) []string {
		t.Helper()
		result, e := s.List(pr, Filter{Status: "all", Search: q})
		if e != nil {
			t.Fatal(q, e)
		}
		out := []string{}
		for _, c := range result.Cards {
			out = append(out, c.Title)
		}
		sort.Strings(out)
		return out
	}
	expect := func(pr Principal, q string, want ...string) {
		t.Helper()
		if got := names(pr, q); !reflect.DeepEqual(got, append([]string{}, want...)) {
			t.Fatalf("%s: got %v want %v", q, got, want)
		}
	}
	expect(p, "=Word(cat)", "Attachment", "Cat", "Cats", "External", "Linked", "Note", "Posted", "Resource")
	expect(p, "=ExactWord(cat)", "Cat", "External", "Posted", "Resource")
	expect(p2, "=ExactWord(kittens)")
	expect(p, "=ExactWord(kittens)", "Private")
	expect(p, "=AND(Word(cat) Word(current))", "Note")
	expect(p, "=Word(archive)")
	expect(p, "=Word(velvet)", "Private")
	expect(owner, "=Word(velvet)", "Private")
	expect(p2, "=Word(velvet)")
	expect(p, "=Word(kitten)", "Private")
	expect(owner, "=Word(kitten)", "Private")
	expect(p2, "=Word(kitten)")
	expect(p2, "=AND(Text(Private) NOT(Word(kitten)))", "Private")
	if got := names(p, "=Text(cat)"); len(got) != 14 || !reflect.DeepEqual(got, names(p, "cat")) || !reflect.DeepEqual(got, names(p, "=cat")) {
		t.Fatal("Text parity", got)
	}
	if _, e := s.List(p, Filter{Status: "all", Search: "=Word(cat) OrderBy(title, asc)"}); e != nil {
		t.Fatal(e)
	}
	if e := s.saveQueueShortcuts(owner, []QueueShortcut{{Name: "Words", View: "all", Search: "=Word(cat)"}}); e != nil {
		t.Fatal(e)
	}
	saved, e := s.queueShortcuts(owner)
	if e != nil || len(saved) != 1 || !strings.Contains(strings.ToLower(saved[0].Search), "word(") {
		t.Fatal(saved, e)
	}
	query, e := effectiveShortcut(saved[0])
	if e != nil || !reflect.DeepEqual(names(p, query), names(p, "=Word(cat)")) {
		t.Fatal(query, e)
	}
}

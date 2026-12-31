package wall

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/net/html"
)

type settingsMenuLink struct{ Path, Label string }

func settingsLinks(t *testing.T, body, class string) []settingsMenuLink {
	t.Helper()
	doc, e := html.Parse(strings.NewReader(body))
	if e != nil {
		t.Fatal(e)
	}
	var out []settingsMenuLink
	var walk func(*html.Node, bool)
	walk = func(n *html.Node, in bool) {
		if n.Type == html.ElementNode {
			for _, a := range n.Attr {
				if a.Key == "class" && strings.Contains(" "+a.Val+" ", " "+class+" ") {
					in = true
				}
			}
			if in && n.Data == "a" {
				var path, label string
				for _, a := range n.Attr {
					if a.Key == "href" {
						path = a.Val
					}
				}
				var getText func(*html.Node)
				getText = func(x *html.Node) {
					if x.Type == html.TextNode {
						label += x.Data
					}
					for y := x.FirstChild; y != nil; y = y.NextSibling {
						getText(y)
					}
				}
				getText(n)
				out = append(out, settingsMenuLink{path, strings.TrimSpace(label)})
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c, in)
		}
	}
	walk(doc, false)
	return out
}
func TestSettingsMenuCatalogAndContext(t *testing.T) {
	s, _ := newStore(t)
	if e := s.Bootstrap("synthetic-settings-menu-password"); e != nil {
		t.Fatal(e)
	}
	tok, _, e := s.Login("synthetic-settings-menu-password")
	if e != nil {
		t.Fatal(e)
	}
	app, e := NewApp(s, Config{BaseURL: "https://example.test", CookieSecure: true})
	if e != nil {
		t.Fatal(e)
	}
	request := func(path string, signed bool) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodGet, "https://example.test"+path, nil)
		if signed {
			r.AddCookie(&http.Cookie{Name: "wall_session", Value: tok})
		}
		w := httptest.NewRecorder()
		app.Handler().ServeHTTP(w, r)
		return w
	}
	hub := request(settingsHomePath, true)
	if hub.Code != 200 {
		t.Fatal(hub.Code)
	}
	menu := settingsLinks(t, hub.Body.String(), "settings-menu-shortcuts")
	pages := settingsLinks(t, hub.Body.String(), "settings-page-list")
	var expected []settingsMenuLink
	for _, p := range settingsPages {
		if p.Section != "" {
			expected = append(expected, settingsMenuLink{p.Path, p.Name})
		}
	}
	if !reflect.DeepEqual(menu, pages) || !reflect.DeepEqual(menu, expected) {
		t.Fatal(menu, pages, expected)
	}
	for _, p := range []string{settingsHomePath, "/login"} {
		w := request(p, false)
		if len(settingsLinks(t, w.Body.String(), "settings-menu-shortcuts")) != 0 {
			t.Fatal("unauthenticated menu exposed", p)
		}
	}
	queue := request("/", true)
	if got := settingsLinks(t, queue.Body.String(), "configure-queue"); !reflect.DeepEqual(got, []settingsMenuLink{{settingsQueuePath, "Queue filters"}}) {
		t.Fatal(got)
	}
	group, e := s.saveGroup(owner, CardGroup{Name: "Menu context group", Query: `=Label("project:test")`})
	if e != nil {
		t.Fatal(e)
	}
	w := request(group.URL(), true)
	got := settingsLinks(t, w.Body.String(), "configure-queue")
	want := settingsGroupsPath + "?" + url.Values{"group": {group.URL()}}.Encode()
	if !reflect.DeepEqual(got, []settingsMenuLink{{want, "Group filters"}}) {
		t.Fatal(got, want)
	}
	if v := settingsLinks(t, w.Body.String(), "settings-menu-shortcuts"); !reflect.DeepEqual(v, expected) {
		t.Fatal("menu labels changed with navigation", v)
	}
}

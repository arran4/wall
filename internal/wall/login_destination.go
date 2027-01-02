package wall

import (
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

var cliDeviceLoginPath = regexp.MustCompile(`^(/t/[a-f0-9]{32})?/cli-login$`)
var loginGroupPath = regexp.MustCompile(`^/groups/[a-f0-9]{32}$`)
var loginCardPath = regexp.MustCompile(`^/cards/[a-f0-9]{32}(/fork|/parent-context|/close-review)?$`)
var loginReplacementPath = regexp.MustCompile(`^/cards/[a-f0-9]{32}/posts/[1-9][0-9]{0,18}/replacement$`)

// Only authenticated, read-only UI destinations can be resumed.
func loginDestination(raw string) string {
	if len(raw) > 30000 || !strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, "//") || strings.ContainsAny(raw, "\\\r\n\x00#") {
		return "/"
	}
	u, e := url.ParseRequestURI(raw)
	if e != nil || u.IsAbs() || u.Host != "" || u.User != nil {
		return "/"
	}
	var keys []string
	_, collection := collectionPathLabel(u)
	if !collection && (u.RawPath != "" || strings.Contains(u.EscapedPath(), "%")) {
		return "/"
	}
	switch u.Path {
	case "/":
		keys = []string{"view", "q", "tags", "labels", "offset", "link_query"}
	case "/projects":
		keys = []string{"offset", "q"}
	case "/new":
		keys = []string{"context"}
	case "/groups":
		keys = []string{"q", "prefix", "offset"}
	case settingsIntegrityPath:
		keys = []string{"category"}
	case settingsGroupsPath:
		keys = []string{"group"}
	default:
		if cliDeviceLoginPath.MatchString(u.Path) {
			break
		}
		if _, ok := settingForPath(u.Path); ok {
			break
		}
		if collection {
			keys = []string{"q", "offset", "view"}
			break
		}
		if loginGroupPath.MatchString(u.Path) {
			keys = []string{"q", "offset", "view"}
			break
		}
		if loginReplacementPath.MatchString(u.Path) {
			keys = []string{"discussion_after", "before", "origin"}
			break
		}
		if !loginCardPath.MatchString(u.Path) {
			return "/"
		}
		if strings.HasSuffix(u.Path, "/close-review") {
			keys = []string{"origin", "navigation"}
		} else if strings.HasSuffix(u.Path, "/parent-context") {
			keys = []string{"before", "origin"}
		} else {
			keys = []string{"after", "post_id", "focus", "tab", "origin"}
		}
	}
	params, e := url.ParseQuery(u.RawQuery)
	if e != nil {
		return "/"
	}
	filtered := url.Values{}
	for _, key := range keys {
		for _, v := range params[key] {
			if key == "category" && !integrityCategory(v) {
				continue
			}
			if key == "group" {
				ctx, err := url.ParseRequestURI(v)
				if err != nil || ctx.RawQuery != "" || ctx.IsAbs() || ctx.Host != "" || !queueReturnPath(ctx) || ctx.Path == "/" {
					continue
				}
			}
			if key == "context" {
				if _, e := parseQueueContext(v, true); e != nil {
					continue
				}
			}
			if key == "discussion_after" {
				if n, e := strconv.ParseInt(v, 10, 64); e != nil || n < 0 {
					continue
				}
			}
			if key == "before" {
				if n, e := strconv.ParseInt(v, 10, 64); e != nil || n < 1 {
					continue
				}
			}
			if key == "origin" {
				if _, e := parseQueueOrigin(v); e != nil {
					continue
				}
			}
			if strings.ContainsAny(v, "\r\n\x00") {
				return "/"
			}
			filtered.Add(key, v)
		}
	}
	u.RawQuery = filtered.Encode()
	u.ForceQuery = false
	return u.RequestURI()
}

package wall

import (
	"net/url"
	"strconv"
	"strings"
)

// Summary provenance retains its full canonical reference in href and title.
// The visible label is a bounded readable hint, not a rewritten URL.
func summaryRefLabel(raw string) string {
	u, e := url.Parse(raw)
	if e != nil || u.Hostname() == "" {
		return raw
	}
	host := strings.ToLower(u.Hostname())
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	bounded := func(s string) string {
		r := []rune(s)
		if len(r) > 64 {
			return string(r[:63]) + "…"
		}
		return s
	}
	if host == "chatgpt.com" || host == "chat.openai.com" {
		for i, p := range parts {
			if p == "c" && i+1 < len(parts) {
				if u.Fragment != "" || u.Query().Has("message_id") {
					return "ChatGPT message"
				}
				return "ChatGPT conversation"
			}
		}
		return "ChatGPT reference"
	}
	if host == "github.com" && len(parts) >= 4 {
		if n, err := strconv.ParseUint(parts[3], 10, 64); err == nil && n > 0 {
			switch parts[2] {
			case "issues":
				return bounded(parts[0] + "/" + parts[1] + " issue #" + parts[3])
			case "pull":
				return bounded(parts[0] + "/" + parts[1] + " PR #" + parts[3])
			}
		}
	}
	label := u.Host
	if u.Path != "" && u.Path != "/" {
		label += u.Path
	}
	return bounded(label)
}

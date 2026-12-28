package wall

import "strings"

// Post blocks recognise only explicit fenced code/copy text and quoted lines.
// All fields are plain strings for contextual escaping by html/template.
// Stored post text and MCP representations are not changed.
type postBlock struct {
	Kind     string
	Language string
	Text     string
}

func postLineSyntax(line string) string {
	return strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
}

func postFence(line string) (int, string) {
	line = postLineSyntax(line)
	n := 0
	for n < len(line) && line[n] == '`' {
		n++
	}
	if n < 3 {
		return 0, ""
	}
	label := strings.TrimSpace(line[n:])
	if len(label) > 32 {
		return 0, ""
	}
	for _, ch := range label {
		if !(ch >= 'a' && ch <= 'z' || ch >= 'A' && ch <= 'Z' || ch >= '0' && ch <= '9' || strings.ContainsRune("_.+-", ch)) {
			return 0, ""
		}
	}
	return n, label
}

func postFenceEnd(line string, n int) bool {
	line = postLineSyntax(line)
	i := 0
	for i < len(line) && line[i] == '`' {
		i++
	}
	return i >= n && strings.Trim(line[i:], " \t") == ""
}

// A lone ">" is a quoted empty line. Require whitespace after the marker
// otherwise, so shell prompts and other uses of > stay literal.
func postQuoteLine(line string) (string, bool) {
	syntax := postLineSyntax(line)
	if syntax == ">" {
		return line[1:], true
	}
	if strings.HasPrefix(line, "> ") || strings.HasPrefix(line, ">\t") {
		return line[2:], true
	}
	return "", false
}

func postBlocks(body string) []postBlock {
	var out []postBlock
	var plain strings.Builder
	flushPlain := func() {
		if plain.Len() != 0 {
			out = append(out, postBlock{Kind: "text", Text: plain.String()})
			plain.Reset()
		}
	}
	lines := strings.SplitAfter(body, "\n")
	for i := 0; i < len(lines); {
		if n, language := postFence(lines[i]); n != 0 {
			j := i + 1
			for j < len(lines) && !postFenceEnd(lines[j], n) {
				j++
			}
			if j == len(lines) {
				// Incomplete fences are literal, including their markers.
				plain.WriteString(strings.Join(lines[i:], ""))
				break
			}
			flushPlain()
			kind := "code"
			if language == "copy" {
				kind, language = "copy", ""
			}
			out = append(out, postBlock{
				Kind: kind, Language: language, Text: strings.Join(lines[i+1:j], ""),
			})
			i = j + 1
			continue
		}
		if text, ok := postQuoteLine(lines[i]); ok {
			flushPlain()
			var quote strings.Builder
			quote.WriteString(text)
			i++
			for i < len(lines) {
				text, ok = postQuoteLine(lines[i])
				if !ok {
					break
				}
				quote.WriteString(text)
				i++
			}
			out = append(out, postBlock{Kind: "quote", Text: quote.String()})
			continue
		}
		plain.WriteString(lines[i])
		i++
	}
	flushPlain()
	return out
}

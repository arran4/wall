package wall

import (
	"regexp"
	"strconv"
	"strings"
)

var cardQueryPrefix = regexp.MustCompile("(?i)^\\s*(?:(?:not\\s+)|(?:\\(\\s*))*(?:text|tag|label|status|read|unread|deferred|link\\.[a-z]+)\\s*\\(")

func isCardQuery(input string) bool {
	return strings.HasPrefix(strings.TrimSpace(input), "=") || cardQueryPrefix.MatchString(input) || isLinkQuery(input)
}

// Functional groups are used by the public repos/stars catalogue: =AND(...).
// Infix expressions remain supported by the shared query parser.
func functionalQuery(p *tagQueryParser, depth int) (string, error) {
	if depth > 24 || p.i >= len(p.tokens) {
		return "", ErrInvalid
	}
	token := p.tokens[p.i]
	p.i++
	op := strings.ToUpper(token.text)
	if token.quoted || (op != "AND" && op != "OR" && op != "NOT") {
		return p.atom(p, token)
	}
	if !p.take("(") {
		return "", ErrInvalid
	}
	child, err := functionalQuery(p, depth+1)
	if err != nil {
		return "", err
	}
	if op == "NOT" {
		if !p.take(")") {
			return "", ErrInvalid
		}
		return p.negate(child), nil
	}
	for !p.take(")") {
		next, err := functionalQuery(p, depth+1)
		if err != nil {
			return "", err
		}
		child = p.combine(op, child, next)
	}
	return child, nil
}

func canonicalCombine(op, left, right string) string {
	if strings.HasPrefix(left, op+"(") && strings.HasSuffix(left, ")") {
		return left[:len(left)-1] + " " + right + ")"
	}
	return op + "(" + left + " " + right + ")"
}

func parseCardExpression(input string, atom func(*tagQueryParser, queryToken) (string, error), canonical bool) (string, []any, error) {
	input = strings.TrimSpace(input)
	functional := strings.HasPrefix(input, "=")
	if functional {
		input = strings.TrimSpace(input[1:])
	}
	tokens, err := tokenizeQuery(input, maxCardSearch, 384)
	if err != nil || len(tokens) == 0 {
		return "", nil, ErrInvalid
	}
	p := newSQLQueryParser(tokens, atom)
	if canonical {
		p.combine = canonicalCombine
		p.negate = func(child string) string { return "NOT(" + child + ")" }
	}
	var result string
	if functional {
		result, err = functionalQuery(&p, 0)
		// As in the catalogue, adjacent top-level conditions mean AND.
		for err == nil && p.i < len(tokens) {
			var next string
			next, err = functionalQuery(&p, 0)
			result = p.combine("AND", result, next)
		}
	} else {
		result, err = p.or(0)
	}
	if err != nil || p.i != len(tokens) {
		return "", nil, ErrInvalid
	}
	return result, p.args, nil
}

func cardUnreadPredicate(p Principal) (string, []any) {
	return "(COALESCE((SELECT last_post FROM reads WHERE card_id=c.id AND actor=?),0)<0 OR EXISTS(SELECT 1 FROM posts x WHERE x.card_id=c.id AND x.actor!=? AND (? OR x.private=0 OR x.actor=?) AND x.id>COALESCE((SELECT last_post FROM reads WHERE card_id=c.id AND actor=?),0)))", []any{p.ID, p.ID, p.Owner, p.ID, p.ID}
}

func cardTextPredicate(p Principal, text string) (string, []any) {
	v := strings.ToLower(text)
	return "(instr(lower(c.title),?)>0 OR instr(lower(c.external_id),?)>0 OR instr(lower(c.link),?)>0 OR EXISTS(SELECT 1 FROM resource_links r WHERE r.card_id=c.id AND instr(lower(" + resourceURLExpression + "),?)>0) OR EXISTS(SELECT 1 FROM card_links l WHERE l.card_id=c.id AND (instr(lower(l.url),?)>0 OR instr(lower(l.label),?)>0)) OR EXISTS(SELECT 1 FROM posts x WHERE x.card_id=c.id AND (? OR x.private=0 OR x.actor=?) AND instr(lower(x.body),?)>0))", []any{v, v, v, v, v, v, p.Owner, p.ID, v}
}

func cardAtomValue(p *tagQueryParser, token queryToken) (string, string, error) {
	kind := strings.ToLower(token.text)
	if token.quoted || !p.take("(") {
		return "", "", ErrInvalid
	}
	var parts []string
	for !p.take(")") {
		if p.i >= len(p.tokens) || (!p.tokens[p.i].quoted && p.tokens[p.i].text == "(") {
			return "", "", ErrInvalid
		}
		parts = append(parts, p.tokens[p.i].text)
		p.i++
	}
	if len(parts) > 1 && kind != "text" {
		return "", "", ErrInvalid
	}
	value := strings.Join(parts, " ")
	switch kind {
	case "read", "unread", "deferred":
		if len(parts) != 0 {
			return "", "", ErrInvalid
		}
	case "tag", "label":
		if !tagRE.MatchString(value) || strings.HasPrefix(value, "defer:") {
			return "", "", ErrInvalid
		}
	case "status":
		value = strings.ToLower(value)
		if !statusValid(value) {
			return "", "", ErrInvalid
		}
	case "text":
		if strings.TrimSpace(value) == "" || len(value) > 2048 {
			return "", "", ErrInvalid
		}
	default:
		if !strings.HasPrefix(kind, "link.") || len(parts) != 1 {
			return "", "", ErrInvalid
		}
	}
	return kind, value, nil
}

func compileCardSearch(p Principal, input string, now int64) (string, []any, error) {
	if input == "" {
		return "", nil, nil
	}
	if len(input) > maxCardSearch {
		return "", nil, ErrInvalid
	}
	if !isCardQuery(input) {
		if len(input) > 2048 {
			return "", nil, ErrInvalid
		}
		q, args := cardTextPredicate(p, input)
		return q, args, nil
	}
	return parseCardExpression(input, func(parser *tagQueryParser, token queryToken) (string, error) {
		if !token.quoted && strings.HasPrefix(strings.ToLower(token.text), "link.") {
			return linkPredicate(parser, token)
		}
		kind, value, err := cardAtomValue(parser, token)
		if err != nil {
			return "", err
		}
		switch kind {
		case "status":
			parser.args = append(parser.args, value)
			return "c.status=?", nil
		case "tag":
			parser.args = append(parser.args, value)
			return "EXISTS(SELECT 1 FROM tags WHERE card_id=c.id AND tag=?)", nil
		case "label":
			parser.args = append(parser.args, value)
			return "EXISTS(SELECT 1 FROM card_labels WHERE card_id=c.id AND label=?)", nil
		case "text":
			q, args := cardTextPredicate(p, value)
			parser.args = append(parser.args, args...)
			return q, nil
		case "read", "unread":
			q, args := cardUnreadPredicate(p)
			parser.args = append(parser.args, args...)
			if kind == "read" {
				return "(NOT " + q + ")", nil
			}
			return q, nil
		case "deferred":
			parser.args = append(parser.args, now)
			return "c.defer_until>?", nil
		default:
			return "", ErrInvalid
		}
	}, false)
}

func canonicalCardSearch(input string) (string, error) {
	if input == "" {
		return "", nil
	}
	if !isCardQuery(input) {
		return "Text(" + strconv.Quote(input) + ")", nil
	}
	if _, _, err := compileCardSearch(owner, input, 0); err != nil {
		return "", err
	}
	out, _, err := parseCardExpression(input, func(p *tagQueryParser, t queryToken) (string, error) {
		kind, value, err := cardAtomValue(p, t)
		if err != nil {
			return "", err
		}
		if kind == "read" || kind == "unread" || kind == "deferred" {
			return kind + "()", nil
		}
		return kind + "(" + strconv.Quote(value) + ")", nil
	}, true)
	return out, err
}

func canonicalLegacyExpression(input, kind string) (string, error) {
	if input == "" {
		return "", nil
	}
	if _, _, err := compileTagQuery(input, kind == "Label"); err != nil {
		return "", err
	}
	tokens, err := tokenizeTagQuery(input)
	if err != nil || len(tokens) == 0 {
		return "", err
	}
	p := newSQLQueryParser(tokens, func(_ *tagQueryParser, t queryToken) (string, error) {
		return kind + "(" + strconv.Quote(t.text) + ")", nil
	})
	p.combine = canonicalCombine
	p.negate = func(child string) string { return "NOT(" + child + ")" }
	v, err := p.or(0)
	return v, err
}

func combineSearchParts(parts ...string) string {
	var nonempty []string
	for _, part := range parts {
		if part != "" {
			nonempty = append(nonempty, part)
		}
	}
	if len(nonempty) == 0 {
		return ""
	}
	if len(nonempty) == 1 {
		return "=" + nonempty[0]
	}
	return "=AND(" + strings.Join(nonempty, " ") + ")"
}

// Legacy bookmarked URLs and stored shortcuts still mean the conjunction of
// their old fields. Expose that same predicate in the single search box.
func combineLegacySearch(search, tags, labels string) (string, error) {
	if tags == "" && labels == "" {
		return search, nil
	}
	q, e := canonicalCardSearch(search)
	if e != nil {
		return "", e
	}
	t, e := canonicalLegacyExpression(tags, "Tag")
	if e != nil {
		return "", e
	}
	l, e := canonicalLegacyExpression(labels, "Label")
	if e != nil {
		return "", e
	}
	return combineSearchParts(q, t, l), nil
}

func addCardSearchTerm(search, field, value string, exclude bool) (string, error) {
	switch strings.ToLower(field) {
	case "status", "tag", "label", "text", "link.host", "link.path", "link.scheme", "link.type":
	case "read", "unread", "deferred":
		value = ""
	default:
		return "", ErrInvalid
	}
	term := field + "(" + strconv.Quote(value) + ")"
	if value == "" && (field == "read" || field == "unread" || field == "deferred") {
		term = field + "()"
	}
	if _, _, err := compileCardSearch(owner, "="+term, 0); err != nil {
		return "", err
	}
	q, err := canonicalCardSearch(search)
	if err != nil {
		return "", err
	}
	if exclude {
		term = "NOT(" + term + ")"
	}
	return combineSearchParts(q, term), nil
}

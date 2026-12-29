package wall

import (
	"strconv"
	"strings"
)

type queryToken struct {
	text   string
	quoted bool
}

// Queries are bounded, with explicit NOT > AND > OR precedence. Atoms are
// exact existing tag syntax. Quotes permit literal names such as "AND".
func tokenizeTagQuery(input string) ([]queryToken, error) {
	if len(input) > 512 {
		return nil, ErrInvalid
	}
	var out []queryToken
	for i := 0; i < len(input); {
		if strings.ContainsRune(" \t\r\n", rune(input[i])) {
			i++
			continue
		}
		if len(out) >= 64 {
			return nil, ErrInvalid
		}
		start := i
		switch input[i] {
		case '(', ')':
			out = append(out, queryToken{text: input[i : i+1]})
			i++
		case '"':
			i++
			for i < len(input) && input[i] != '"' {
				if input[i] == '\\' {
					i++
				}
				i++
			}
			if i >= len(input) {
				return nil, ErrInvalid
			}
			i++
			value, e := strconv.Unquote(input[start:i])
			if e != nil {
				return nil, ErrInvalid
			}
			out = append(out, queryToken{text: value, quoted: true})
		default:
			for i < len(input) && !strings.ContainsRune(" \t\r\n()", rune(input[i])) {
				i++
			}
			out = append(out, queryToken{text: input[start:i]})
		}
	}
	return out, nil
}

type tagQueryParser struct {
	tokens []queryToken
	i      int
	atom   func(*tagQueryParser, queryToken) (string, error)
	args   []any
}

func (p *tagQueryParser) take(op string) bool {
	if p.i < len(p.tokens) && !p.tokens[p.i].quoted && strings.EqualFold(p.tokens[p.i].text, op) {
		p.i++
		return true
	}
	return false
}
func (p *tagQueryParser) or(depth int) (string, error) {
	left, e := p.and(depth)
	if e != nil {
		return "", e
	}
	for p.take("OR") {
		right, e := p.and(depth)
		if e != nil {
			return "", e
		}
		left = "(" + left + " OR " + right + ")"
	}
	return left, nil
}
func (p *tagQueryParser) and(depth int) (string, error) {
	left, e := p.unary(depth)
	if e != nil {
		return "", e
	}
	for p.take("AND") {
		right, e := p.unary(depth)
		if e != nil {
			return "", e
		}
		left = "(" + left + " AND " + right + ")"
	}
	return left, nil
}
func (p *tagQueryParser) unary(depth int) (string, error) {
	if depth > 16 || p.i >= len(p.tokens) {
		return "", ErrInvalid
	}
	if p.take("NOT") {
		child, e := p.unary(depth + 1)
		if e != nil {
			return "", e
		}
		return "(NOT " + child + ")", nil
	}
	if p.take("(") {
		child, e := p.or(depth + 1)
		if e != nil || !p.take(")") {
			return "", ErrInvalid
		}
		return child, nil
	}
	token := p.tokens[p.i]
	p.i++
	if !token.quoted && (strings.EqualFold(token.text, "AND") || strings.EqualFold(token.text, "OR")) {
		return "", ErrInvalid
	}
	return p.atom(p, token)
}

func compileTagQuery(input string, labels bool) (string, []any, error) {
	tokens, e := tokenizeTagQuery(input)
	if e != nil {
		return "", nil, e
	}
	if len(tokens) == 0 {
		return "", nil, nil
	}
	atom := "EXISTS(SELECT 1 FROM tags WHERE card_id=c.id AND tag=?)"
	if labels {
		atom = "EXISTS(SELECT 1 FROM card_labels WHERE card_id=c.id AND label=?)"
	}
	p := tagQueryParser{tokens: tokens, atom: func(p *tagQueryParser, token queryToken) (string, error) {
		if !tagRE.MatchString(token.text) || strings.HasPrefix(token.text, "defer:") {
			return "", ErrInvalid
		}
		p.args = append(p.args, token.text)
		return atom, nil
	}}
	query, e := p.or(0)
	if e != nil || p.i != len(tokens) {
		return "", nil, ErrInvalid
	}
	return "(" + query + ")", p.args, nil
}

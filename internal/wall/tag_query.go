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
	return tokenizeQuery(input, 512, 64)
}
func tokenizeQuery(input string, maxLength, maxTokens int) ([]queryToken, error) {
	if len(input) > maxLength {
		return nil, ErrInvalid
	}
	var out []queryToken
	for i := 0; i < len(input); {
		if strings.ContainsRune(" \t\r\n", rune(input[i])) {
			i++
			continue
		}
		if len(out) >= maxTokens {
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

type queryParser[T any] struct {
	tokens  []queryToken
	i       int
	atom    func(*queryParser[T], queryToken) (T, error)
	combine func(string, T, T) T
	negate  func(T) T
	args    []any
}

func (p *queryParser[T]) take(op string) bool {
	if p.i < len(p.tokens) && !p.tokens[p.i].quoted && strings.EqualFold(p.tokens[p.i].text, op) {
		p.i++
		return true
	}
	return false
}
func (p *queryParser[T]) or(depth int) (T, error) {
	var zero T
	left, e := p.and(depth)
	if e != nil {
		return zero, e
	}
	for p.take("OR") {
		right, e := p.and(depth)
		if e != nil {
			return zero, e
		}
		left = p.combine("OR", left, right)
	}
	return left, nil
}
func (p *queryParser[T]) and(depth int) (T, error) {
	var zero T
	left, e := p.unary(depth)
	if e != nil {
		return zero, e
	}
	for p.take("AND") {
		right, e := p.unary(depth)
		if e != nil {
			return zero, e
		}
		left = p.combine("AND", left, right)
	}
	return left, nil
}
func (p *queryParser[T]) unary(depth int) (T, error) {
	var zero T
	if depth > 16 || p.i >= len(p.tokens) {
		return zero, ErrInvalid
	}
	if p.take("NOT") {
		child, e := p.unary(depth + 1)
		if e != nil {
			return zero, e
		}
		return p.negate(child), nil
	}
	if p.take("(") {
		child, e := p.or(depth + 1)
		if e != nil || !p.take(")") {
			return zero, ErrInvalid
		}
		return child, nil
	}
	token := p.tokens[p.i]
	p.i++
	if !token.quoted && (strings.EqualFold(token.text, "AND") || strings.EqualFold(token.text, "OR")) {
		return zero, ErrInvalid
	}
	return p.atom(p, token)
}

type tagQueryParser = queryParser[string]

func newSQLQueryParser(tokens []queryToken, atom func(*tagQueryParser, queryToken) (string, error)) tagQueryParser {
	return tagQueryParser{tokens: tokens, atom: atom, combine: func(op, left, right string) string { return "(" + left + " " + op + " " + right + ")" }, negate: func(child string) string { return "(NOT " + child + ")" }}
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
	p := newSQLQueryParser(tokens, func(p *tagQueryParser, token queryToken) (string, error) {
		if !tagRE.MatchString(token.text) || strings.HasPrefix(token.text, "defer:") {
			return "", ErrInvalid
		}
		p.args = append(p.args, token.text)
		return atom, nil
	})
	query, e := p.or(0)
	if e != nil || p.i != len(tokens) {
		return "", nil, ErrInvalid
	}
	return "(" + query + ")", p.args, nil
}

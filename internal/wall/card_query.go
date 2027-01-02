package wall

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

var cardQueryPrefix = regexp.MustCompile("(?i)^\\s*(?:(?:not\\s+)|(?:\\(\\s*))*(?:text|word|exactword|tag|label|status|read|unread|new|readstate|deferred|assigned|triagepending|claimable|working|postoutcome|(?:updated|created)\\.(?:before|after)|actionfor|attentionfor|assignedto|post\\.(?:label|labels)|link\\.[a-z]+)\\s*\\(")

// A leading equals with one bare word is a text-search shorthand, not an
// invalid formula. Reserved predicate/operator names still describe an
// incomplete formula; explicit calls (including unknown ones) never fall back
// to text. Apply this above the shared compiler and canonical projection.
var bareCardSearchWord = regexp.MustCompile("^[\\pL\\pN][\\pL\\pN_.:-]*$")

func normalizeCardSearch(input string) string {
	trimmed := strings.TrimSpace(input)
	if !strings.HasPrefix(trimmed, "=") {
		return input
	}
	word := strings.TrimSpace(trimmed[1:])
	if !bareCardSearchWord.MatchString(word) {
		return input
	}
	// New operators must preserve previously valid bare-equals literal queries.
	if strings.EqualFold(word, "word") || strings.EqualFold(word, "exactword") {
		return word
	}
	if cardQueryPrefix.MatchString(word + "(") {
		return input
	}
	switch strings.ToLower(word) {
	case "and", "or", "not", "orderby":
		return input
	}
	return word
}

func isCardQuery(input string) bool {
	input = normalizeCardSearch(input)
	return strings.HasPrefix(strings.TrimSpace(input), "=") || cardQueryPrefix.MatchString(input) || isLinkQuery(input)
}

// Functional groups are used by the public repos/stars catalogue: =AND(...).
// Infix expressions remain supported by the shared query parser.
func functionalQuery[T any](p *queryParser[T], depth int) (T, error) {
	var zero T
	if depth > 24 || p.i >= len(p.tokens) {
		return zero, ErrInvalid
	}
	token := p.tokens[p.i]
	p.i++
	op := strings.ToUpper(token.text)
	if token.quoted || (op != "AND" && op != "OR" && op != "NOT") {
		return p.atom(p, token)
	}
	if !p.take("(") {
		return zero, ErrInvalid
	}
	child, err := functionalQuery(p, depth+1)
	if err != nil {
		return zero, err
	}
	if op == "NOT" {
		if !p.take(")") {
			return zero, ErrInvalid
		}
		return p.negate(child), nil
	}
	for !p.take(")") {
		p.take(",")
		next, err := functionalQuery(p, depth+1)
		if err != nil {
			return zero, err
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

// cardSort contains only values from the enumerated field and direction set.
// SQL identifiers are selected here, never copied from caller input.
type cardSort struct {
	field, direction string
}

func (s cardSort) columnDirection() (string, string) {
	switch s.field {
	case "created":
		return "c.created", s.direction
	case "title":
		return "c.title COLLATE NOCASE", s.direction
	case "status":
		return "c.status", s.direction
	case "deferred":
		return timedDueColumn, s.direction
	case "updated":
		return "c.updated", s.direction
	default:
		return "c.updated", "desc"
	}
}
func (s cardSort) sql() string {
	column, direction := s.columnDirection()
	// ID tie-break follows the primary direction so reversing the order reverses the entire total order.
	return column + " " + strings.ToUpper(direction) + ",c.id " + strings.ToUpper(direction)
}

func (s cardSort) formula() string {
	if s.field == "" {
		return ""
	}
	return "OrderBy(" + s.field + "," + s.direction + ")"
}

// Functional group arguments may use commas or the catalogue's original
// spaces. Split commas after a closing group/atom, not within a text or URL.
func functionalTokens(tokens []queryToken) []queryToken {
	out := make([]queryToken, 0, len(tokens))
	for _, token := range tokens {
		if len(out) > 0 && out[len(out)-1].text == ")" && !out[len(out)-1].quoted && !token.quoted && strings.HasPrefix(token.text, ",") {
			out = append(out, queryToken{text: ","})
			token.text = strings.TrimPrefix(token.text, ",")
			if token.text == "" {
				continue
			}
		}
		out = append(out, token)
	}
	return out
}

// A sort directive is allowed exactly once, as the final top-level clause
// of a formula. It cannot occur inside AND, OR, NOT or another predicate.
func extractCardSort(tokens []queryToken, functional bool) ([]queryToken, cardSort, error) {
	var order cardSort
	depth := 0
	for i, t := range tokens {
		if t.quoted {
			continue
		}
		switch t.text {
		case "(":
			depth++
		case ")":
			depth--
		}
		if !strings.EqualFold(t.text, "orderby") || depth != 0 {
			continue
		}
		if !functional || i+3 >= len(tokens) || tokens[i+1].quoted || tokens[i+1].text != "(" || tokens[len(tokens)-1].quoted || tokens[len(tokens)-1].text != ")" {
			return nil, order, ErrInvalid
		}
		args := []string{}
		for _, arg := range tokens[i+2 : len(tokens)-1] {
			if arg.quoted || strings.ContainsAny(arg.text, "()") {
				return nil, order, ErrInvalid
			}
			args = append(args, arg.text)
		}
		raw := strings.Join(args, " ")
		var split []string
		if strings.Contains(raw, ",") {
			split = strings.Split(raw, ",")
		} else {
			split = strings.Fields(raw)
		}
		if len(split) != 2 {
			return nil, order, ErrInvalid
		}
		order.field, order.direction = strings.ToLower(strings.TrimSpace(split[0])), strings.ToLower(strings.TrimSpace(split[1]))
		if !validCardSortField(order.field) {
			return nil, cardSort{}, ErrInvalid
		}
		if order.direction != "asc" && order.direction != "desc" {
			return nil, cardSort{}, ErrInvalid
		}
		return tokens[:i], order, nil
	}
	return tokens, order, nil
}

func parseCardExpression(input string, atom func(*tagQueryParser, queryToken) (string, error), canonical bool) (string, []any, cardSort, error) {
	input = strings.TrimSpace(input)
	functional := strings.HasPrefix(input, "=")
	if functional {
		input = strings.TrimSpace(input[1:])
	}
	tokens, err := tokenizeQuery(input, maxCardSearch, 384)
	if err != nil || len(tokens) == 0 {
		return "", nil, cardSort{}, ErrInvalid
	}
	tokens, order, err := extractCardSort(tokens, functional)
	if err != nil {
		return "", nil, cardSort{}, err
	}
	if len(tokens) == 0 {
		return "", nil, order, nil
	}
	if functional {
		tokens = functionalTokens(tokens)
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
		return "", nil, cardSort{}, ErrInvalid
	}
	return result, p.args, order, nil
}

func cardUnreadPredicate(p Principal) (string, []any) {
	return "(COALESCE((SELECT last_post FROM reads WHERE card_id=c.id AND actor=?),0)<0 OR EXISTS(SELECT 1 FROM posts x WHERE x.card_id=c.id AND x.actor!=? AND (? OR x.private=0 OR x.actor=?) AND x.id>COALESCE((SELECT last_post FROM reads WHERE card_id=c.id AND actor=?),0)))", []any{p.ID, p.ID, p.Owner, p.ID, p.ID}
}

func cardFreshPredicate(p Principal) (string, []any) {
	return "(NOT EXISTS(SELECT 1 FROM reads WHERE card_id=c.id AND actor=?) AND NOT EXISTS(SELECT 1 FROM posts x WHERE x.card_id=c.id AND x.actor=?))", []any{p.ID, p.ID}
}

func cardReadStatePredicate(p Principal, state string) (string, []any) {
	unread, args := cardUnreadPredicate(p)
	if state == "read" {
		return "(NOT " + unread + ")", args
	}
	fresh, freshArgs := cardFreshPredicate(p)
	if state == "unread" {
		fresh = "NOT " + fresh
	}
	return "(" + unread + " AND " + fresh + ")", append(args, freshArgs...)
}

func cardAssignmentPredicate(p Principal, pending bool) (string, []any) {
	filter := "EXISTS(SELECT 1 FROM card_assignments x WHERE x.card_id=c.id"
	if pending {
		filter += " AND x.pending=1"
	}
	if !p.Owner {
		filter += " AND x.agent_id=? AND EXISTS(SELECT 1 FROM agent_tags a JOIN agents g ON g.id=a.agent_id JOIN tags t ON t.tag=a.tag WHERE a.agent_id=x.agent_id AND a.tag=x.tag AND g.revoked=0 AND t.card_id=x.card_id)"
		return filter + ")", []any{p.ID}
	}
	return filter + ")", nil
}

func cardTextPredicate(p Principal, text string) (string, []any) {
	return cardSearchPredicate(p, strings.ToLower(text), "text")
}

// Keep field selection and visibility guards identical for Text and Word.
// Only the per-field matching operation changes. All identifiers below are
// fixed source constants and every user-supplied operand is a SQL parameter.
func cardSearchPredicate(p Principal, value string, mode string) (string, []any) {
	match := func(column string) string {
		if mode == "exactword" {
			return "wall_word_match(" + column + ",?,0)=1"
		}
		if mode == "word" {
			return "wall_word_match(" + column + ",?,1)=1"
		}
		return "instr(lower(" + column + "),?)>0"
	}
	return "(" + match("c.title") + " OR " + match("c.external_id") +
			" OR EXISTS(SELECT 1 FROM card_reference_revisions n WHERE n.card_id=c.id AND n.revision=(SELECT MAX(n2.revision) FROM card_reference_revisions n2 WHERE n2.card_id=c.id) AND (" + match("n.description") + " OR " + match("n.body") + "))" +
			" OR EXISTS(SELECT 1 FROM resource_links r WHERE r.card_id=c.id AND " + match(resourceURLExpression) + ")" +
			" OR EXISTS(SELECT 1 FROM card_links l WHERE l.card_id=c.id AND (" + match("l.url") + " OR " + match("l.label") + "))" +
			" OR EXISTS(SELECT 1 FROM posts x WHERE x.card_id=c.id AND (? OR x.private=0 OR x.actor=?) AND " + match("x.body") + ")" +
			" OR EXISTS(SELECT 1 FROM attachments i LEFT JOIN posts p ON p.id=i.post_id WHERE COALESCE(i.card_id,p.card_id)=c.id AND (i.card_id IS NOT NULL OR ? OR p.private=0 OR p.actor=?) AND (" + match("i.name") + " OR " + match("i.mime") + ")))",
		[]any{value, value, value, value, value, value, value, p.Owner, p.ID, value, p.Owner, p.ID, value, value}
}

func cardAtomValue[T any](p *queryParser[T], token queryToken) (string, string, error) {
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
	case "read", "unread", "new", "deferred", "assigned", "triagepending", "claimable", "working":
		if len(parts) != 0 {
			return "", "", ErrInvalid
		}
	case "tag", "label", "post.label":
		if !tagRE.MatchString(value) || strings.HasPrefix(value, "defer:") {
			return "", "", ErrInvalid
		}
	case "readstate":
		value = strings.ToLower(value)
		if value != "new" && value != "unread" && value != "read" {
			return "", "", ErrInvalid
		}
	case "postoutcome":
		value = strings.ToLower(value)
		if value != "completed" && value != "superseded" && value != "skipped" {
			return "", "", ErrInvalid
		}
	case "post.labels":
		if _, _, e := compilePostLabelQuery(owner, value, true); e != nil {
			return "", "", e
		}
	case "status":
		value = canonicalStatus(strings.ToLower(value))
		if !statusValid(value) {
			return "", "", ErrInvalid
		}
	case "attentionfor":
		if value != "owner" && value != "me" {
			return "", "", ErrInvalid
		}
	case "actionfor":
		value = strings.ToLower(value)
		if value != "me" && !nextActorValid(value) {
			return "", "", ErrInvalid
		}
	case "assignedto":
		if len(value) != 32 || !regexp.MustCompile(`^[0-9a-f]+$`).MatchString(value) {
			return "", "", ErrInvalid
		}
	case "updated.before", "updated.after", "created.before", "created.after", "unread.before", "unread.after":
		instant, e := parseQueryInstant(value)
		if e != nil {
			return "", "", e
		}
		value = instant.UTC().Format(time.RFC3339Nano)
	case "word", "exactword":
		if !validCardWord(value) {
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
	q, args, _, e := compileCardSearchOrder(p, input, now)
	return q, args, e
}

func compileCardSearchOrder(p Principal, input string, now int64) (string, []any, cardSort, error) {
	if input == "" {
		return "", nil, cardSort{}, nil
	}
	if len(input) > maxCardSearch {
		return "", nil, cardSort{}, ErrInvalid
	}
	input = normalizeCardSearch(input)
	if !isCardQuery(input) {
		if len(input) > 2048 {
			return "", nil, cardSort{}, ErrInvalid
		}
		q, args := cardTextPredicate(p, input)
		return q, args, cardSort{}, nil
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
		case "updated.before", "updated.after", "created.before", "created.after", "unread.before", "unread.after":
			instant, e := parseQueryInstant(value)
			if e != nil {
				return "", e
			}
			column, op := "c.updated", "<"
			if strings.HasPrefix(kind, "created.") {
				column = "c.created"
			}
			if strings.HasSuffix(kind, ".after") {
				op = ">"
			}
			if strings.HasPrefix(kind, "unread.") {
				q, args := cardUnreadSincePredicate(p, op, instant.UnixMilli())
				parser.args = append(parser.args, args...)
				return q, nil
			}
			parser.args = append(parser.args, instant.UnixMilli())
			return column + op + "?", nil
		case "postoutcome":
			parser.args = append(parser.args, p.Owner, p.ID, value)
			return "EXISTS(SELECT 1 FROM posts x JOIN post_done d ON d.post_id=x.id WHERE x.card_id=c.id AND (? OR x.private=0 OR x.actor=?) AND d.outcome=?)", nil
		case "status":
			parser.args = append(parser.args, value)
			return "c.status=?", nil
		case "tag":
			parser.args = append(parser.args, value)
			return "EXISTS(SELECT 1 FROM tags WHERE card_id=c.id AND tag=?)", nil
		case "label":
			parser.args = append(parser.args, value)
			return "EXISTS(SELECT 1 FROM card_labels WHERE card_id=c.id AND label=?)", nil
		case "post.label", "post.labels":
			q, args, e := compilePostLabelQuery(p, value, kind == "post.labels")
			parser.args = append(parser.args, args...)
			return q, e
		case "word", "exactword":
			q, args := cardSearchPredicate(p, value, kind)
			parser.args = append(parser.args, args...)
			return q, nil
		case "text":
			q, args := cardTextPredicate(p, value)
			parser.args = append(parser.args, args...)
			return q, nil
		case "read", "unread", "new":
			q, args := cardUnreadPredicate(p)
			parser.args = append(parser.args, args...)
			if kind == "read" {
				return "(NOT " + q + ")", nil
			}
			return q, nil
		case "readstate":
			q, args := cardReadStatePredicate(p, value)
			parser.args = append(parser.args, args...)
			return q, nil
		case "assigned", "triagepending":
			q, args := cardAssignmentPredicate(p, kind == "triagepending")
			parser.args = append(parser.args, args...)
			return q, nil
		case "working":
			q, args := activityPredicate(p, now)
			parser.args = append(parser.args, args...)
			return q, nil
		case "claimable":
			q, args := claimablePredicate(p)
			parser.args = append(parser.args, args...)
			return q, nil
		case "attentionfor":
			q, args, e := ownerAttentionPredicate(p, value)
			parser.args = append(parser.args, args...)
			return q, e
		case "actionfor":
			q, args, e := actionForPredicate(p, value, now)
			parser.args = append(parser.args, args...)
			return q, e
		case "assignedto":
			if !p.Owner && value != p.ID {
				return "", ErrScope
			}
			parser.args = append(parser.args, value)
			q := "EXISTS(SELECT 1 FROM card_assignments x WHERE x.card_id=c.id AND x.agent_id=?)"
			if !p.Owner {
				own, args := cardAssignmentPredicate(p, false)
				parser.args = append(parser.args, args...)
				q = "(" + q + " AND " + own + ")"
			}
			return q, nil
		case "deferred":
			return "c.status='hold'", nil
		default:
			return "", ErrInvalid
		}
	}, false)
}

func canonicalCardSearch(input string) (string, cardSort, error) {
	input = normalizeCardSearch(input)
	if input == "" {
		return "", cardSort{}, nil
	}
	if !isCardQuery(input) {
		return "Text(" + strconv.Quote(input) + ")", cardSort{}, nil
	}
	if _, _, err := compileCardSearch(owner, input, 0); err != nil {
		return "", cardSort{}, err
	}
	out, _, order, err := parseCardExpression(input, func(p *tagQueryParser, t queryToken) (string, error) {
		kind, value, err := cardAtomValue(p, t)
		if err != nil {
			return "", err
		}
		if kind == "deferred" {
			return "status(\"hold\")", nil
		}
		if kind == "status" {
			value = canonicalStatus(value)
		}
		if kind == "read" || kind == "unread" || kind == "new" || kind == "assigned" || kind == "triagepending" || kind == "claimable" || kind == "working" {
			return kind + "()", nil
		}
		return kind + "(" + strconv.Quote(value) + ")", nil
	}, true)
	return out, order, err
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
	q, order, e := canonicalCardSearch(search)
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
	return withCardSort(combineSearchParts(q, t, l), order), nil
}

func addCardSearchTerm(search, field, value string, exclude bool) (string, error) {
	field = strings.ToLower(field)
	switch field {
	case "status", "tag", "label", "text", "word", "exactword", "link.host", "link.path", "link.scheme", "link.type", "link.featured", "actionfor", "attentionfor", "assignedto", "post.label", "post.labels", "postoutcome", "updated.before", "updated.after", "created.before", "created.after", "unread.before", "unread.after", "readstate":
	case "read", "unread", "new", "deferred", "assigned", "triagepending", "claimable", "working":
		value = ""
	default:
		return "", ErrInvalid
	}
	term := field + "(" + strconv.Quote(value) + ")"
	if value == "" && (field == "read" || field == "unread" || field == "new" || field == "deferred" || field == "assigned" || field == "triagepending" || field == "claimable" || field == "working") {
		term = field + "()"
	}
	if _, _, err := compileCardSearch(owner, "="+term, 0); err != nil {
		return "", err
	}
	q, order, err := canonicalCardSearch(search)
	if err != nil {
		return "", err
	}
	if exclude {
		term = "NOT(" + term + ")"
	}
	return withCardSort(combineSearchParts(q, term), order), nil
}

func withCardSort(formula string, order cardSort) string {
	if order.field == "" {
		return formula
	}
	if formula == "" {
		return "=" + order.formula()
	}
	return formula + " " + order.formula()
}

package wall

import (
	"slices"
	"strconv"
	"strings"
)

type querySortOption struct{ Value, Name string }

var querySortOptions = []querySortOption{{"updated", "Updated"}, {"created", "Created"}, {"title", "Title"}, {"status", "Status"}, {"deferred", "Scheduled time"}}

func validCardSortField(field string) bool {
	return slices.ContainsFunc(querySortOptions, func(v querySortOption) bool { return v.Value == field })
}
func (p pageData) QuerySortOptions() []querySortOption { return querySortOptions }

type visualQueryNode struct {
	Op       string             `json:"op"`
	Value    string             `json:"value,omitempty"`
	Children []*visualQueryNode `json:"children,omitempty"`
}
type visualQueryResult struct {
	Query         string           `json:"query"`
	Tree          *visualQueryNode `json:"tree,omitempty"`
	SortField     string           `json:"sort_field,omitempty"`
	SortDirection string           `json:"sort_direction,omitempty"`
}

func groupVisual(op string, a, b *visualQueryNode) *visualQueryNode {
	if a.Op == op {
		a.Children = append(a.Children, b)
		return a
	}
	return &visualQueryNode{Op: op, Children: []*visualQueryNode{a, b}}
}
func negateVisual(n *visualQueryNode) *visualQueryNode {
	return &visualQueryNode{Op: "NOT", Children: []*visualQueryNode{n}}
}
func visualQuery(query string) (*visualQueryNode, cardSort, error) {
	// Reuse the authoritative parser and canonical output, then project that
	// output with the same generic functional parser and atom validation.
	base, order, e := canonicalCardSearch(query)
	if e != nil || base == "" {
		return nil, order, e
	}
	tokens, e := tokenizeQuery(base, maxCardSearch, 384)
	if e != nil {
		return nil, order, e
	}
	p := queryParser[*visualQueryNode]{tokens: tokens, combine: groupVisual, negate: negateVisual, atom: func(p *queryParser[*visualQueryNode], t queryToken) (*visualQueryNode, error) {
		field, value, e := cardAtomValue(p, t)
		if e != nil {
			return nil, e
		}
		return &visualQueryNode{Op: field, Value: value}, nil
	}}
	root, e := functionalQuery(&p, 0)
	if e != nil || p.i != len(tokens) {
		return nil, order, ErrInvalid
	}
	return root, order, nil
}
func (n *visualQueryNode) formula() string {
	if n == nil {
		return ""
	}
	switch n.Op {
	case "AND", "OR", "NOT":
		out := make([]string, 0, len(n.Children))
		for _, child := range n.Children {
			out = append(out, child.formula())
		}
		return n.Op + "(" + strings.Join(out, " ") + ")"
	case "new", "read", "unread", "assigned", "triagepending", "claimable", "working":
		return n.Op + "()"
	default:
		return n.Op + "(" + strconv.Quote(n.Value) + ")"
	}
}
func editVisualNode(n *visualQueryNode, path []int, op string) (*visualQueryNode, error) {
	if n == nil {
		return nil, ErrInvalid
	}
	if len(path) == 0 {
		if op == "remove" {
			return nil, nil
		}
		if op == "negate" {
			if n.Op == "NOT" {
				return n.Children[0], nil
			}
			return negateVisual(n), nil
		}
		return nil, ErrInvalid
	}
	i := path[0]
	if i < 0 || i >= len(n.Children) {
		return nil, ErrInvalid
	}
	edited, e := editVisualNode(n.Children[i], path[1:], op)
	if e != nil {
		return nil, e
	}
	if edited == nil {
		n.Children = slices.Delete(n.Children, i, i+1)
	} else {
		n.Children[i] = edited
	}
	if len(n.Children) == 0 {
		return nil, nil
	}
	if len(n.Children) == 1 && (n.Op == "AND" || n.Op == "OR") {
		return n.Children[0], nil
	}
	return n, nil
}
func visualQueryOperation(query, op, field string) (visualQueryResult, error) {
	root, order, e := visualQuery(query)
	if e != nil {
		return visualQueryResult{}, e
	}
	switch op {
	case "inspect":
		return visualQueryResult{query, root, order.field, order.direction}, nil
	case "clear-order":
		order = cardSort{}
	case "remove", "negate":
		var path []int
		if field != "" {
			parts := strings.Split(field, ".")
			if len(parts) > 24 {
				return visualQueryResult{}, ErrInvalid
			}
			for _, s := range parts {
				i, e := strconv.Atoi(s)
				if e != nil || i < 0 {
					return visualQueryResult{}, ErrInvalid
				}
				path = append(path, i)
			}
		}
		root, e = editVisualNode(root, path, op)
		if e != nil {
			return visualQueryResult{}, e
		}
	default:
		return visualQueryResult{}, ErrInvalid
	}
	formula := withCardSort(combineSearchParts(root.formula()), order)
	// Reject edits that would exceed the same query limits as direct input.
	if _, _, e = canonicalCardSearch(formula); e != nil {
		return visualQueryResult{}, e
	}
	return visualQueryResult{formula, root, order.field, order.direction}, nil
}

package wall

import (
	"database/sql/driver"
	"net/netip"
	"net/url"
	"regexp"
	"strings"

	"modernc.org/sqlite"
)

const maxCardSearch = 8192

const resourceURLExpression = "wall_resource_url(r.provider,r.origin,r.repository,r.kind,r.identifier,r.parent_id)"

func init() {
	// Parse the stored URLs using the same implementation for direct and
	// monitored links. No migration, derived state or network request is needed.
	sqlite.MustRegisterDeterministicScalarFunction("wall_resource_url", 6, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		values := make([]string, len(args))
		for i, arg := range args {
			value, ok := arg.(string)
			if !ok {
				return nil, nil
			}
			values[i] = value
		}
		v := Resource{Provider: values[0], Origin: values[1], Repository: values[2], Kind: values[3], Identifier: values[4], ParentID: values[5]}
		return v.canonicalURL(), nil
	})
	sqlite.MustRegisterDeterministicScalarFunction("wall_link_component", 2, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		raw, _ := args[0].(string)
		component, _ := args[1].(string)
		u, e := url.Parse(raw)
		if e != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil {
			return nil, nil
		}
		switch component {
		case "host":
			return canonicalLinkHost(u.Hostname()), nil
		case "scheme":
			return u.Scheme, nil
		case "path":
			return u.EscapedPath(), nil
		}
		return nil, nil
	})
}

func canonicalLinkHost(host string) string {
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if addr, e := netip.ParseAddr(host); e == nil {
		return addr.String()
	}
	return host
}

var linkQueryPrefix = regexp.MustCompile("(?i)^\\s*(?:(?:not\\s+)|(?:\\(\\s*))*link\\.")
var linkHostName = regexp.MustCompile("^[a-z0-9](?:[a-z0-9.-]*[a-z0-9])?$")

func isLinkQuery(input string) bool {
	return linkQueryPrefix.MatchString(input)
}

func linkPredicate(p *tagQueryParser, token queryToken) (string, error) {
	component := strings.TrimPrefix(strings.ToLower(token.text), "link.")
	if token.quoted || !strings.HasPrefix(strings.ToLower(token.text), "link.") || !p.take("(") || p.i >= len(p.tokens) {
		return "", ErrInvalid
	}
	value := p.tokens[p.i].text
	p.i++
	if !p.take(")") || len(value) == 0 || len(value) > 300 {
		return "", ErrInvalid
	}
	switch component {
	case "featured":
		value = strings.ToLower(value)
		if value != "true" && value != "false" {
			return "", ErrInvalid
		}
		p.args = append(p.args, value == "true")
		return "EXISTS(SELECT 1 FROM card_links l WHERE l.card_id=c.id AND l.featured=?)", nil
	case "type":
		value = strings.ToLower(value)
		switch value {
		case "primary":
			return "EXISTS(SELECT 1 FROM card_links l WHERE l.card_id=c.id AND l.relationship='primary')", nil
		case "resource":
			return "EXISTS(SELECT 1 FROM resource_links r WHERE r.card_id=c.id)", nil
		}
		if !validRelationship(value) {
			return "", ErrInvalid
		}
		p.args = append(p.args, value)
		return "EXISTS(SELECT 1 FROM card_links l WHERE l.card_id=c.id AND l.relationship=?)", nil
	case "host":
		value = canonicalLinkHost(value)
		if _, e := netip.ParseAddr(value); e != nil && !linkHostName.MatchString(value) {
			return "", ErrInvalid
		}
	case "scheme":
		value = strings.ToLower(value)
		if value != "http" && value != "https" {
			return "", ErrInvalid
		}
	case "path":
		if !strings.HasPrefix(value, "/") || strings.ContainsAny(value, "?#") {
			return "", ErrInvalid
		}
	default:
		return "", ErrInvalid
	}
	p.args = append(p.args, component, value, component, value)
	// EXISTS ensures NOT also matches cards without a URL. Each predicate
	// examines one component of any explicitly attached link.
	return "(EXISTS(SELECT 1 FROM resource_links r WHERE r.card_id=c.id AND wall_link_component(" + resourceURLExpression + ",?)=?) OR EXISTS(SELECT 1 FROM card_links l WHERE l.card_id=c.id AND wall_link_component(l.url,?)=?))", nil
}

func compileLinkQuery(input string) (string, []any, error) {
	tokens, e := tokenizeTagQuery(input)
	if e != nil {
		return "", nil, e
	}
	if len(tokens) == 0 {
		return "", nil, nil
	}
	p := newSQLQueryParser(tokens, linkPredicate)
	query, e := p.or(0)
	if e != nil || p.i != len(tokens) {
		return "", nil, ErrInvalid
	}
	return "(" + query + ")", p.args, nil
}

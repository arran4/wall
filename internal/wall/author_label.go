package wall

import (
	"database/sql"
	"errors"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// A display name is descriptive, never an authentication or authorization key.
// An access tag can identify a shared population, not a principal.
var agentLabelSuffix = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,89}$`)

func stableAgentLabel(id string) string {
	if !agentLabelSuffix.MatchString(id) {
		id = hash(id)
	}
	return "agent:" + id
}

func validAgentDisplayName(name string) bool {
	return strings.TrimSpace(name) != "" && len(name) <= 80 && utf8.ValidString(name) && strings.IndexFunc(name, unicode.IsControl) == -1
}

// HumanName uses the consent-time descriptive OAuth client name without
// presenting the authentication method as part of its name. This display is
// never a principal key, and access tags are never used to infer identity.
func (a Agent) HumanName() string {
	name := strings.TrimSpace(a.Name)
	if a.OAuth {
		name = strings.TrimSpace(strings.TrimPrefix(a.Name, "OAuth: "))
	}
	if !validAgentDisplayName(name) {
		return strings.TrimPrefix(stableAgentLabel(a.ID), "agent:")
	}
	return name
}

func agentDisplayLabel(a Agent) string {
	name := a.HumanName()
	if strings.HasPrefix(name, "agent:") && strings.TrimSpace(strings.TrimPrefix(name, "agent:")) != "" {
		return name
	}
	return "agent:" + name
}

// A visible post already carries its own actor ID. Do not expose malformed
// legacy identifiers (or infer anything about an unavailable account).
func visibleAgentID(id string) string {
	if id == owner.ID || !agentLabelSuffix.MatchString(id) {
		return ""
	}
	return id
}

func (p Post) VisibleAgentID() string  { return visibleAgentID(p.Actor) }
func (a Agent) VisibleAgentID() string { return visibleAgentID(a.ID) }

func (a Agent) DisplayLabel() string { return agentDisplayLabel(a) }

// CommentAuthorName is a UI-only projection for the fixed author position.
// Preserve the complete canonical attribution in DisplayAuthor for MCP and audit.
func (p Post) CommentAuthorName() string {
	if p.Actor == owner.ID {
		return p.DisplayAuthor
	}
	return strings.TrimPrefix(p.DisplayAuthor, "agent:")
}

func (p Post) IsAgentAuthor() bool { return p.Actor != owner.ID }

func (a Agent) CommentAuthorName() string { return strings.TrimPrefix(a.DisplayLabel(), "agent:") }

// Resolve the current descriptive name only after the caller has checked
// visibility of the attributed record. Stored Author and Actor are audit values,
// never changed by display-name or access-tag administration.
func canonicalAgentLabel(q cardQueryer, actor, author string) (string, error) {
	if actor == owner.ID {
		return author, nil
	}
	a := Agent{ID: actor}
	err := q.QueryRow(`SELECT a.name,EXISTS(SELECT 1 FROM oauth_grants g WHERE g.id=a.id) FROM agents a WHERE a.id=?`, actor).Scan(&a.Name, &a.OAuth)
	if errors.Is(err, sql.ErrNoRows) {
		return stableAgentLabel(actor), nil
	}
	if err != nil {
		return "", err
	}
	return agentDisplayLabel(a), nil
}

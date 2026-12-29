package wall

import (
	"database/sql"
	"regexp"
	"strings"
)

// A display label is descriptive, not an authentication or authorization key.
// Keep the agent: namespace separate from all other grant tags. A tag is
// case-sensitive, so never lowercase a selected identity tag.
var agentLabelSuffix = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,89}$`)
var agentLabelName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_. -]{0,79}$`)

func stableAgentLabel(id string) string {
	if !agentLabelSuffix.MatchString(id) {
		// Generated agent IDs are already safe hex strings. Do not expose
		// malformed historical IDs or substitute a historical display name.
		id = hash(id)
	}
	return "agent:" + id
}

func agentDisplayLabel(a Agent) string {
	const prefix = "agent:"
	var grant string
	ambiguous := false
	for _, tag := range a.Tags {
		if !strings.HasPrefix(tag, prefix) || !agentLabelSuffix.MatchString(strings.TrimPrefix(tag, prefix)) {
			continue
		}
		if grant == "" {
			grant = tag
		} else if grant != tag {
			ambiguous = true
		}
	}
	if grant != "" && !ambiguous {
		return grant
	}

	// OAuth-generated names (including client-selected names) are not owner
	// identity assignments. Names edited by the owner or supplied for direct
	// credentials can be used if they are reasonable ASCII labels. In
	// particular, the generated "OAuth: " prefix does not pass this test.
	name := strings.TrimPrefix(a.Name, prefix)
	if agentLabelName.MatchString(name) {
		slug := strings.ToLower(strings.Join(strings.Fields(name), "-"))
		if agentLabelSuffix.MatchString(slug) {
			return prefix + slug
		}
	}
	return stableAgentLabel(a.ID)
}

// canonicalAgentLabel derives a label for an already-authorized historical
// actor from the registered agent and its current identity grants. The caller
// must first check visibility of the associated post or other attributed
// record, and close any active query rows before querying the single-connection
// store. Never replace the stored Author or Actor audit values with this label.
// Revoked agents retain their historical attribution; do not filter them out.
func canonicalAgentLabel(q cardQueryer, actor, author string) (string, error) {
	if actor == owner.ID {
		return author, nil
	}
	a := Agent{ID: actor}
	rows, err := q.Query(`SELECT a.name,t.tag FROM agents a
		LEFT JOIN agent_tags t ON t.agent_id=a.id AND t.tag GLOB 'agent:*'
		WHERE a.id=? ORDER BY t.tag`, actor)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	for rows.Next() {
		var tag sql.NullString
		if err = rows.Scan(&a.Name, &tag); err != nil {
			return "", err
		}
		if tag.Valid {
			a.Tags = append(a.Tags, tag.String)
		}
	}
	if err = rows.Err(); err != nil {
		return "", err
	}
	return agentDisplayLabel(a), nil
}

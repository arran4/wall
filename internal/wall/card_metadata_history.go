package wall

import (
	"context"
	"database/sql"
	"slices"
	"strings"

	"github.com/arran4/wall/internal/db/sqlc"
)

const metadataHistoryLimit = 20

type MetadataDelta struct {
	Kind      string `json:"kind"`
	Operation string `json:"operation"`
	Value     string `json:"value"`
}

// Revision is the immutable per-card event identity; it is not a post ID.
type MetadataEvent struct {
	Revision int64           `json:"revision"`
	PostID   int64           `json:"post_id,omitempty"`
	Actor    string          `json:"actor,omitempty"`
	Author   string          `json:"author"`
	Source   string          `json:"source"`
	Created  int64           `json:"created_ms"`
	Deltas   []MetadataDelta `json:"deltas"`
}
type MetadataHistory struct {
	Events     []MetadataEvent `json:"events"`
	NextBefore int64           `json:"next_before_revision,omitempty"`
}

func metadataDiff(kind string, before, after []string) []MetadataDelta {
	var out []MetadataDelta
	for _, v := range before {
		if !slices.Contains(after, v) {
			// Legacy defer tags are timer state, not historical access tags.
			if kind == "access_tag" && strings.HasPrefix(v, "defer:") {
				continue
			}
			out = append(out, MetadataDelta{Kind: kind, Operation: "remove", Value: v})
		}
	}
	for _, v := range after {
		if !slices.Contains(before, v) {
			if kind == "access_tag" && strings.HasPrefix(v, "defer:") {
				continue
			}
			out = append(out, MetadataDelta{Kind: kind, Operation: "add", Value: v})
		}
	}
	return out
}

// A mutation records its actual deltas in the same transaction as the card,
// receipt, change notification and any associated post. No-op/replayed writes
// do not manufacture history. Never infer a post from a nearby timestamp.
func recordCardMetadata(tx *sql.Tx, p Principal, card string, revision, post, now int64, source string, tagsBefore, tagsAfter, labelsBefore, labelsAfter []string) error {
	deltas := append(metadataDiff("access_tag", tagsBefore, tagsAfter), metadataDiff("label", labelsBefore, labelsAfter)...)
	if len(deltas) == 0 {
		return nil
	}
	author, err := canonicalAgentLabel(tx, p.ID, p.Name)
	if err != nil {
		return err
	}
	ctx := context.Background()
	q := sqlc.New(tx)
	if err = q.InsertCardMetadataEvent(ctx, sqlc.InsertCardMetadataEventParams{
		CardID: card, Revision: revision, PostID: sql.NullInt64{Int64: post, Valid: post != 0},
		Actor: p.ID, Author: author, Source: source, CreatedMs: now,
	}); err != nil {
		return err
	}
	for _, d := range deltas {
		if err = q.InsertCardMetadataDelta(ctx, sqlc.InsertCardMetadataDeltaParams{
			CardID: card, Revision: revision, Kind: d.Kind, Operation: d.Operation, Value: d.Value,
		}); err != nil {
			return err
		}
	}
	return nil
}

// A single update + post in one batch is explicitly associated. If the
// batch has multiple posts the update stays independently attributed.
func linkCardMetadataPost(tx *sql.Tx, card string, revision, post int64) error {
	return sqlc.New(tx).LinkCardMetadataPost(context.Background(), sqlc.LinkCardMetadataPostParams{CardID: card, Revision: revision, PostID: sql.NullInt64{Int64: post, Valid: true}})
}

// Historical access-grant deltas are owner-only. An agent's present access
// does not imply permission to know former/private access memberships.
// For linked entries, private-post visibility is rechecked even though the
// caller is already using a visible post. The query excludes invisible
// events before pagination; an empty projection leaks no tag-only changes.
func (s *Store) metadataHistory(p Principal, card string, post, before int64) (MetadataHistory, error) {
	out := MetadataHistory{Events: []MetadataEvent{}}
	if before < 0 {
		return out, ErrInvalid
	}
	rows, err := s.queries.ListCardMetadataHistory(context.Background(), sqlc.ListCardMetadataHistoryParams{
		IsOwner: p.Owner, CardID: card, PostID: post, BeforeRevision: before, Viewer: p.ID, EventLimit: metadataHistoryLimit + 1,
	})
	if err != nil {
		return out, err
	}
	for _, row := range rows {
		v := MetadataEvent{Revision: row.Revision, PostID: row.LinkedPostID, Actor: row.Actor, Author: row.Author, Source: row.Source, Created: row.CreatedMs}
		d := MetadataDelta{Kind: row.Kind, Operation: row.Operation, Value: row.Value}
		if len(out.Events) == 0 || out.Events[len(out.Events)-1].Revision != v.Revision {
			if len(out.Events) == metadataHistoryLimit {
				out.NextBefore = out.Events[len(out.Events)-1].Revision
				break
			}
			if !p.Owner && v.Actor != p.ID {
				v.Actor = ""
			}
			out.Events = append(out.Events, v)
		}
		i := len(out.Events) - 1
		out.Events[i].Deltas = append(out.Events[i].Deltas, d)
	}
	return out, nil
}

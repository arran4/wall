package wall

import (
	"database/sql"
	_ "embed"
	"errors"
	"net/url"
	"regexp"
	"strings"
)

//go:embed schema-card-links.sql
var schemaCardLinks string

const maxCardLinks = 50

type CardLink struct {
	CardURL      string `json:"card_url,omitempty"`
	ID           string `json:"id"`
	CardID       string `json:"card_id"`
	Relationship string `json:"relationship"`
	URL          string `json:"url"`
	Label        string `json:"label,omitempty"`
	Revision     int64  `json:"revision"`
	Featured     bool   `json:"featured"`
}

type SetCardLink struct {
	CardID           string `json:"card_id"`
	ID               string `json:"id,omitempty"`
	ExpectedRevision int64  `json:"expected_revision,omitempty"`
	Relationship     string `json:"relationship"`
	URL              string `json:"url"`
	Label            string `json:"label,omitempty"`
	// Omission preserves the current value on an edit or an idempotent retry.
	Featured *bool `json:"featured,omitempty"`
}

type RemoveCardLink struct {
	CardID           string `json:"card_id"`
	ID               string `json:"id"`
	ExpectedRevision int64  `json:"expected_revision"`
}

var relationshipName = regexp.MustCompile("^[a-z][a-z0-9_-]{0,47}$")

func validRelationship(v string) bool {
	return relationshipName.MatchString(v) && v != "primary" && v != "resource"
}

func (v *SetCardLink) validate() error {
	v.Relationship = strings.ToLower(v.Relationship)
	u, e := url.Parse(v.URL)
	if !validRelationship(v.Relationship) || !linkValid(v.URL) || e != nil || u.Hostname() == "" ||
		!safeResourceText(v.URL, 2048) || !safeResourceText(v.Label, 200) ||
		(v.ID == "" && v.ExpectedRevision != 0) || (v.ID != "" && v.ExpectedRevision < 1) {
		return ErrInvalid
	}
	return nil
}

const cardLinkColumns = "id,card_id,relationship,url,label,revision,featured"

func scanCardLink(row scanner) (CardLink, error) {
	var out CardLink
	e := row.Scan(&out.ID, &out.CardID, &out.Relationship, &out.URL, &out.Label, &out.Revision, &out.Featured)
	return out, e
}

// Caller has checked card visibility under the store lock.
func (s *Store) cardLinks(id string) ([]CardLink, error) {
	rows, e := s.db.Query("SELECT "+cardLinkColumns+" FROM card_links WHERE card_id=? AND relationship!='primary' ORDER BY relationship,label,url,id", id)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []CardLink{}
	for rows.Next() {
		v, e := scanCardLink(rows)
		if e != nil {
			return nil, e
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// PutLink creates or edits an ordinary reference. It never creates a resource
// observation or evaluates resource/relationship actions.
func (s *Store) PutLink(p Principal, in SetCardLink) (CardLink, error) {
	if e := in.validate(); e != nil {
		return CardLink{}, e
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.get(p, in.CardID); e != nil {
		return CardLink{}, e
	}
	if e := s.requireWrite(p); e != nil {
		return CardLink{}, e
	}
	out := CardLink{CardID: in.CardID, Relationship: in.Relationship, URL: in.URL, Label: in.Label}
	var e error
	if in.ID == "" {
		old, e := scanCardLink(s.db.QueryRow("SELECT "+cardLinkColumns+" FROM card_links WHERE card_id=? AND relationship=? AND url=?", in.CardID, in.Relationship, in.URL))
		if e == nil {
			if old.Label != in.Label || (in.Featured != nil && old.Featured != *in.Featured) {
				return CardLink{}, ErrConflict
			}
			return old, nil
		}
		if !errors.Is(e, sql.ErrNoRows) {
			return CardLink{}, e
		}
		var count int
		if e = s.db.QueryRow("SELECT count(*) FROM card_links WHERE card_id=? AND relationship!='primary'", in.CardID).Scan(&count); e != nil {
			return CardLink{}, e
		}
		if count >= maxCardLinks {
			return CardLink{}, ErrInvalid
		}
		out.ID, e = randomID(16)
		if e != nil {
			return CardLink{}, e
		}
		out.Revision = 1
		if in.Featured != nil {
			out.Featured = *in.Featured
		}
	} else {
		old, e := scanCardLink(s.db.QueryRow("SELECT "+cardLinkColumns+" FROM card_links WHERE card_id=? AND id=? AND relationship!='primary'", in.CardID, in.ID))
		if errors.Is(e, sql.ErrNoRows) {
			return CardLink{}, ErrNotFound
		}
		if e != nil {
			return CardLink{}, e
		}
		if old.Revision != in.ExpectedRevision {
			return CardLink{}, ErrConflict
		}
		out.Featured = old.Featured
		if in.Featured != nil {
			out.Featured = *in.Featured
		}
		if old.Relationship == in.Relationship && old.URL == in.URL && old.Label == in.Label && old.Featured == out.Featured {
			return old, nil
		}
		var duplicate bool
		if e = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM card_links WHERE card_id=? AND relationship=? AND url=? AND id!=?)", in.CardID, in.Relationship, in.URL, in.ID).Scan(&duplicate); e != nil {
			return CardLink{}, e
		}
		if duplicate {
			return CardLink{}, ErrConflict
		}
		out.ID, out.Revision = old.ID, old.Revision+1
	}

	tx, e := s.db.Begin()
	if e != nil {
		return CardLink{}, e
	}
	defer tx.Rollback()
	if in.ID == "" {
		_, e = tx.Exec("INSERT INTO card_links("+cardLinkColumns+") VALUES(?,?,?,?,?,?,?)", out.ID, out.CardID, out.Relationship, out.URL, out.Label, out.Revision, out.Featured)
	} else {
		_, e = tx.Exec("UPDATE card_links SET relationship=?,url=?,label=?,revision=?,featured=? WHERE card_id=? AND id=? AND relationship!='primary'", out.Relationship, out.URL, out.Label, out.Revision, out.Featured, out.CardID, out.ID)
	}
	if e != nil {
		return CardLink{}, e
	}
	if e = s.recordCardLinkChange(tx, in.CardID); e != nil {
		return CardLink{}, e
	}
	if e = tx.Commit(); e != nil {
		return CardLink{}, e
	}
	return out, nil
}

func (s *Store) DeleteLink(p Principal, in RemoveCardLink) error {
	if in.ID == "" || in.ExpectedRevision < 1 {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, e := s.get(p, in.CardID); e != nil {
		return e
	}
	if e := s.requireWrite(p); e != nil {
		return e
	}
	var revision int64
	e := s.db.QueryRow("SELECT revision FROM card_links WHERE card_id=? AND id=? AND relationship!='primary'", in.CardID, in.ID).Scan(&revision)
	if errors.Is(e, sql.ErrNoRows) {
		return ErrNotFound
	}
	if e != nil {
		return e
	}
	if revision != in.ExpectedRevision {
		return ErrConflict
	}
	tx, e := s.db.Begin()
	if e != nil {
		return e
	}
	defer tx.Rollback()
	if _, e = tx.Exec("DELETE FROM card_links WHERE card_id=? AND id=? AND relationship!='primary'", in.CardID, in.ID); e != nil {
		return e
	}
	if e = s.recordCardLinkChange(tx, in.CardID); e != nil {
		return e
	}
	return tx.Commit()
}

func (s *Store) recordCardLinkChange(tx *sql.Tx, id string) error {
	if _, e := tx.Exec("UPDATE cards SET updated=?,revision=revision+1 WHERE id=?", s.stamp(), id); e != nil {
		return e
	}
	return recordChange(tx, id, "card_updated", 0, "", "")
}

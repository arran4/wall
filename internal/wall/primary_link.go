package wall

import (
	"database/sql"
	_ "embed"
	"fmt"
)

//go:embed schema-v15.sql
var schemaV15 string

// Before changing the legacy table, copy the exact stored bytes into canonical
// primary references. This runs inside the existing schema migration transaction.
func migratePrimaryLinks(tx *sql.Tx) error {
	if _, e := tx.Exec("INSERT INTO card_links(id,card_id,relationship,url,label) SELECT 'primary:'||id,id,'primary',link,'' FROM cards WHERE link!=''"); e != nil {
		return e
	}
	var mismatch bool
	if e := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM cards c LEFT JOIN card_links l ON l.card_id=c.id AND l.relationship='primary' WHERE (c.link='' AND l.id IS NOT NULL) OR (c.link!='' AND (l.id IS NULL OR l.url!=c.link)))").Scan(&mismatch); e != nil {
		return e
	}
	if mismatch {
		return fmt.Errorf("primary reference migration: legacy link mapping differs")
	}
	_, e := tx.Exec(schemaV15)
	return e
}

func setPrimaryLink(tx *sql.Tx, id, raw string) error {
	if raw == "" {
		_, e := tx.Exec("DELETE FROM card_links WHERE card_id=? AND relationship='primary'", id)
		return e
	}
	_, e := tx.Exec("INSERT INTO card_links(id,card_id,relationship,url,label,featured) VALUES(?,?,'primary',?,'',1) ON CONFLICT(card_id) WHERE relationship='primary' DO UPDATE SET url=excluded.url,revision=card_links.revision+1 WHERE card_links.url!=excluded.url", "primary:"+id, id, raw)
	return e
}

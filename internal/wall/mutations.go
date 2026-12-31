package wall

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

var errMutationEventConflict = fmt.Errorf("%w: event ID already used with different input", ErrConflict)

// Digest the typed request (not raw JSON transport bytes), including the
// expected revision and attachment contents. An empty ID preserves the
// existing non-idempotent API for interactive/legacy callers.
func mutationDigest(eventID string, input any) (string, error) {
	if eventID == "" {
		return "", nil
	}
	if len(eventID) > 160 || strings.TrimSpace(eventID) != eventID || strings.ContainsAny(eventID, "\x00\r\n\t") {
		return "", ErrInvalid
	}
	b, err := json.Marshal(input)
	if err != nil {
		return "", err
	}
	return hash(string(b)), nil
}

// Caller holds the store lock and has already checked current card access.
func (s *Store) lookupMutation(p Principal, cardID, op, eventID, digest string, out any) (bool, error) {
	return lookupMutation(s.db, p, cardID, op, eventID, digest, out)
}
func lookupMutation(q cardQueryer, p Principal, cardID, op, eventID, digest string, out any) (bool, error) {
	if eventID == "" {
		return false, nil
	}
	var savedDigest string
	var response []byte
	err := q.QueryRow("SELECT digest,response FROM mutation_receipts WHERE actor=? AND card_id=? AND operation=? AND event_id=?", p.ID, cardID, op, eventID).Scan(&savedDigest, &response)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if savedDigest != digest {
		return false, errMutationEventConflict
	}
	return true, json.Unmarshal(response, out)
}

// Receipt and mutation commit together, including a successful no-op.
func recordMutation(tx *sql.Tx, p Principal, cardID, op, eventID, digest string, result any) error {
	if eventID == "" {
		return nil
	}
	response, err := json.Marshal(result)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO mutation_receipts(actor,card_id,operation,event_id,digest,response) VALUES(?,?,?,?,?,?)", p.ID, cardID, op, eventID, digest, response)
	return err
}

package wall

// Basic card editing is deliberately atomic across the card and shared
// reference revisions. Updating the short description must not replace the
// shared note body or apply workflow/access changes from a different section.
func (s *Store) updateCardDetails(p Principal, v Update, referenceRevision int64, description string) (Card, error) {
	if !p.Owner || v.Title == nil || v.ExpectedRevision == nil || v.Status != nil || v.StatusReason != "" || v.Link != nil || v.Tags != nil || v.Labels != nil || v.DeferUntil != nil || v.NextActor != nil || v.Prerequisites != nil {
		return Card{}, ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	tx, err := s.db.Begin()
	if err != nil {
		return Card{}, err
	}
	defer tx.Rollback()
	// A stale description's conflict rolls back the title as well; neither
	// change nor its sync event becomes observable until this transaction commits.
	card, err := s.updateTx(tx, p, v)
	if err != nil {
		return Card{}, err
	}
	_, err = s.updateCardReferenceTx(tx, p, CardReferenceInput{ID: v.ID, ExpectedRevision: &referenceRevision, Description: &description})
	if err != nil {
		return Card{}, err
	}
	card, err = getCard(tx, p, card.ID)
	if err != nil {
		return Card{}, err
	}
	if err = enrichCard(tx, p, &card); err != nil {
		return Card{}, err
	}
	return card, tx.Commit()
}

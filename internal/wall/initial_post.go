package wall

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type putWithInitialPostArgs struct {
	Put
	InitialPost           string   `json:"initial_post"`
	InitialKind           string   `json:"initial_kind,omitempty"`
	InitialOwnerAttention bool     `json:"initial_owner_attention,omitempty"`
	InitialPostLabels     []string `json:"initial_post_labels,omitempty"`
	NextActor             string   `json:"next_actor"`
}

type forkWithInitialPostArgs struct {
	Fork
	InitialPost           string   `json:"initial_post"`
	InitialKind           string   `json:"initial_kind,omitempty"`
	InitialOwnerAttention bool     `json:"initial_owner_attention,omitempty"`
	InitialPostLabels     []string `json:"initial_post_labels,omitempty"`
	NextActor             string   `json:"next_actor"`
}

// The server requires actual content, not whitespace or invisible-only text.
// It does not judge whether a valid message is substantively useful.
func (s *Store) cleanInitialPost(body string) (string, error) {
	body = strings.TrimSpace(body)
	if e := s.validatePostText(body); e != nil {
		return "", e
	}
	if utf8.ValidString(body) {
		for _, r := range body {
			if unicode.IsGraphic(r) && !unicode.IsSpace(r) {
				return body, nil
			}
		}
	}
	return "", fmt.Errorf("%w: initial_post must contain nonblank text", ErrInvalid)
}

// PutWithInitialPost creates a discussion and first open comment in the same
// transaction; an existing scoped match remains unchanged. The ordinary Put
// and browser capture paths retain their existing contracts.
func (s *Store) PutWithInitialPost(p Principal, v Put, body string) (Card, error) {
	return s.PutWithInitialPostKind(p, v, body, "")
}
func (s *Store) PutWithInitialPostKind(p Principal, v Put, body, kind string) (Card, error) {
	return s.putWithInitialMetadata(p, v, body, PostMetadata{Kind: kind})
}
func (s *Store) putWithInitialMetadata(p Principal, v Put, body string, meta PostMetadata) (Card, error) {
	body, e := s.cleanInitialPost(body)
	if e != nil {
		return Card{}, e
	}
	meta, _, _, e = normalizePostMetadata(p, false, "", meta)
	if e != nil {
		return Card{}, e
	}
	return s.put(p, v, body, nil, meta, nil, true)
}

// ForkWithInitialPost creates a source backlink and first open comment
// atomically; a retry returns the existing visible fork without a new post.
func (s *Store) ForkWithInitialPost(p Principal, v Fork, body string) (Card, error) {
	return s.ForkWithInitialPostKind(p, v, body, "")
}
func (s *Store) ForkWithInitialPostKind(p Principal, v Fork, body, kind string) (Card, error) {
	return s.forkWithInitialMetadata(p, v, body, PostMetadata{Kind: kind})
}
func (s *Store) forkWithInitialMetadata(p Principal, v Fork, body string, meta PostMetadata) (Card, error) {
	body, e := s.cleanInitialPost(body)
	if e != nil {
		return Card{}, e
	}
	meta, _, _, e = normalizePostMetadata(p, false, "", meta)
	if e != nil {
		return Card{}, e
	}
	return s.fork(p, v, body, meta)
}

package wall

import (
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

type putWithInitialPostArgs struct {
	Put
	InitialPost string `json:"initial_post"`
}

type forkWithInitialPostArgs struct {
	Fork
	InitialPost string `json:"initial_post"`
}

// The server requires actual content, not whitespace or invisible-only text.
// It does not judge whether a valid message is substantively useful.
func cleanInitialPost(body string) (string, error) {
	body = strings.TrimSpace(body)
	if len(body) <= 24000 && utf8.ValidString(body) {
		for _, r := range body {
			if unicode.IsGraphic(r) && !unicode.IsSpace(r) {
				return body, nil
			}
		}
	}
	return "", fmt.Errorf("%w: initial_post must contain nonblank text (max 24000 bytes)", ErrInvalid)
}

// PutWithInitialPost creates a discussion and first open comment in the same
// transaction; an existing scoped match remains unchanged. The ordinary Put
// and browser capture paths retain their existing contracts.
func (s *Store) PutWithInitialPost(p Principal, v Put, body string) (Card, error) {
	body, e := cleanInitialPost(body)
	if e != nil {
		return Card{}, e
	}
	return s.put(p, v, body, nil, false, nil, true)
}

// ForkWithInitialPost creates a source backlink and first open comment
// atomically; a retry returns the existing visible fork without a new post.
func (s *Store) ForkWithInitialPost(p Principal, v Fork, body string) (Card, error) {
	body, e := cleanInitialPost(body)
	if e != nil {
		return Card{}, e
	}
	return s.fork(p, v, body)
}

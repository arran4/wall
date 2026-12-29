package wall

import (
	"errors"
	"fmt"
	"unicode/utf8"
)

const (
	DefaultPostMaxBytes = 96 << 10
	maxPostMaxBytes     = 256 << 10
	maxPostPageBytes    = 256 << 10
)

var ErrPostBodyLimit = errors.New("post body byte limit exceeded")

func (s *Store) postBodyLimit() int {
	n := s.maxPostBytes.Load()
	if n == 0 {
		return DefaultPostMaxBytes
	}
	return int(n)
}
func (s *Store) validatePostText(body string) error {
	if len(body) > s.postBodyLimit() {
		return fmt.Errorf("%w: %w (maximum %d UTF-8 bytes)", ErrInvalid, ErrPostBodyLimit, s.postBodyLimit())
	}
	if !utf8.ValidString(body) {
		return fmt.Errorf("%w: comment body must be valid UTF-8", ErrInvalid)
	}
	return nil
}

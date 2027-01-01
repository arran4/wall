package wall

import (
	"database/sql/driver"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
	"modernc.org/sqlite"
)

// Word operates on complete tokens, not substrings. Letters, numbers,
// combining marks and connector punctuation (including underscores) stay
// together, so an identifier like cat_file is one token.
func cardWordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.IsMark(r) || unicode.Is(unicode.Pc, r)
}

func validCardWord(word string) bool {
	if word == "" || len(word) > 2048 || !utf8.ValidString(word) {
		return false
	}
	alnum := false
	for _, r := range word {
		if !cardWordRune(r) {
			return false
		}
		alnum = alnum || unicode.IsLetter(r) || unicode.IsNumber(r)
	}
	return alnum
}

func asciiLetters(word string) bool {
	for i := range len(word) {
		if word[i] < 'a' || word[i] > 'z' {
			if word[i] < 'A' || word[i] > 'Z' {
				return false
			}
		}
	}
	return len(word) >= 3
}

// This is deliberately a small regular English plural convention, not a
// stemmer/dictionary. Generate a plural from the complete candidate token;
// never strip a suffix from arbitrary text and compare the remaining prefix.
// Some common invariant and irregular nouns must stay exact-only.
func regularCardPlural(word string) string {
	if !asciiLetters(word) {
		return ""
	}
	word = strings.ToLower(word)
	switch word {
	case "news", "series", "species", "axis", "fish", "deer", "sheep", "moose":
		return ""
	}
	if strings.HasSuffix(word, "y") && !strings.ContainsRune("aeiou", rune(word[len(word)-2])) {
		return word[:len(word)-1] + "ies"
	}
	if strings.HasSuffix(word, "s") || strings.HasSuffix(word, "x") || strings.HasSuffix(word, "z") ||
		strings.HasSuffix(word, "ch") || strings.HasSuffix(word, "sh") {
		return word + "es"
	}
	return word + "s"
}

func matchesCardPlural(singular, plural string) bool {
	// Apparent suffixes on these common singular/invariant words aren't
	// evidence of a plural: statu/status, new/news, specie/species, etc.
	switch strings.ToLower(plural) {
	case "bus", "status", "news", "series", "species", "axis", "class":
		return false
	}
	v := regularCardPlural(singular)
	return v != "" && strings.EqualFold(v, plural)
}

func equalCardWord(a, b string) bool {
	if strings.EqualFold(a, b) {
		return true
	}
	// The limited regular English plural model cannot involve accented,
	// numeric or compound tokens.
	if !asciiLetters(a) || !asciiLetters(b) || len(a) > len(b)+2 || len(b) > len(a)+2 {
		return false
	}
	return matchesCardPlural(a, b) || matchesCardPlural(b, a)
}

func cardWordMatches(body, word string, plurals bool) bool {
	if !validCardWord(word) {
		return false
	}
	// NFC makes canonically equivalent accented spellings equal; simple
	// Unicode case folding does not strip accents or transliterate.
	body, word = norm.NFC.String(body), norm.NFC.String(word)
	match := func(token string) bool {
		if plurals {
			return equalCardWord(token, word)
		}
		return strings.EqualFold(token, word)
	}
	start := -1
	for i, r := range body {
		if cardWordRune(r) {
			if start < 0 {
				start = i
			}
			continue
		}
		if start >= 0 {
			if match(body[start:i]) {
				return true
			}
			start = -1
		}
	}
	return start >= 0 && match(body[start:])
}

func init() {
	// Like the existing URL predicates, the scalar function is evaluated on
	// the existing scoped SQL rows; no derived index or migration is needed.
	sqlite.MustRegisterDeterministicScalarFunction("wall_word_match", 3, func(_ *sqlite.FunctionContext, args []driver.Value) (driver.Value, error) {
		body, _ := args[0].(string)
		word, _ := args[1].(string)
		plurals, _ := args[2].(int64)
		if cardWordMatches(body, word, plurals == 1) {
			return int64(1), nil
		}
		return int64(0), nil
	})
}

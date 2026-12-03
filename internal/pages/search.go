package pages

import (
	"math/rand/v2"
	"slices"
	"strings"
	"unicode/utf8"
)

// MaxQueryLen caps search input (in characters).
const MaxQueryLen = 64

// Search returns up to limit command names matching q, best first:
// exact match, then prefix, then substring, then fuzzy (subsequence) matches.
// Ties are broken by shorter name, then alphabetically.
func (s *Store) Search(q string, limit int) []string {
	q = NormalizeName(q)
	if utf8.RuneCountInString(q) > MaxQueryLen {
		q = string([]rune(q)[:MaxQueryLen])
	}
	if q == "" || limit <= 0 {
		return nil
	}
	type hit struct {
		name  string
		score int
	}
	var hits []hit
	for _, n := range s.names {
		if sc, ok := score(n, q); ok {
			hits = append(hits, hit{n, sc})
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.score != b.score {
			return a.score - b.score
		}
		if len(a.name) != len(b.name) {
			return len(a.name) - len(b.name)
		}
		return strings.Compare(a.name, b.name)
	})
	if len(hits) == 0 {
		return nil
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]string, len(hits))
	for i, h := range hits {
		out[i] = h.name
	}
	return out
}

// score returns a rank for name against query (lower is better).
func score(name, q string) (int, bool) {
	switch {
	case name == q:
		return 0, true
	case strings.HasPrefix(name, q):
		return 1_000, true
	}
	if i := strings.Index(name, q); i >= 0 {
		return 2_000 + i, true
	}
	// Subsequence match; fewer gaps rank higher.
	gaps, ni := 0, 0
	for _, qr := range q {
		found := false
		for ni < len(name) {
			r, size := utf8.DecodeRuneInString(name[ni:])
			ni += size
			if r == qr {
				found = true
				break
			}
			gaps++
		}
		if !found {
			return 0, false
		}
	}
	return 3_000 + gaps, true
}

// Random returns a random command name.
func (s *Store) Random() string {
	return s.names[rand.IntN(len(s.names))]
}

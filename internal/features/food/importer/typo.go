package importer

import "github.com/jackc/pgx/v5/pgtype"

// Typo limits of a hand-typed name: short words are left alone, because one
// letter there is often another product («мука» and «щука»).
const (
	typoMinLetters = 5
	typoTwoLetters = 8
)

// RecognizeTypo finds the one ingredient whose name or synonym differs from
// the typed name by one typo, or two in a long name. A typo is a wrong, extra,
// missing or swapped letter; the first letter must be right. Two different
// ingredients at the same distance give no answer.
func (m *Matcher) RecognizeTypo(name string) (pgtype.UUID, bool) {
	typed := []rune(NormalizeName(name))
	if len(typed) < typoMinLetters {
		return pgtype.UUID{}, false
	}
	limit := 1
	if len(typed) >= typoTwoLetters {
		limit = 2
	}
	best, bestDistance, ambiguous := -1, limit+1, false
	for i := range m.entries {
		for _, form := range m.entries[i].names {
			other := []rune(form)
			if len(other) == 0 || other[0] != typed[0] || abs(len(other)-len(typed)) > limit {
				continue
			}
			switch d := typoDistance(typed, other); {
			case d < bestDistance:
				best, bestDistance, ambiguous = i, d, false
			case d == bestDistance && i != best:
				ambiguous = true
			}
		}
	}
	if best < 0 || ambiguous {
		return pgtype.UUID{}, false
	}
	return m.entries[best].id, true
}

// typoDistance is the edit distance with a swap of neighbours counted once.
func typoDistance(a, b []rune) int {
	var before []int
	prev := make([]int, len(b)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(a); i++ {
		row := make([]int, len(b)+1)
		row[0] = i
		for j := 1; j <= len(b); j++ {
			cost := 1
			if a[i-1] == b[j-1] {
				cost = 0
			}
			row[j] = min(prev[j]+1, row[j-1]+1, prev[j-1]+cost)
			if i > 1 && j > 1 && a[i-1] == b[j-2] && a[i-2] == b[j-1] {
				row[j] = min(row[j], before[j-2]+1)
			}
		}
		before, prev = prev, row
	}
	return prev[len(b)]
}

func abs(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

package importer

import "slices"

// trigrams is the set of the trigrams pg_trgm builds for a text, sorted: every
// word (a run of letters and digits) is padded with two spaces in front and
// one behind and cut into windows of three characters. The text must already
// be folded and punctuation-free (see NormalizeName).
type trigrams []uint64

func newTrigrams(text string) trigrams {
	var out trigrams
	word := []rune{' ', ' '}
	flush := func() {
		if len(word) == 2 {
			return
		}
		word = append(word, ' ')
		for i := 0; i+3 <= len(word); i++ {
			out = append(out, uint64(word[i])<<42|uint64(word[i+1])<<21|uint64(word[i+2]))
		}
		word = word[:2]
	}
	for _, r := range text {
		if r == ' ' {
			flush()
			continue
		}
		word = append(word, r)
	}
	flush()
	slices.Sort(out)
	return slices.Compact(out)
}

// similarity is the pg_trgm similarity of two trigram sets: shared trigrams
// over all distinct trigrams, from 0 to 1.
func similarity(a, b trigrams) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	i, j, shared := 0, 0, 0
	for i < len(a) && j < len(b) {
		switch {
		case a[i] == b[j]:
			shared++
			i++
			j++
		case a[i] < b[j]:
			i++
		default:
			j++
		}
	}
	return float64(shared) / float64(len(a)+len(b)-shared)
}

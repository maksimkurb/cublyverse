package food

import (
	"strings"
	"sync"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/searchtext"
)

// Never-eat matching (DESIGN §4, FR-COLLAB-5).
//
// A member's «никогда не ем» entries are ingredient ids. A recipe is unsafe
// for them when it contains the product by id, or when its title or a matched
// raw line names it in another inflection. Russian inflection changes the end
// of the word and sometimes the stem itself («перец»/«перцем»/«перца»,
// «яйцо»/«яйца»/«яиц», «лук»/«луком», «молоко»/«молока», «орех»/«орехами»,
// «курица»/«курицей»/«кур»), so a raw prefix check misses ordinary forms.
//
// The rule below normalizes both sides with the same Russian normalization:
// Fold (lower case, «ё» as «е»), snowball stemming (searchtext.StemWord, the Go
// mirror of PostgreSQL 'russian'), «й» as «и», and a fleeting-vowel skeleton
// («е»/«о» dropped) for the comparison. Two words match when their stems are
// equal, when their skeletons are equal (length ≥ 2, e.g. «перец»/«перц» →
// «прц»), or when one stem starts with the other with length ≥ 3 (e.g.
// «кур»/«куриц»). Whole-word stems beat raw prefixes: «лук» must not flag
// «лукум» (Turkish delight, «рахат-лукум» in the seed), so that pair is an
// explicit neutralizer, like the allergen neutralizers in nutrition
// (coconut milk, nutmeg, tomato paste). False positives are otherwise
// preferred over false negatives: a missed unsafe dish reaches the plan,
// while an over-flagged one only hides with a warning.
//
// Multi-word ingredients («перец черный», «яйцо куриное») match on their noun
// words: adjectives («черный», «куриное») are dropped, any remaining noun may
// hit. That flags unspecified «перцем» for black-pepper never-eat without
// flagging «черный тмин» on «черный» alone. Unmatched lines never count
// (DESIGN §4).

var stemCache sync.Map // map[string]string

func stemCached(word string) string {
	if v, ok := stemCache.Load(word); ok {
		return v.(string)
	}
	s := searchtext.StemWord(word)
	stemCache.Store(word, s)
	return s
}

// isAdjectiveWord reports whether a folded word looks like a Russian
// adjective (it ends with an adjective ending with a root left). Ingredient
// heads («перец», «яйцо») are nouns; their modifiers («черный», «куриное»)
// are dropped from the never-eat text check.
func isAdjectiveWord(folded string) bool {
	w := []rune(folded)
	for _, e := range adjectiveTails {
		er := []rune(e)
		if len(er) >= len(w) {
			continue
		}
		if len(w)-len(er) < 3 {
			continue
		}
		match := true
		for i, r := range er {
			if w[len(w)-len(er)+i] != r {
				match = false
				break
			}
		}
		if match {
			return true
		}
	}
	return false
}

// adjectiveTails are the adjective endings that mark a modifier. They mirror
// the snowball adjective class (searchtext) without the one-letter tails.
var adjectiveTails = []string{
	"ими", "ыми", "его", "ого", "ему", "ому",
	"ее", "ие", "ые", "ое", "ей", "ий", "ый", "ой",
	"ем", "им", "ым", "ом", "их", "ых", "ую", "юю",
	"ая", "яя", "ою", "ею",
}

// entryNouns returns the noun words of an ingredient name for the text check:
// the folded words minus adjectives, or all words when nothing remains.
func entryNouns(name string) []string {
	words := strings.Fields(nutrition.Normalize(name))
	if len(words) == 0 {
		return nil
	}
	var nouns []string
	for _, w := range words {
		if !isAdjectiveWord(w) {
			nouns = append(nouns, w)
		}
	}
	if len(nouns) == 0 {
		return words
	}
	return nouns
}

// matchStems reports whether two folded words name the same product.
func matchStems(entryWord, recipeWord string) bool {
	a := stemCached(entryWord)
	b := stemCached(recipeWord)
	if a == "" || b == "" {
		return false
	}
	if a == b {
		return true
	}
	sa, sb := searchtext.StripFleeting(a), searchtext.StripFleeting(b)
	if sa != "" && sb != "" && sa == sb && runeLen(sa) >= 2 {
		return true
	}
	// «лукум» (рахат-лукум) is not onion: never flag it for «лук».
	if (a == "лук" && b == "лукум") || (a == "лукум" && b == "лук") {
		return false
	}
	ar, br := []rune(a), []rune(b)
	if len(ar) <= len(br) {
		if hasPrefixRunes(br, ar) && len(ar) >= 3 {
			return true
		}
	} else {
		if hasPrefixRunes(ar, br) && len(br) >= 3 {
			return true
		}
	}
	return false
}

func runeLen(s string) int { return len([]rune(s)) }

func hasPrefixRunes(s, prefix []rune) bool {
	if len(prefix) > len(s) {
		return false
	}
	for i, r := range prefix {
		if s[i] != r {
			return false
		}
	}
	return true
}

// neverInText reports whether a recipe text (a raw line or a title) names any
// «never eat» product: any noun of any never name matches any word of the
// text. Unmatched lines are filtered by the caller (DESIGN §4).
func neverInText(raw string, neverNames []string) bool {
	words := strings.Fields(nutrition.Normalize(raw))
	if len(words) == 0 {
		return false
	}
	for _, name := range neverNames {
		for _, noun := range entryNouns(name) {
			for _, w := range words {
				if matchStems(noun, w) {
					return true
				}
			}
		}
	}
	return false
}

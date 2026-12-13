package searchtext

import (
	"strings"
)

// StemRussian returns the Russian snowball stem of one word (already folded
// with Fold: lower case, «ё» as «е»). It mirrors PostgreSQL
// to_tsvector('russian', …) closely enough that an entry and a recipe word in
// different inflections meet on the same stem, without a new dependency.
// The algorithm follows snowballstem.org/algorithms/russian/stemmer.html:
// RV/R1/R2 regions, perfective-gerund, reflexive, adjectival, verb, noun,
// then «и», derivational («ост»/«ость» in R2), then tidy-up (superlative,
// undoubled «н», soft sign).
//
// The caller maps «й» to «и» after stemming (see StemWord): Russian
// inflections often swap them («яйцо»/«яиц», «герой»/«герои»), and conflating
// them favours false positives, which safety prefers.
func StemRussian(folded string) string {
	w := []rune(folded)
	if len(w) == 0 {
		return ""
	}
	pV, _, p2 := regions(w)

	// Step 1: perfective gerund, else reflexive + adjectival/verb/noun.
	if end, ok := findPerfective(w, pV); ok {
		w = w[:len(w)-len(end)]
	} else {
		if end, ok := findEnding(w, reflexiveEndings, pV); ok {
			w = w[:len(w)-len(end)]
		}
		if end, ok := findAdjectival(w, pV); ok {
			w = w[:len(w)-len(end)]
			// A participle may follow the adjective («бегавшая» = «бега»+«вш»+«ая»).
			if pend, ok := findParticiple(w, pV); ok {
				w = w[:len(w)-len(pend)]
			}
		} else if end, ok := findVerb(w, pV); ok {
			w = w[:len(w)-len(end)]
		} else if end, ok := findEnding(w, nounEndings, pV); ok {
			w = w[:len(w)-len(end)]
		}
	}

	// Step 2: trailing «и».
	if len(w) > 0 && w[len(w)-1] == 'и' && len(w) > pV {
		w = w[:len(w)-1]
	}

	// Step 3: derivational «ост»/«ость» in R2.
	if end, ok := findEndingIn(w, derivEndings, p2); ok {
		w = w[:len(w)-len(end)]
	}

	// Step 4 tidy-up: superlative, undoubled «н», soft sign.
	if end, ok := findEnding(w, superEndings, pV); ok {
		w = w[:len(w)-len(end)]
		if len(w) >= 2 && w[len(w)-1] == 'н' && w[len(w)-2] == 'н' && len(w)-1 > pV {
			w = w[:len(w)-1]
		}
	} else if len(w) >= 2 && w[len(w)-1] == 'н' && w[len(w)-2] == 'н' && len(w)-1 > pV {
		w = w[:len(w)-1]
	} else if len(w) > 0 && w[len(w)-1] == 'ь' && len(w) > pV {
		w = w[:len(w)-1]
	}
	return string(w)
}

// StemWord folds a raw word and returns its stem with «й» conflated to «и»
// (see StemRussian). Empty input gives empty output.
func StemWord(raw string) string {
	f := Fold(raw)
	if f == "" {
		return ""
	}
	s := StemRussian(f)
	if s == "" {
		return ""
	}
	// Conflate «й»/«и» after stemming so the endings above still see «й».
	if strings.ContainsRune(s, 'й') {
		s = strings.ReplaceAll(s, "й", "и")
	}
	return s
}

// StripFleeting removes the fleeting vowels «е» and «о» for the safety
// comparison («перец»/«перц», «сон»/«сна»): they appear and disappear between
// inflections. It runs on stems, not on raw words.
func StripFleeting(stem string) string {
	if stem == "" {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if r == 'е' || r == 'о' {
			return -1
		}
		return r
	}, stem)
}

// CommonPrefixLen reports the common prefix of a and b in runes.
func CommonPrefixLen(a, b string) int {
	ar, br := []rune(a), []rune(b)
	n := len(ar)
	if len(br) < n {
		n = len(br)
	}
	i := 0
	for i < n && ar[i] == br[i] {
		i++
	}
	return i
}

func isVowel(r rune) bool {
	switch r {
	case 'а', 'е', 'и', 'о', 'у', 'ы', 'э', 'ю', 'я':
		return true
	}
	return false
}

// regions returns the RV, R1 and R2 starts in runes. RV is after the first
// vowel, R1 after the first non-vowel following a vowel, R2 the same in R1.
func regions(w []rune) (pV, p1, p2 int) {
	pV, p1, p2 = len(w), len(w), len(w)
	for i, r := range w {
		if isVowel(r) {
			pV = i + 1
			break
		}
	}
	for i := 0; i+1 < len(w); i++ {
		if isVowel(w[i]) && !isVowel(w[i+1]) {
			p1 = i + 2
			break
		}
	}
	for i := p1; i+1 < len(w); i++ {
		if isVowel(w[i]) && !isVowel(w[i+1]) {
			p2 = i + 2
			break
		}
	}
	return pV, p1, p2
}

// findEnding returns the longest ending from the list that ends the word with
// its start at or after min (an RV/R2 boundary). Endings must be sorted
// longest first.
func findEnding(w []rune, endings []string, min int) ([]rune, bool) {
	for _, e := range endings {
		er := []rune(e)
		if len(er) == 0 || len(er) > len(w) {
			continue
		}
		start := len(w) - len(er)
		if start < min {
			continue
		}
		match := true
		for i, r := range er {
			if w[start+i] != r {
				match = false
				break
			}
		}
		if match {
			return er, true
		}
	}
	return nil, false
}

func findEndingIn(w []rune, endings []string, min int) ([]rune, bool) {
	return findEnding(w, endings, min)
}

// Perfective gerund: group 1 («в», «вши», «вшись») must follow «а»/«я» in RV;
// group 2 («ив», «ивши», «ившись», «ыв», «ывши», «ывшись») has no constraint.
func findPerfective(w []rune, pV int) ([]rune, bool) {
	for _, e := range perfectiveEndings {
		er := []rune(e)
		if len(er) > len(w) {
			continue
		}
		start := len(w) - len(er)
		if start < pV {
			continue
		}
		match := true
		for i, r := range er {
			if w[start+i] != r {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if e == "в" || e == "вши" || e == "вшись" {
			if start == 0 {
				continue
			}
			prev := w[start-1]
			if (prev != 'а' && prev != 'я') || start-1 < pV {
				continue
			}
		}
		return er, true
	}
	return nil, false
}

// Adjectival is an adjective ending optionally followed by a participle; here
// only the adjective part is removed, the caller tries the participle next.
func findAdjectival(w []rune, pV int) ([]rune, bool) {
	return findEnding(w, adjectiveEndings, pV)
}

// Participle group 1 must follow «а»/«я» in RV.
func findParticiple(w []rune, pV int) ([]rune, bool) {
	for _, e := range participleEndings {
		er := []rune(e)
		if len(er) > len(w) {
			continue
		}
		start := len(w) - len(er)
		if start < pV {
			continue
		}
		match := true
		for i, r := range er {
			if w[start+i] != r {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		if e == "ем" || e == "нн" || e == "вш" || e == "ющ" || e == "щ" {
			if start == 0 {
				continue
			}
			prev := w[start-1]
			if (prev != 'а' && prev != 'я') || start-1 < pV {
				continue
			}
		}
		return er, true
	}
	return nil, false
}

// Verb group 1 must follow «а»/«я» in RV.
func findVerb(w []rune, pV int) ([]rune, bool) {
	for _, e := range verbEndings {
		er := []rune(e)
		if len(er) > len(w) {
			continue
		}
		start := len(w) - len(er)
		if start < pV {
			continue
		}
		match := true
		for i, r := range er {
			if w[start+i] != r {
				match = false
				break
			}
		}
		if !match {
			continue
		}
		switch e {
		case "ла", "на", "ете", "йте", "ли", "й", "л", "ем", "н", "ло", "но", "ет", "ют", "ны", "ть", "ешь", "нно":
			if start == 0 {
				continue
			}
			prev := w[start-1]
			if (prev != 'а' && prev != 'я') || start-1 < pV {
				continue
			}
		}
		return er, true
	}
	return nil, false
}


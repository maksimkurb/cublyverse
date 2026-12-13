// Package searchtext holds the text folding shared by the catalogues: the Go
// mirror of the SQL function craft_search_text (migration 00020).
package searchtext

import "strings"

// Accented and Plain mirror craft_search_text of the database: the letter at
// a position of Accented is replaced by the one at the same position of Plain.
// «ё» folds to «е».
const (
	Accented = "áàâäãåąāčćçďéèêëěęēíìîïīĺľłňńñóòôöõőōřŕšśşťţúùûüůűūýÿžźżё"
	Plain    = "aaaaaaaacccdeeeeeeeiiiiilllnnnooooooorrsssttuuuuuuuyyzzzе"
)

var foldAccents = func() *strings.Replacer {
	from, to := []rune(Accented), []rune(Plain)
	pairs := make([]string, 0, 2*len(from))
	for i := range from {
		pairs = append(pairs, string(from[i]), string(to[i]))
	}
	return strings.NewReplacer(pairs...)
}()

// Fold lowers a text and drops the diacritics search ignores (and «ё»). It
// gives the same result as craft_search_text.
func Fold(value string) string {
	return foldAccents.Replace(strings.ToLower(value))
}

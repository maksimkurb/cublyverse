package searchtext

// Ending lists of the Russian snowball stemmer, longest first in each class.
// They mirror snowballstem.org/algorithms/russian/stemmer.html («ё» already
// folded to «е»).

var perfectiveEndings = []string{
	"ившись", "ывшись", "вшись",
	"ивши", "ывши", "вши",
	"ив", "ыв", "в",
}

var adjectiveEndings = []string{
	"ими", "ыми", "его", "ого", "ему", "ому",
	"ее", "ие", "ые", "ое", "ей", "ий", "ый", "ой",
	"ем", "им", "ым", "ом", "их", "ых", "ую", "юю",
	"ая", "яя", "ою", "ею",
}

var participleEndings = []string{
	"ивш", "ывш", "ующ",
	"ем", "нн", "вш", "ющ", "щ",
}

var reflexiveEndings = []string{"ся", "сь"}

var verbEndings = []string{
	"ейте", "уйте", "ешь",
	"ила", "ыла", "ена", "ите", "или", "ыли",
	"ило", "ыло", "ено", "ует", "уют",
	"ены", "ить", "ыть", "ишь",
	"ете", "йте", "нно",
	"ла", "на", "ли", "ло", "но", "ет", "ют", "ны", "ть",
	"ей", "уй", "ил", "ыл", "им", "ым", "ен",
	"ят", "ит", "ыт", "ую", "ю",
	"ем", "й", "л", "н",
}

var nounEndings = []string{
	"иями", "иям", "ием", "ией",
	"иях", "ях", "ах",
	"ями", "ами",
	"ев", "ов", "ие", "ье", "еи", "ии",
	"ий", "ей", "ой", "ем", "ам", "ом", "ию", "ью", "ия", "ья",
	"а", "е", "и", "й", "о", "у", "ы", "ь", "ю", "я",
}

var superEndings = []string{"ейше", "ейш"}

var derivEndings = []string{"ость", "ост"}

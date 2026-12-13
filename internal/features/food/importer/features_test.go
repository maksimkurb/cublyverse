package importer_test

import (
	"slices"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
)

func TestClassify(t *testing.T) {
	c := newClassifier(t)
	tests := []struct {
		name    string
		title   string
		rubrics []string
		steps   string
		dish    string
		cuisine string
		equip   []string
	}{
		{"soup by rubric, cuisine by title word", "Борщ с фасолью", []string{"Бульоны и супы", "Горячие супы", "Борщ"}, "", "soup", "ukrainian", nil},
		{"national rubric wins over the title", "Борщ", []string{"Бульоны и супы", "Горячие супы", "Борщ", "Русская"}, "", "soup", "russian", nil},
		{"unknown chain falls back to its parent", "Суп", []string{"Бульоны и супы", "Горячие супы", "Придуманная рубрика"}, "", "soup", "other", nil},
		{"no rubric at all", "Что-то странное", nil, "", "other", "other", nil},
		{"generic main refined by a title word", "Рагу из курицы", []string{"Горячие блюда", "Курица"}, "", "stew", "other", nil},
		{"title word only counts as a word start", "Супер быстрая курица", []string{"Горячие блюда", "Курица"}, "", "main", "other", nil},
		{"snack rubric", "Канапе с сыром", []string{"Закуски"}, "", "snack", "other", nil},

		{"hard oven word", "Курица", []string{"Горячие блюда", "Курица"}, "Поставьте в духовку на 40 минут.", "main", "other", []string{"oven"}},
		{"one soft oven word is not enough", "Курица", []string{"Горячие блюда", "Курица"}, "Можно запекать.", "main", "other", nil},
		{"two soft oven words are", "Курица", []string{"Горячие блюда", "Курица"}, "Выпекать час. Затем запекать ещё.", "main", "other", []string{"oven"}},
		{"alternative is not required", "Курица", []string{"Горячие блюда", "Курица"}, "Взбейте венчиком или миксером.", "main", "other", nil},
		{"required mixer", "Крем", []string{"Горячие блюда"}, "Взбейте миксером.", "main", "other", []string{"mixer"}},
		{"the stem starts a word", "Курица", []string{"Горячие блюда", "Курица"}, "Как указано выше.", "main", "other", nil},
		{"word match: wok", "Курица", []string{"Горячие блюда", "Курица"}, "Обжарьте в воке.", "main", "other", []string{"wok"}},
		{"word match does not hit a longer word", "Курица", []string{"Горячие блюда", "Курица"}, "Вокруг вок.", "main", "other", nil},
		{"title mention counts", "Рыба в духовке", []string{"Горячие блюда"}, "", "main", "other", []string{"oven"}},
		{"rubric equipment", "Курица", []string{"Готовим в мультиварке"}, "", "main", "other", []string{"multicooker"}},
		{"multicooker recipe with baking does not get an oven", "Запеканка в мультиварке", []string{"Готовим в мультиварке"}, "Режим выпечка. Запекать 60 минут. Выпекать до готовности.", "main", "other", []string{"multicooker"}},
		{"steamer recipe with baking does not get an oven", "Курица", []string{"Горячие блюда"}, "Готовьте в пароварке. Запекать не нужно, выпекать тоже.", "main", "other", []string{"steamer"}},
		{"multicooker plus an explicit oven word keeps both", "Курица", []string{"Готовим в мультиварке"}, "Разогрейте духовку. Затем в мультиварку.", "main", "other", []string{"multicooker", "oven"}},
		{"airfryer recipe with a title bake word", "Запеченная курица в аэрогриле", []string{"Горячие блюда"}, "", "main", "other", []string{"airfryer"}},
		{"yo folds to ye", "Курица", []string{"Горячие блюда"}, "Выпечку отправьте в Духовку", "main", "other", []string{"oven"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var steps []string
			if tt.steps != "" {
				steps = []string{tt.steps}
			}
			got := c.Classify(tt.title, tt.rubrics, steps)
			if got.DishType != tt.dish || got.Cuisine != tt.cuisine {
				t.Errorf("dish/cuisine = %s/%s, want %s/%s", got.DishType, got.Cuisine, tt.dish, tt.cuisine)
			}
			if !slices.Equal(got.Equipment, tt.equip) && !(len(got.Equipment) == 0 && len(tt.equip) == 0) {
				t.Errorf("equipment = %v, want %v", got.Equipment, tt.equip)
			}
		})
	}
}

func TestMainIngredientAndProtein(t *testing.T) {
	g := func(v float64) *float64 { return &v }
	tests := []struct {
		name    string
		lines   []importer.MainLine
		main    int
		protein string
	}{
		{"heaviest non-staple is main, the meat still names the dish", []importer.MainLine{
			{Matched: true, Grams: g(50), Staple: true},
			{Matched: true, Grams: g(300), ProteinKind: "none"},
			{Matched: true, Grams: g(200), ProteinKind: "beef"},
		}, 1, "beef"},
		{"heaviest meat wins", []importer.MainLine{
			{Matched: true, Grams: g(100), ProteinKind: "chicken"},
			{Matched: true, Grams: g(400), ProteinKind: "pork"},
		}, 1, "pork"},
		{"no grams: the first", []importer.MainLine{
			{Matched: true, ProteinKind: "fish"},
			{Matched: true, ProteinKind: "pork"},
		}, 0, "fish"},
		{"known grams beat unknown", []importer.MainLine{
			{Matched: true, ProteinKind: "fish"},
			{Matched: true, Grams: g(10), ProteinKind: "pork"},
		}, 1, "pork"},
		{"egg only when it is the main ingredient", []importer.MainLine{
			{Matched: true, Grams: g(300), ProteinKind: "none"},
			{Matched: true, Grams: g(100), ProteinKind: "egg"},
		}, 0, "none"},
		{"egg main", []importer.MainLine{
			{Matched: true, Grams: g(300), ProteinKind: "egg"},
			{Matched: true, Grams: g(100), ProteinKind: "none"},
		}, 0, "egg"},
		{"unmatched, optional and staple lines never count", []importer.MainLine{
			{Matched: false, Grams: g(900), ProteinKind: "beef"},
			{Matched: true, Optional: true, ProteinKind: "pork"},
			{Matched: true, Staple: true, Grams: g(900), ProteinKind: "none"},
		}, -1, "none"},
		{"no lines", nil, -1, "none"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := importer.MainIngredient(tt.lines); got != tt.main {
				t.Errorf("main = %d, want %d", got, tt.main)
			}
			if got := importer.ProteinKind(tt.lines); got != tt.protein {
				t.Errorf("protein = %s, want %s", got, tt.protein)
			}
		})
	}
}

// Package nutrition computes what a recipe gives per serving from its
// ingredients, and the labels derived from it (docs/food/DESIGN.md §3,
// «Клетчатка и ярлыки»). It is pure: no database, no I/O.
package nutrition

// Label codes of food_recipes.labels.
const (
	LabelFiberHigh = "fiber_high"
	LabelLowFat    = "low_fat"
)

// Fixed label thresholds per serving (FR-SET-5): not configurable.
const (
	// FiberHighGrams is the least fibre of a "много клетчатки" serving.
	FiberHighGrams = 5.0
	// LowFatGrams is the most fat of a "нежирное" serving.
	LowFatGrams = 10.0
)

// MaxPortionKcal is the most a serving can plausibly hold; the importer drops
// source values above it too. A calculation above it comes from a typo in an
// amount («1500 кг» of onion) and is thrown away whole.
const MaxPortionKcal = 2500

// Per100 is the nutrition of 100 g of an ingredient; a nil value is unknown.
type Per100 struct {
	Kcal, Protein, Fat, Carbs, Fiber *float64
}

// Line is one recipe ingredient line as the calculation needs it.
type Line struct {
	// Per100 is nil for a line without an approved reference ingredient
	// (unmatched, or a draft): it adds nothing.
	Per100 *Per100
	// Grams is nil when the amount is unknown.
	Grams *float64
	// Optional is a "по вкусу" line: it is not a gap when it adds nothing.
	Optional bool
}

// Result is the nutrition of one serving.
type Result struct {
	// Kcal, Protein, Fat, Carbs and Fiber are nil when nothing can be said:
	// servings unknown, or no line contributed to the value.
	Kcal, Protein, Fat, Carbs, Fiber *float64
	// FiberPartial: some line that should count had no grams or no fibre
	// data, so Fiber is a lower bound.
	FiberPartial bool
	// MacrosComplete: every line that should count contributed to all of
	// kcal, protein, fat and carbs, so they are not a lower bound.
	MacrosComplete bool
}

// Portion adds up the lines and divides by servings. A line counts when it has
// an approved ingredient and grams; a non-optional line that cannot count is a
// gap (it makes the fibre partial and the macros incomplete). servings of nil
// or below 1, and a serving above MaxPortionKcal, give an empty Result: the
// per-serving amount is unknown or not believable.
func Portion(lines []Line, servings *int32) Result {
	if servings == nil || *servings < 1 {
		return Result{}
	}
	var sums [5]struct {
		v   float64
		any bool
	}
	var fiberGap, macroGap bool
	for _, l := range lines {
		if l.Per100 == nil || l.Grams == nil {
			if !l.Optional {
				fiberGap, macroGap = true, true
			}
			continue
		}
		vals := [5]*float64{l.Per100.Kcal, l.Per100.Protein, l.Per100.Fat, l.Per100.Carbs, l.Per100.Fiber}
		for i, v := range vals {
			if v == nil {
				if !l.Optional {
					if i == 4 {
						fiberGap = true
					} else {
						macroGap = true
					}
				}
				continue
			}
			sums[i].v += *l.Grams * *v / 100
			sums[i].any = true
		}
	}
	if sums[0].any && sums[0].v/float64(*servings) > MaxPortionKcal {
		return Result{}
	}
	per := func(i int) *float64 {
		if !sums[i].any {
			return nil
		}
		v := sums[i].v / float64(*servings)
		return &v
	}
	return Result{
		Kcal: per(0), Protein: per(1), Fat: per(2), Carbs: per(3), Fiber: per(4),
		FiberPartial: fiberGap, MacrosComplete: !macroGap && sums[0].any,
	}
}

// Labels returns the label codes of a serving with the given fibre and fat in
// grams (nil is unknown and earns no label).
func Labels(fiber, fat *float64) []string {
	labels := []string{}
	if fiber != nil && *fiber >= FiberHighGrams {
		labels = append(labels, LabelFiberHigh)
	}
	if fat != nil && *fat <= LowFatGrams {
		labels = append(labels, LabelLowFat)
	}
	return labels
}

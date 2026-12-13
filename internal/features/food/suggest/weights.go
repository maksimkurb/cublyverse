// Package suggest is the deterministic week planner of the food module
// (DESIGN §4, story F5-2). It is pure: the service loads the candidate pool
// (recipes with their features), the members' tastes, the pantry state and the
// standing plan, and this package decides which dish goes into which slot.
//
// The plan is a greedy pass over the days in order with per-slot scoring.
// Every number below is a DESIGN §4 weight; the weights live here and the
// document points at this package as their owner.
package suggest

// Scoring weights (DESIGN §4, "Оценка").
const (
	// WeightRating multiplies rating_bayes (0–5).
	WeightRating = 1.0
	// KnownLikedBonus rewards a dish from food_known_dishes(liked).
	KnownLikedBonus = 2.0
	// KnownAvoidPenalty punishes a dish from food_known_dishes(avoid).
	KnownAvoidPenalty = -3.0
	// CuisinePreferBonus rewards a preferred cuisine.
	CuisinePreferBonus = 1.0
	// CuisineAvoidPenalty punishes an avoided cuisine. The neutral cuisine
	// "other" is neither preferred nor avoided and scores nothing.
	CuisineAvoidPenalty = -3.0
	// LabelBonus rewards each of the fiber_high and low_fat labels.
	LabelBonus = 0.5
	// HaveShareWeight multiplies the share of the ingredients at home.
	HaveShareWeight = 2.0
	// FreshBonus rewards a dish that uses a product expiring in 0–3 days.
	FreshBonus = 2.0
	// DislikePenalty punishes every disliked ingredient of a member.
	DislikePenalty = -2.0
	// TagPenalty punishes every match with a reason tag of a member's note
	// (fatty, long, spicy, ing:<id>).
	TagPenalty = -1.0
	// SeedJitter is the deterministic spread of one seed: every candidate
	// gets a shift in [-SeedJitter, +SeedJitter] from hash(seed, recipe).
	// Another seed gives another, equally reasonable week ("Собрать заново").
	SeedJitter = 0.3
)

// Planner limits (DESIGN §4).
const (
	// RepeatDays is the repeat window: a dish (by duplicate group) with a
	// planned or cooked entry within RepeatDays before or after the slot day
	// is skipped, unless it is a favourite. Skipped entries do not count.
	RepeatDays = 14
	// RepeatDaysFallback is the narrowed window when the pool is empty.
	RepeatDaysFallback = 7
	// TimeRelaxNum/TimeRelaxDen widen the cooking-time limit when the pool
	// is empty even in the narrowed window (45 min becomes 67, 90 becomes
	// 135).
	TimeRelaxNum = 3
	TimeRelaxDen = 2
	// MaxLeftovers caps the cook-ahead: up to two following lunches become
	// leftovers of a soup or a stew placed for lunch.
	MaxLeftovers = 2
	// CookMeal is the only meal the planner cooks ahead for.
	CookMeal = "lunch"
)

// NeutralCuisine is the cuisine code that is never preferred nor avoided.
const NeutralCuisine = "other"

// NoProtein is the protein_kind that never clashes with the chain rule.
const NoProtein = "none"

// Dish types cooked ahead (DESIGN §4): a soup or a stew placed for lunch
// becomes cook with up to MaxLeftovers leftovers.
func isCookAheadDish(dishType string) bool {
	return dishType == "soup" || dishType == "stew"
}

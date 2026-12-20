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
	// FamilyPenalty punishes every previous dish of the same family in the
	// week (the maximum count over the candidate's family keys, see
	// FamilyKeys): the second «оладьи» of the week must beat other families
	// by this margin even below the stage cap.
	FamilyPenalty = -1.0
	// FlourPenalty punishes every floury main already in the lunch+dinner
	// week (see IsFloury): below the stage cap, variety still wins.
	FlourPenalty = -1.5
	// SoupBonus rewards a lunch soup while the week still has fewer than
	// MinLunchSoups lunch soups (in-loop, DESIGN §4): the first two lunches
	// prefer a soup candidate over a same-rated main.
	SoupBonus = 1.5
	// FiberGoalWeight scales the fiber-goal bonus: a dish whose fiber per
	// portion reaches the daily goal (clamp(fiber/goal, 0, 1)) earns this
	// many points; unknown fiber earns nothing and is not punished. Only
	// applied when a goal is set (Input.FiberGoalG > 0).
	FiberGoalWeight = 2.0
	// ProteinGoalWeight scales the protein preset bonus (balance=protein):
	// a dish earns this many points times clamp(protein/ProteinGoalG, 0, 1);
	// unknown protein earns nothing and is not punished.
	ProteinGoalWeight = 2.0
	// ProteinGoalG is the saturation point of the protein preset: 40 g of
	// protein per portion is a generous meat/fish main (roughly 150–200 g of
	// cooked meat), so dishes at or above it get the full bonus and cannot
	// outrun rating and taste signals by protein alone.
	ProteinGoalG = 40.0
	// LightKcalWeight is the magnitude of the light preset penalty
	// (balance=light): a dish at or above LightKcalFullG kcal per portion
	// loses this many points; unknown kcal earns no penalty.
	LightKcalWeight = 2.0
	// LightKcalFreeG and LightKcalFullG bound the light ramp: at or below
	// 350 kcal a portion is light enough to escape the penalty, at 800 kcal
	// (a rich main) the penalty is full. The ramp between them avoids a
	// cliff where one extra calorie flips a dish in or out.
	LightKcalFreeG = 350.0
	LightKcalFullG = 800.0
)

// Balance presets of one generation run (Input.Balance): the service maps
// the API enum onto these values.
const (
	BalanceDefault = ""
	BalanceFiber   = "fiber"
	BalanceProtein = "protein"
	BalanceLight   = "light"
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
	// DinnerMeal is the meal whose leftovers go to the next lunch when the
	// space turned on «ужин доедаем на обед».
	DinnerMeal = "dinner"
	// FamilyCapPrimary caps one family at one dish per week in the primary
	// stage, separately for breakfasts and for lunch+dinner (lunch and
	// dinner share a family, so вареники at lunch block вареники at dinner).
	FamilyCapPrimary = 1
	// FamilyCapFallback relaxes the family cap when the primary pool is
	// empty; the last relaxation stage lifts it entirely so a slot still
	// fills from a one-family pool (e.g. only «оладьи» for breakfasts).
	FamilyCapFallback = 2
	// FlourCapPrimary caps floury mains (see IsFloury) across lunch+dinner
	// of the week in the primary stage.
	FlourCapPrimary = 2
	// FlourCapFallback relaxes the flour cap when the primary pool is
	// empty; the last relaxation stage lifts it entirely to fill slots.
	FlourCapFallback = 3
	// MinLunchSoups is the number of distinct lunch soups the in-loop
	// SoupBonus steers the week towards.
	MinLunchSoups = 2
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

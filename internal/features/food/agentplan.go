package food

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/suggest"
)

// Hermes-assisted week planning (DESIGN §4): when a space enabled
// «ИИ-планировщик» and the server agent is configured, generation first asks
// the agent to distribute dishes over the fillable slots from Go-built
// candidate batches (at most 3 calls — the Hermes baseline prompt is huge),
// Go validates every assignment, and the deterministic planner fills and
// repairs the rest. Any agent failure (unconfigured, error, timeout, garbage)
// stops the rounds and leaves the deterministic week unchanged.

// WithPlanner wires the chat client used for week planning. It should carry
// the planner timeout (agent.PlannerFromConfig), not the voice one.
func WithPlanner(chat voiceAgent) Option {
	return func(s *Service) { s.planner = chat }
}

// sessionDeleter is implemented by clients that can drop a Hermes session
// thread (*agent.Chat). Stateless one-shot calls (step markup, planner
// rounds) delete their thread right after the call so the profile does not
// accumulate a session per recipe/round; failure is logged, never fatal.
type sessionDeleter interface {
	DeleteSession(ctx context.Context, id string) error
}

func deleteAgentSession(ctx context.Context, client any, id string) {
	if id == "" {
		return
	}
	d, ok := client.(sessionDeleter)
	if !ok {
		return
	}
	if err := d.DeleteSession(ctx, id); err != nil {
		slog.WarnContext(ctx, "food agent session delete failed", slog.String("error", err.Error()))
	}
}

// agentConfigured reports whether a usable planning client is wired.
func (s *Service) agentConfigured() bool {
	if s.planner != nil {
		return s.planner.Configured()
	}
	if s.voiceChat != nil {
		return s.voiceChat.Configured()
	}
	return false
}

const (
	maxAgentRounds = 3
	// Candidate batch quotas per round (DESIGN §4): breakfast gets its own
	// pool, lunch+dinner share the mains pool, snack its own.
	agentBatchBreakfast = 40
	agentBatchMain      = 140
	agentBatchSnack     = 30
	agentBatchTotal     = 180
)

// agentAssignment is one slot the agent filled, with up to two ready-made
// alternatives for the same slot (validated like the assignment itself).
type agentAssignment struct {
	Day          string   `json:"day"`
	Slot         string   `json:"slot"`
	RecipeID     string   `json:"recipe_id"`
	Alternatives []string `json:"alternatives"`
}

// agentReply is the parsed answer of one planning round.
type agentReply struct {
	Assignments []agentAssignment `json:"assignments"`
	NeedMore    bool              `json:"need_more"`
	Reason      string            `json:"reason"`
}

// agentSlot is one fillable slot offered to the agent.
type agentSlot struct {
	Day   time.Time
	Meal  string
	Limit int
}

// agentCandidate is the compact candidate payload of one batch.
type agentCandidate struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	Type    string  `json:"type"`
	Protein string  `json:"protein"`
	Cuisine string  `json:"cuisine,omitempty"`
	Minutes *int    `json:"minutes"`
	Rating  float64 `json:"rating"`
	Family  string  `json:"family,omitempty"`
	Floury  bool    `json:"floury"`
	// Per-portion nutrition, sent only with household instructions, which
	// may ask about it.
	Fiber    *float64 `json:"fiber_g,omitempty"`
	ProteinG *float64 `json:"protein_g,omitempty"`
	Kcal     *float64 `json:"kcal,omitempty"`
}

// fillableSlots mirrors suggest fillableUncached (past days never fill,
// cooked/skipped never, planned only in mode all, a leftover only with its
// cook): the slots the agent may be offered.
func fillableSlots(in suggest.Input) []agentSlot {
	keptBy := map[[2]any]suggest.Kept{}
	key := func(day time.Time, meal string) [2]any { return [2]any{formatPlanDay(day), meal} }
	for _, k := range in.Kept {
		keptBy[key(k.Day, k.Meal)] = k
	}
	memo := map[[2]any]bool{}
	var fillable func(day time.Time, meal string) bool
	fillable = func(day time.Time, meal string) bool {
		k := key(day, meal)
		if v, ok := memo[k]; ok {
			return v
		}
		v := true
		switch {
		case day.Before(in.Today):
			v = false
		default:
			if kept, ok := keptBy[k]; ok {
				switch {
				case kept.Status != "planned" || !in.ReplacePlanned:
					v = false
				case kept.Leftover:
					cookMeal := kept.CookMeal
					if cookMeal == "" {
						cookMeal = meal
					}
					v = fillable(kept.CookDay, cookMeal)
				}
			}
		}
		memo[k] = v
		return v
	}
	var out []agentSlot
	for _, d := range in.Days {
		for _, m := range d.Meals {
			if fillable(d.Day, m) {
				out = append(out, agentSlot{Day: d.Day, Meal: m})
			}
		}
	}
	return out
}

// agentMealCategory mirrors the weekly balance categories of suggest.
func agentMealCategory(meal string) string {
	switch meal {
	case "breakfast":
		return "breakfast"
	case "lunch", "dinner":
		return "main"
	default:
		return meal
	}
}

const agentPlannerSystem = `You distribute recipes over week slots. Reply with ONLY a JSON object. Do not call any tools and do not run code.
Assign ONE recipe_id per listed slot, only ids from the candidate list, never invent ids.
Dish type must fit the slot: breakfast = breakfast/porridge/sandwich-snack only and within the slot limit (unknown minutes fits breakfast only for a favourite or known-liked dish); lunch = soup/stew/main; dinner = main/stew; snack = snack/salad/bake/dessert/drink. Respect each slot limit in minutes.
Prefer variety: same family at most once if possible, floury lunch+dinner dishes at most 2, at least 2 lunch soups, fish and legume at least once each, higher rating preferred.
Fill EVERY listed slot from this batch whenever any candidate fits it — variety rules above are preferences, not reasons to leave a slot empty. For each assignment also propose up to TWO ready-made alternatives in its "alternatives" array: other ids from this batch that would fit the same slot (same type and limit rules, respecting household_instructions when given), different dishes, not assigned to any other slot — the family swaps to one of them in one tap. Answer: {"assignments":[{"day":"YYYY-MM-DD","slot":"breakfast","recipe_id":"uuid","alternatives":["uuid","uuid"]}],"need_more":false}. Use {"need_more":true,"reason":"..."} only when some slot has NO fitting candidate in this batch.`

// parseAgentReply parses one agent answer defensively: code fences and
// surrounding prose (despite JSON mode) are stripped.
func parseAgentReply(content string) (agentReply, error) {
	text := strings.TrimSpace(content)
	if strings.HasPrefix(text, "```") {
		text = strings.TrimPrefix(text, "```")
		text = strings.TrimPrefix(text, "json")
		if i := strings.LastIndex(text, "```"); i >= 0 {
			text = text[:i]
		}
		text = strings.TrimSpace(text)
	}
	var reply agentReply
	if err := json.Unmarshal([]byte(text), &reply); err == nil {
		return reply, nil
	}
	start, end := strings.Index(text, "{"), strings.LastIndex(text, "}")
	if start < 0 || end <= start {
		return agentReply{}, fmt.Errorf("agent planner: answer is not JSON")
	}
	if err := json.Unmarshal([]byte(text[start:end+1]), &reply); err != nil {
		return agentReply{}, fmt.Errorf("agent planner: answer is not JSON")
	}
	return reply, nil
}

// agentPlan runs the planning rounds over the scored candidates and returns
// the accepted assignments as pinned kept entries for suggest.Plan. used is
// true when at least one round returned a usable JSON answer; rounds counts
// the calls made. Any failure stops the rounds silently (fallback).
func (s *Service) agentPlan(ctx context.Context, in suggest.Input, prefs Prefs, cands []suggest.Candidate, progress ProgressFunc) ([]suggest.Kept, map[swapKey][]string, bool, int) {
	slots := fillableSlots(in)
	if len(slots) == 0 || len(cands) == 0 {
		return nil, nil, false, 0
	}
	byID := map[string]suggest.Candidate{}
	byGroup := map[string]suggest.Candidate{}
	for _, c := range cands {
		byID[c.ID] = c
		if _, ok := byGroup[c.Group]; !ok && c.Group != "" {
			byGroup[c.Group] = c
		}
	}
	fillSet := map[[2]any]bool{}
	for i, sl := range slots {
		slots[i].Limit = slotLimit(sl.Day, sl.Meal, prefs)
		fillSet[[2]any{formatPlanDay(sl.Day), sl.Meal}] = true
	}
	// Weekly counters seeded with the standing dishes that stay (the same
	// seeding suggest.Plan does): groups used, family counts, floury mains,
	// lunch soups.
	usedGroups := map[string]bool{}
	families := map[string]map[string]int{}
	floury := 0
	soups := 0
	addCounts := func(c suggest.Candidate, meal string) {
		cat := agentMealCategory(meal)
		if families[cat] == nil {
			families[cat] = map[string]int{}
		}
		for _, k := range suggest.FamilyKeys(c) {
			families[cat][k]++
		}
		if (meal == "lunch" || meal == "dinner") && suggest.IsFloury(c) {
			floury++
		}
		if meal == "lunch" && c.DishType == "soup" {
			soups++
		}
	}
	for _, k := range in.Kept {
		if k.Leftover || fillSet[[2]any{formatPlanDay(k.Day), k.Meal}] {
			continue
		}
		if k.Group != "" {
			usedGroups[k.Group] = true
		}
		if c, ok := byGroup[k.Group]; ok {
			addCounts(c, k.Meal)
		}
	}
	// Ranked pools per meal group, deterministic score order.
	taken := map[string]bool{}
	for g := range usedGroups {
		taken[g] = true
	}
	poolLimit := func(meals ...string) int {
		best := 0
		for _, sl := range slots {
			for _, m := range meals {
				if sl.Meal == m && sl.Limit > best {
					best = sl.Limit
				}
			}
		}
		return best
	}
	neededMeal := func(meal string) bool {
		for _, sl := range slots {
			if sl.Meal == meal {
				return true
			}
		}
		return false
	}
	type pool struct {
		name  string
		meals []string
		quota int
		list  []suggest.Candidate
	}
	var pools []*pool
	rankDay := slots[0].Day
	if neededMeal(MealBreakfast) {
		pools = append(pools, &pool{name: "breakfast", meals: []string{MealBreakfast}, quota: agentBatchBreakfast,
			list: suggest.RankCandidates(cands, rankDay, []string{MealBreakfast}, poolLimit(MealBreakfast), in.Recent, taken, prefs.CuisinesPrefer, prefs.CuisinesAvoid, in.FiberGoalG, in.Balance, in.Seed)})
	}
	if neededMeal(MealLunch) || neededMeal(MealDinner) {
		pools = append(pools, &pool{name: "main", meals: []string{MealLunch, MealDinner}, quota: agentBatchMain,
			list: suggest.RankCandidates(cands, rankDay, []string{MealLunch, MealDinner}, poolLimit(MealLunch, MealDinner), in.Recent, taken, prefs.CuisinesPrefer, prefs.CuisinesAvoid, in.FiberGoalG, in.Balance, in.Seed)})
	}
	if neededMeal(MealSnack) {
		pools = append(pools, &pool{name: "snack", meals: []string{MealSnack}, quota: agentBatchSnack,
			list: suggest.RankCandidates(cands, rankDay, []string{MealSnack}, poolLimit(MealSnack), in.Recent, taken, prefs.CuisinesPrefer, prefs.CuisinesAvoid, in.FiberGoalG, in.Balance, in.Seed)})
	}
	offsets := map[string]int{}
	accepted := map[[2]any]bool{}
	agentAlts := map[swapKey][]string{}
	altReserved := map[string]bool{}
	var pinned []suggest.Kept
	sent := map[string]bool{}
	dropped := map[string]int{}
	used := false
	rounds := 0
	for round := 1; round <= maxAgentRounds; round++ {
		var remaining []agentSlot
		for _, sl := range slots {
			if !accepted[[2]any{formatPlanDay(sl.Day), sl.Meal}] {
				remaining = append(remaining, sl)
			}
		}
		if len(remaining) == 0 {
			break
		}
		// Next batch: quotas of the pools the remaining slots need, deduped.
		needPool := map[string]bool{}
		for _, sl := range remaining {
			switch sl.Meal {
			case MealBreakfast:
				needPool["breakfast"] = true
			case MealLunch, MealDinner:
				needPool["main"] = true
			default:
				needPool["snack"] = true
			}
		}
		var batch []suggest.Candidate
		seen := map[string]bool{}
		for _, p := range pools {
			if !needPool[p.name] {
				continue
			}
			from := offsets[p.name]
			to := from + p.quota
			if to > len(p.list) {
				to = len(p.list)
			}
			for _, c := range p.list[from:to] {
				if !seen[c.ID] {
					seen[c.ID] = true
					batch = append(batch, c)
				}
			}
			offsets[p.name] = to
		}
		if len(batch) == 0 {
			break
		}
		if len(batch) > agentBatchTotal {
			batch = batch[:agentBatchTotal]
		}
		for _, c := range batch {
			sent[c.ID] = true
		}
		if progress != nil {
			p := 0.4 + 0.13*float64(round-1)
			if p > 0.8 {
				p = 0.8
			}
			progress(fmt.Sprintf("ИИ подбирает неделю… пачка %d", round), p)
		}
		payload := agentPromptPayload(remaining, batch, families, floury, soups, in.Balance, prefs.PlannerInstructions)
		raw, err := json.Marshal(payload)
		if err != nil {
			break
		}
		temp := 0.2
		rounds++
		resp, err := s.planner.Complete(ctx, agent.ChatRequest{
			Messages: []agent.Message{
				{Role: "system", Content: agentPlannerSystem + agentBalanceLine(in.Balance) + agentInstructionsLine(prefs.PlannerInstructions)},
				{Role: "user", Content: string(raw)},
			},
			JSONMode:    true,
			Temperature: &temp,
		})
		if err != nil {
			slog.Warn("food agent planner: call failed, deterministic fill", slog.String("reason", err.Error()))
			break
		}
		// Rounds are stateless (constraints are resent each round): drop
		// this round's thread instead of accumulating one per round.
		deleteAgentSession(ctx, s.planner, resp.SessionID)
		reply, err := parseAgentReply(resp.Content)
		if err != nil {
			slog.Warn("food agent planner: unparsable answer, deterministic fill")
			break
		}
		used = true
		slotByKey := map[[2]any]agentSlot{}
		for _, sl := range remaining {
			slotByKey[[2]any{formatPlanDay(sl.Day), sl.Meal}] = sl
		}
		for _, a := range reply.Assignments {
			k := [2]any{a.Day, a.Slot}
			sl, ok := slotByKey[k]
			if !ok || accepted[k] {
				dropped["slot"]++
				continue
			}
			c, ok := byID[a.RecipeID]
			if !ok || !sent[a.RecipeID] {
				dropped["candidate"]++
				continue
			}
			if suggest.IsDoughComponent(c.Title) || !suggest.FitsMeal(c, sl.Meal) {
				dropped["type"]++
				continue
			}
			if sl.Meal == MealBreakfast && c.TotalMin == nil && !c.Favorite && c.Known <= 0 {
				dropped["time"]++
				continue
			}
			if c.TotalMin != nil && *c.TotalMin > sl.Limit {
				dropped["time"]++
				continue
			}
			if !c.Favorite {
				if usedGroups[c.Group] {
					dropped["group"]++
					continue
				}
				cat := agentMealCategory(sl.Meal)
				famOver := false
				for _, fk := range suggest.FamilyKeys(c) {
					if families[cat][fk] >= 2 {
						famOver = true
						break
					}
				}
				if famOver {
					dropped["family"]++
					continue
				}
				if (sl.Meal == MealLunch || sl.Meal == MealDinner) && suggest.IsFloury(c) && floury >= 3 {
					dropped["floury"]++
					continue
				}
			}
			accepted[k] = true
			usedGroups[c.Group] = true
			addCounts(c, sl.Meal)
			pinned = append(pinned, suggest.Kept{
				Day: sl.Day, Meal: sl.Meal, Group: c.Group, Protein: c.Protein,
				Status: "planned", RecipeID: c.ID, Pinned: true,
			})
			// Ready-made alternatives of this slot: validated exactly like
			// the assignment (sent candidate, dish type, time limit, not
			// dough, not already standing in the week), plus not reserved
			// as an alternative of another slot. Invalid ones drop out
			// silently; the deterministic ranking fills up later.
			var alts []string
			altGroups := map[string]bool{}
			for _, altID := range a.Alternatives {
				if len(alts) >= PlanSwapOptionsCount {
					break
				}
				ac, ok := byID[altID]
				if !ok || !sent[altID] || altID == c.ID || altGroups[ac.Group] {
					dropped["alt"]++
					continue
				}
				if suggest.IsDoughComponent(ac.Title) || !suggest.FitsMeal(ac, sl.Meal) {
					dropped["alt"]++
					continue
				}
				if sl.Meal == MealBreakfast && ac.TotalMin == nil && !ac.Favorite && ac.Known <= 0 {
					dropped["alt"]++
					continue
				}
				if ac.TotalMin != nil && *ac.TotalMin > sl.Limit {
					dropped["alt"]++
					continue
				}
				if !ac.Favorite {
					if ac.Group == c.Group || usedGroups[ac.Group] || altReserved[ac.Group] {
						dropped["alt"]++
						continue
					}
					cat := agentMealCategory(sl.Meal)
					famOver := false
					for _, fk := range suggest.FamilyKeys(ac) {
						if families[cat][fk] >= 2 {
							famOver = true
							break
						}
					}
					if famOver {
						dropped["alt"]++
						continue
					}
					if (sl.Meal == MealLunch || sl.Meal == MealDinner) && suggest.IsFloury(ac) && floury >= 3 {
						dropped["alt"]++
						continue
					}
				}
				altGroups[ac.Group] = true
				altReserved[ac.Group] = true
				alts = append(alts, altID)
			}
			if len(alts) > 0 {
				agentAlts[swapKey{day: a.Day, slot: a.Slot}] = alts
			}
		}
		// Next round when slots remain (need_more or not): the loop takes the
		// next batch, or stops when the pools are exhausted.
		_ = reply.Reason
	}
	if len(dropped) > 0 {
		slog.Info("food agent planner: assignments dropped", slog.Any("reasons", dropped))
	}
	return pinned, agentAlts, used, rounds
}

// Note: agent errors carry only a status/kind by construction (agent
// package), never a response body or prompt text.

type agentPromptSlot struct {
	Day   string `json:"day"`
	Slot  string `json:"slot"`
	Limit int    `json:"limit"`
}

// agentInstructionsLine tells the model how to weigh the household's own
// wishes, which travel in the payload.
func agentInstructionsLine(instructions string) string {
	if instructions == "" {
		return ""
	}
	return "\nThe field household_instructions holds the family's own wishes for the menu. Follow them when choosing among candidates; they override the variety preferences above, but never the slot limits, dish types, the candidate list or the answer format."
}

// agentBalanceLine is the one system-prompt line describing the per-run
// balance preset; empty for the space default run.
func agentBalanceLine(balance string) string {
	switch balance {
	case suggest.BalanceFiber:
		return "\nBalance preset: emphasise fiber per portion."
	case suggest.BalanceProtein:
		return "\nBalance preset: emphasise protein per portion (more grams preferred)."
	case suggest.BalanceLight:
		return "\nBalance preset: prefer lower-kilocalorie dishes; avoid calorie-heavy ones."
	}
	return ""
}

func agentPromptPayload(slots []agentSlot, batch []suggest.Candidate, families map[string]map[string]int, floury, soups int, balance, instructions string) map[string]any {
	ps := make([]agentPromptSlot, 0, len(slots))
	for _, sl := range slots {
		ps = append(ps, agentPromptSlot{Day: formatPlanDay(sl.Day), Slot: sl.Meal, Limit: sl.Limit})
	}
	pc := make([]agentCandidate, 0, len(batch))
	for _, c := range batch {
		family := ""
		if n := len(c.Rubrics); n > 0 {
			family = c.Rubrics[n-1]
		}
		item := agentCandidate{
			ID: c.ID, Title: c.Title, Type: c.DishType, Protein: c.Protein,
			Cuisine: c.Cuisine, Minutes: c.TotalMin, Rating: c.RatingBayes,
			Family: family, Floury: suggest.IsFloury(c),
		}
		if instructions != "" {
			item.Fiber, item.ProteinG, item.Kcal = c.Fiber, c.ProteinG, c.Kcal
		}
		pc = append(pc, item)
	}
	fam := map[string][]string{}
	for cat, counts := range families {
		for k, n := range counts {
			if n > 0 {
				fam[cat] = append(fam[cat], fmt.Sprintf("%s×%d", k, n))
			}
		}
	}
	payload := map[string]any{
		"slots":      ps,
		"candidates": pc,
		"constraints": map[string]any{
			"floury_lunch_dinner": floury,
			"lunch_soups":         soups,
			"used_families":       fam,
		},
	}
	if balance != "" {
		payload["balance"] = balance
	}
	if instructions != "" {
		payload["household_instructions"] = instructions
	}
	return payload
}

package importer

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/importer/llm"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// Dictionary resolver (F2-10, DESIGN §3 "Разбор ингредиентов"): the most
// frequent unresolved ingredient names go to the LLM (FOOD_ENRICH_MODEL),
// which maps each either to an approved ingredient (a synonym to remember)
// or to a new draft ingredient. The answer is validated in memory before
// anything is written: a schema violation, an unknown ingredient or a bad
// code discards the whole answer. The final rows go in one transaction and
// nothing stored is ever fixed up afterwards: the next `food import run`
// picks the new synonyms up.

// MaxResolveNames caps the unmatched names sent to the model per day. The
// daily job and the on-demand command share the budget, which
// food_resolve_runs persists.
const MaxResolveNames = 200

// ResolveLockKey is the advisory lock key of one resolve pass within the
// caller's lock class (food.LockClassFood): the daily job and the command
// never overlap, on any replica.
const ResolveLockKey int32 = 5

// ResolveClient is the chat endpoint the resolver asks. *agent.Chat
// implements it; tests inject a fake.
type ResolveClient interface {
	Complete(ctx context.Context, r agent.ChatRequest) (agent.ChatResponse, error)
	Configured() bool
}

// Resolver runs dictionary resolve passes over a store.
type Resolver struct {
	Store *store.Store
	Log   *slog.Logger
	// LockClass is the advisory lock class (food.LockClassFood).
	LockClass int32
	// Now pins the calendar day; nil reads the wall clock.
	Now func() time.Time
}

// ResolveReport is the outcome of one resolve pass.
type ResolveReport struct {
	// Sent is how many unmatched names went to the model.
	Sent int
	// Mapped counts the names remembered as synonyms of approved
	// ingredients.
	Mapped int
	// Drafts counts the new draft ingredients.
	Drafts int
	// BudgetLeft is the names the day may still send after this pass.
	BudgetLeft int
	// Budgeted reports whether the pass found no names left in the daily
	// budget: the model was not asked.
	Budgeted bool
}

func (r *Resolver) now() time.Time {
	if r.Now != nil {
		return r.Now()
	}
	return time.Now()
}

func (r *Resolver) logger() *slog.Logger {
	if r.Log != nil {
		return r.Log
	}
	return slog.Default()
}

// Resolve sends up to limit of the most frequent unresolved names to the
// model and stores the validated outcome. limit is capped at
// MaxResolveNames; the daily budget shared with other passes applies on top.
func (r *Resolver) Resolve(ctx context.Context, client ResolveClient, limit int) (*ResolveReport, error) {
	if limit < 1 {
		return nil, fmt.Errorf("food resolve: limit must be positive, got %d", limit)
	}
	if limit > MaxResolveNames {
		limit = MaxResolveNames
	}
	if client == nil || !client.Configured() {
		return nil, fmt.Errorf("food resolve: the LLM endpoint is not configured (FOOD_AGENT_BASE_URL and FOOD_ENRICH_MODEL)")
	}
	release, ok, err := r.Store.TryAdvisoryLock(ctx, r.LockClass, ResolveLockKey)
	if err != nil {
		return nil, fmt.Errorf("food resolve: take lock: %w", err)
	}
	if !ok {
		return nil, fmt.Errorf("food resolve: another pass is already running")
	}
	defer release()

	q := r.Store.Queries()
	day := pgtype.Date{Time: r.now().UTC().Truncate(24 * time.Hour), Valid: true}
	used, err := q.FoodResolveDayNames(ctx, day)
	if err != nil {
		return nil, fmt.Errorf("food resolve: read the daily budget: %w", err)
	}
	left := int64(MaxResolveNames) - used
	if left <= 0 {
		return &ResolveReport{Budgeted: true}, nil
	}
	if int64(limit) > left {
		limit = int(left)
	}
	top, err := q.FoodTopUnmatched(ctx, int32(limit))
	if err != nil {
		return nil, fmt.Errorf("food resolve: read unmatched names: %w", err)
	}
	if len(top) == 0 {
		return &ResolveReport{BudgetLeft: int(left)}, nil
	}

	dict, err := q.FoodIngredientDictionary(ctx)
	if err != nil {
		return nil, fmt.Errorf("food resolve: read the dictionary: %w", err)
	}
	all, err := q.FoodAllIngredientNames(ctx)
	if err != nil {
		return nil, fmt.Errorf("food resolve: read ingredient names: %w", err)
	}
	aisles, err := q.FoodAisleCodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("food resolve: read aisle codes: %w", err)
	}
	scope := resolveScope(top, dict, all, aisles)
	req := llm.Request(resolveNames(top), resolveIngredients(dict))
	resp, err := client.Complete(ctx, req)
	if err != nil {
		return nil, fmt.Errorf("food resolve: model call: %w", err)
	}
	answer, err := llm.Parse(resp.Content)
	if err != nil {
		return nil, err
	}
	plan, err := llm.Validate(answer, scope)
	if err != nil {
		return nil, err
	}
	if err := r.write(ctx, day, top, plan); err != nil {
		return nil, err
	}
	rep := &ResolveReport{Sent: len(top), Mapped: len(plan.Mappings), Drafts: len(plan.Drafts), BudgetLeft: int(left) - len(top)}
	// The texts stay out of the log: only the counts travel there.
	r.logger().InfoContext(ctx, "food resolve pass",
		slog.Int("sent", rep.Sent), slog.Int("mapped", rep.Mapped), slog.Int("drafts", rep.Drafts))
	return rep, nil
}

// resolveScope builds the validation scope from the rows read before the
// model call.
func resolveScope(top []db.FoodTopUnmatchedRow, dict []db.FoodIngredientDictionaryRow, all []db.FoodAllIngredientNamesRow, aisles []string) llm.Scope {
	sent := make(map[string]bool, len(top))
	for _, t := range top {
		sent[t.RawNorm] = true
	}
	approved := make(map[string]bool, len(dict))
	for _, in := range dict {
		approved[uuid.UUID(in.ID.Bytes).String()] = true
	}
	taken := make(map[string]bool, len(all)*2)
	for _, in := range all {
		taken[NormalizeName(in.Name)] = true
		for _, s := range in.Synonyms {
			if n := NormalizeName(s); n != "" {
				taken[n] = true
			}
		}
	}
	aisleSet := make(map[string]bool, len(aisles))
	for _, a := range aisles {
		aisleSet[a] = true
	}
	return llm.Scope{Sent: sent, Approved: approved, Taken: taken, Aisles: aisleSet}
}

// resolveNames renders the prompt input for the unmatched rows.
func resolveNames(top []db.FoodTopUnmatchedRow) []llm.Name {
	out := make([]llm.Name, len(top))
	for i, t := range top {
		out[i] = llm.Name{RawNorm: t.RawNorm, Example: t.ExampleRaw, Seen: int64(t.SeenCount)}
	}
	return out
}

// resolveIngredients renders the prompt dictionary from the approved rows.
func resolveIngredients(dict []db.FoodIngredientDictionaryRow) []llm.Ingredient {
	out := make([]llm.Ingredient, len(dict))
	for i, in := range dict {
		out[i] = llm.Ingredient{ID: uuid.UUID(in.ID.Bytes).String(), Name: in.Name, Synonyms: in.Synonyms}
	}
	return out
}

// write stores the validated plan in one transaction: the draft rows, the
// resolved marks pointing at the approved or the fresh draft ingredients,
// and the daily budget row. The recipes themselves are untouched: the next
// `food import run` rewrites the lines the new synonyms match.
func (r *Resolver) write(ctx context.Context, day pgtype.Date, top []db.FoodTopUnmatchedRow, plan llm.Plan) error {
	return r.Store.InTx(ctx, func(q *db.Queries) error {
		rawNorms := make([]string, 0, len(plan.Mappings)+len(plan.Drafts))
		ids := make([]pgtype.UUID, 0, len(plan.Mappings)+len(plan.Drafts))
		for _, m := range plan.Mappings {
			id, err := uuid.Parse(m.IngredientID)
			if err != nil {
				return fmt.Errorf("food resolve: mapping id: %w", err)
			}
			rawNorms = append(rawNorms, m.Name)
			ids = append(ids, pgtype.UUID{Bytes: [16]byte(id), Valid: true})
		}
		for _, d := range plan.Drafts {
			id, err := q.FoodInsertDraftIngredient(ctx, db.FoodInsertDraftIngredientParams{
				Name: d.Name, Synonyms: nonNilStrings(d.Synonyms), Aisle: d.Aisle, ProteinKind: d.ProteinKind,
				Staple: d.Staple, Spicy: d.Spicy, Allergens: nonNilStrings(d.Allergens),
				PieceGrams: d.PieceGrams, MlGrams: d.MlGrams, DefaultShelfDays: d.DefaultShelfDays,
			})
			if err != nil {
				return fmt.Errorf("food resolve: insert draft: %w", err)
			}
			rawNorms = append(rawNorms, d.For)
			ids = append(ids, id)
		}
		if err := q.FoodResolveUnmatched(ctx, db.FoodResolveUnmatchedParams{RawNorms: rawNorms, Ids: ids}); err != nil {
			return fmt.Errorf("food resolve: mark resolved: %w", err)
		}
		if err := q.FoodAddResolveNames(ctx, db.FoodAddResolveNamesParams{Day: day, Names: int32(len(top))}); err != nil {
			return fmt.Errorf("food resolve: count the day: %w", err)
		}
		return nil
	})
}

// nonNilStrings renders an empty list as an empty array, never NULL.
func nonNilStrings(in []string) []string {
	if in == nil {
		return []string{}
	}
	return in
}

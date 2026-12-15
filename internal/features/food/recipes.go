package food

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// NotifyRecipes is the notifier kind sent when a recipe of the space changes
// (created, updated or deleted). The F7-1 "method → event" table lists it
// once that story records the method calls.
const NotifyRecipes = "recipes"

// ErrCatalogueRecipe refuses a write to a catalogue recipe: the catalogue is
// read-only, only recipes of the space change. The HTTP layer answers 403.
var ErrCatalogueRecipe = errors.New("food: catalogue recipe is read-only")

// Bounds of a hand-written recipe (U-2-9, F3-2). The servings cap matches the
// space servings cap (prefs.go); the time cap matches the search filter.
const (
	maxOwnTitleRunes       = 200
	maxOwnDescriptionRunes = 5000
	maxOwnIngredients      = 100
	maxOwnIngredientRunes  = 500
	maxOwnSteps            = 100
	maxOwnStepRunes        = 5000
	maxOwnEquipment        = 20
	maxOwnServings         = 100
	maxOwnTotalMin         = 1440
)

// OwnRecipeInput is a new hand-written recipe of the space. Ingredients and
// steps are plain text lines; Equipment, when HasEquipment reports it was
// sent, replaces the equipment the features stage detects (an empty list
// means "none").
type OwnRecipeInput struct {
	Title        string
	Description  string
	Servings     *int
	TotalMin     *int
	Ingredients  []string
	Steps        []string
	Equipment    []string
	HasEquipment bool
}

// OwnRecipePatch changes a hand-written recipe; only the non-nil fields
// change. Equipment, when non-nil, replaces the whole set.
type OwnRecipePatch struct {
	Title       *string
	Description *string
	Servings    *int
	TotalMin    *int
	Ingredients *[]string
	Steps       *[]string
	Equipment   *[]string
}

// cleanLines trims every line, drops the empty ones and reports the rest.
func cleanLines(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// isOwnAmount reports whether the text reads as an ingredient amount: a
// quantity with a known unit or «по вкусу». Anything else (including an empty
// string) is a name, not an amount.
func isOwnAmount(s string) bool {
	switch units.Parse(s).Kind {
	case units.KindQty, units.KindToTaste:
		return true
	}
	return false
}

// splitOwnLine cuts a hand-written ingredient line into the stored catalogue
// form (name + AmountSeparator + amount) the pipeline stages were built for.
// A line that already carries the separator is kept as written; otherwise the
// amount is searched at the end of the line first («свекла 300 г», «соль по
// вкусу») and at its start («2 зубчика чеснока»). A line without a readable
// amount stays a bare name.
func splitOwnLine(line string) (name, amount string) {
	if name, amount := importer.SplitLine(line); amount != "" {
		return name, amount
	}
	words := strings.Fields(line)
	for i := 1; i < len(words); i++ {
		if name, amount := strings.Join(words[:i], " "), strings.Join(words[i:], " "); isOwnAmount(amount) {
			return name, amount
		}
	}
	for i := len(words) - 1; i >= 1; i-- {
		name, amount := strings.Join(words[i:], " "), strings.Join(words[:i], " ")
		if !isOwnAmount(amount) {
			continue
		}
		// A bare unit is not a name («100 г» names nothing).
		if _, ok := units.LookupUnit(name); ok {
			continue
		}
		return name, amount
	}
	return line, ""
}

// joinOwnLine renders the stored raw line: the amount after the separator,
// or the bare name when there is none.
func joinOwnLine(name, amount string) string {
	if amount == "" {
		return name
	}
	return name + importer.AmountSeparator + amount
}

// normalizeOwnLines converts hand-written lines to the stored catalogue form.
func normalizeOwnLines(lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		name, amount := splitOwnLine(l)
		out[i] = joinOwnLine(name, amount)
	}
	return out
}

func checkOwnTitle(title string) (string, error) {
	title = strings.TrimSpace(title)
	if title == "" {
		return "", invalid("Название рецепта не должно быть пустым.")
	}
	if n := len([]rune(title)); n > maxOwnTitleRunes {
		return "", invalid("Название рецепта — до %d символов (сейчас %d).", maxOwnTitleRunes, n)
	}
	return title, nil
}

func checkOwnDescription(description string) (string, error) {
	description = strings.TrimSpace(description)
	if n := len([]rune(description)); n > maxOwnDescriptionRunes {
		return "", invalid("Описание рецепта — до %d символов (сейчас %d).", maxOwnDescriptionRunes, n)
	}
	return description, nil
}

func checkOwnServings(servings *int, fallback int) (int, error) {
	if servings == nil {
		return fallback, nil
	}
	if *servings < 1 || *servings > maxOwnServings {
		return 0, invalid("Порций должно быть от 1 до %d.", maxOwnServings)
	}
	return *servings, nil
}

func checkOwnTotalMin(totalMin *int) (*int32, error) {
	if totalMin == nil {
		return nil, nil
	}
	if *totalMin < 1 || *totalMin > maxOwnTotalMin {
		return nil, invalid("Время готовки — от 1 до %d минут.", maxOwnTotalMin)
	}
	v := int32(*totalMin)
	return &v, nil
}

func checkOwnLines(lines []string, min, max, maxRunes int, what string) ([]string, error) {
	lines = cleanLines(lines)
	if len(lines) < min || len(lines) > max {
		return nil, invalid("В рецепте должно быть строк %s от %d до %d.", what, min, max)
	}
	for _, l := range lines {
		if n := len([]rune(l)); n > maxRunes {
			return nil, invalid("Строка %s — до %d символов.", what, maxRunes)
		}
	}
	return lines, nil
}

// checkOwnEquipment dedupes the codes and rejects the unknown ones.
func (s *Service) checkOwnEquipment(ctx context.Context, equipment []string) ([]string, error) {
	if len(equipment) > maxOwnEquipment {
		return nil, invalid("Посуды — до %d.", maxOwnEquipment)
	}
	known, err := s.st.Queries().ListFoodEquipmentCodes(ctx)
	if err != nil {
		return nil, fmt.Errorf("list equipment: %w", err)
	}
	knownSet := map[string]bool{}
	for _, code := range known {
		knownSet[code] = true
	}
	seen := map[string]bool{}
	out := make([]string, 0, len(equipment))
	for _, code := range equipment {
		code = strings.TrimSpace(code)
		if code == "" || seen[code] {
			continue
		}
		if !knownSet[code] {
			return nil, invalid("Неизвестная посуда «%s».", code)
		}
		seen[code] = true
		out = append(out, code)
	}
	slices.Sort(out)
	return out, nil
}

// ownContentHash fingerprints the hand-written record the way the importer
// fingerprints a source record: an edit that changes nothing sent keeps the
// hash (the stages rerun on an edit regardless of the hash).
func ownContentHash(title, description string, servings int, totalMin *int32, ingredients, steps, equipment []string) string {
	body, err := json.Marshal(struct {
		Title       string   `json:"title"`
		Description string   `json:"description"`
		Servings    int      `json:"servings"`
		TotalMin    *int32   `json:"total_min"`
		Ingredients []string `json:"ingredients"`
		Steps       []string `json:"steps"`
		Equipment   []string `json:"equipment,omitempty"`
	}{title, description, servings, totalMin, ingredients, steps, equipment})
	if err != nil {
		return ""
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:])
}

// ownRecipeRow loads a recipe for a space write: a missing or foreign id is
// ErrNotFound, a catalogue recipe (no space) is ErrCatalogueRecipe.
func ownRecipeRow(ctx context.Context, q *db.Queries, wid, rid pgtype.UUID) (db.FoodRecipe, error) {
	row, err := q.GetFoodRecipeForWrite(ctx, rid)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.FoodRecipe{}, workspace.ErrNotFound
	}
	if err != nil {
		return db.FoodRecipe{}, fmt.Errorf("read recipe: %w", err)
	}
	if !row.WorkspaceID.Valid {
		return db.FoodRecipe{}, ErrCatalogueRecipe
	}
	if row.WorkspaceID != wid {
		return db.FoodRecipe{}, workspace.ErrNotFound
	}
	return row, nil
}

// writeOwnLines replaces the ingredient lines and steps of a recipe inside
// the write transaction, storing the match the in-memory normalization
// computed.
func writeOwnLines(ctx context.Context, q *db.Queries, rid pgtype.UUID, norm *importer.Normalized, steps []string) error {
	if err := q.FoodDeleteRecipeIngredients(ctx, []pgtype.UUID{rid}); err != nil {
		return fmt.Errorf("clear ingredients: %w", err)
	}
	if len(norm.Lines) > 0 {
		rows := make([]db.FoodCopyFullLinesParams, len(norm.Lines))
		for i, l := range norm.Lines {
			var ing pgtype.UUID
			if l.Known {
				ing = l.Line.Ingredient
			}
			var unit *string
			if l.Line.Unit != "" {
				unit = &l.Line.Unit
			}
			rows[i] = db.FoodCopyFullLinesParams{
				RecipeID: rid, Pos: l.Pos, Raw: l.Raw, IngredientID: ing,
				Qty: l.Line.Qty, QtyMax: l.Line.QtyMax, Unit: unit,
				Grams: l.Line.Grams, Optional: l.Line.Optional, IsMain: l.IsMain,
			}
		}
		if _, err := q.FoodCopyFullLines(ctx, rows); err != nil {
			return fmt.Errorf("write ingredients: %w", err)
		}
	}
	if err := q.FoodDeleteRecipeSteps(ctx, []pgtype.UUID{rid}); err != nil {
		return fmt.Errorf("clear steps: %w", err)
	}
	if len(steps) > 0 {
		rows := make([]db.FoodCopyRecipeStepsParams, len(steps))
		for i, text := range steps {
			rows[i] = db.FoodCopyRecipeStepsParams{RecipeID: rid, Pos: int32(i), Text: text}
		}
		if _, err := q.FoodCopyRecipeSteps(ctx, rows); err != nil {
			return fmt.Errorf("write steps: %w", err)
		}
	}
	return nil
}

// writeOwnEquipment replaces the equipment set of a recipe inside the write
// transaction.
func writeOwnEquipment(ctx context.Context, q *db.Queries, rid pgtype.UUID, equipment []string) error {
	if err := q.DeleteFoodOwnRecipeEquipment(ctx, rid); err != nil {
		return fmt.Errorf("clear equipment: %w", err)
	}
	if len(equipment) > 0 {
		rows := make([]db.CopyFoodOwnRecipeEquipmentParams, len(equipment))
		for i, code := range equipment {
			rows[i] = db.CopyFoodOwnRecipeEquipmentParams{RecipeID: rid, EquipmentCode: code}
		}
		if _, err := q.CopyFoodOwnRecipeEquipment(ctx, rows); err != nil {
			return fmt.Errorf("write equipment: %w", err)
		}
	}
	return nil
}

// normalizeOwn stores the result of the in-memory normalization of a space
// recipe: the matched lines (when lines is true), the equipment set and the
// computed columns. The stored row is final at write time; rating and
// duplicates are catalogue-only, so a space recipe keeps rating_bayes 0 and
// never joins a duplicate group. Unknown ingredient names are added to the
// unmatched counts.
func normalizeOwn(ctx context.Context, q *db.Queries, rid pgtype.UUID, n *importer.Normalized, steps []string, lines bool) error {
	if lines {
		if err := writeOwnLines(ctx, q, rid, n, steps); err != nil {
			return err
		}
	}
	if err := writeOwnEquipment(ctx, q, rid, n.Equipment); err != nil {
		return err
	}
	if err := normalizeOwnComputed(ctx, q, rid, n); err != nil {
		return err
	}
	return addOwnUnmatched(ctx, q, n)
}

// normalizeOwnComputed writes the computed columns of a space recipe.
func normalizeOwnComputed(ctx context.Context, q *db.Queries, rid pgtype.UUID, norm *importer.Normalized) error {
	cuisine := norm.Cuisine
	return q.FoodUpdateOwnComputed(ctx, db.FoodUpdateOwnComputedParams{
		DishType: norm.DishType, Cuisine: &cuisine, ProteinKind: norm.Protein,
		Kcal: norm.Kcal, Protein: norm.ProteinG, Fat: norm.Fat, Carbs: norm.Carbs,
		Fiber: norm.Fiber, FiberPartial: norm.FiberPartial,
		Labels: norm.Labels, NutritionComputed: norm.NutritionComputed,
		Allergens: norm.Allergens, AllMatched: norm.AllMatched, ID: rid,
	})
}

// addOwnUnmatched adds the unknown ingredient names of a space recipe to the
// unmatched counts, as the ingredient stage did.
func addOwnUnmatched(ctx context.Context, q *db.Queries, n *importer.Normalized) error {
	counts, example := importer.UnmatchedTotals([]*importer.Normalized{n})
	if len(counts) == 0 {
		return nil
	}
	body, err := importer.MarshalUnmatched(counts, example)
	if err != nil {
		return err
	}
	return q.FoodAddUnmatched(ctx, body)
}

// loadNormalizer reads the reference data for the in-memory normalization.
func loadNormalizer(ctx context.Context, q *db.Queries) (*importer.Normalizer, error) {
	return importer.LoadNormalizer(ctx, q)
}

// CreateOwnRecipe adds a hand-written recipe to the space and returns its
// card. The ingredient lines are recognised like the catalogue: the same
// in-memory normalization computes the stored values before anything is
// written.
func (s *Service) CreateOwnRecipe(ctx context.Context, userID, workspaceID string, in OwnRecipeInput) (RecipeCard, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return RecipeCard{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return RecipeCard{}, workspace.ErrNotFound
	}
	title, err := checkOwnTitle(in.Title)
	if err != nil {
		return RecipeCard{}, err
	}
	description, err := checkOwnDescription(in.Description)
	if err != nil {
		return RecipeCard{}, err
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return RecipeCard{}, err
	}
	servings, err := checkOwnServings(in.Servings, prefs.Servings)
	if err != nil {
		return RecipeCard{}, err
	}
	totalMin, err := checkOwnTotalMin(in.TotalMin)
	if err != nil {
		return RecipeCard{}, err
	}
	ingredients, err := checkOwnLines(in.Ingredients, 1, maxOwnIngredients, maxOwnIngredientRunes, "ингредиентов")
	if err != nil {
		return RecipeCard{}, err
	}
	steps, err := checkOwnLines(in.Steps, 0, maxOwnSteps, maxOwnStepRunes, "шагов")
	if err != nil {
		return RecipeCard{}, err
	}
	var equipment []string
	if in.HasEquipment {
		equipment, err = s.checkOwnEquipment(ctx, in.Equipment)
		if err != nil {
			return RecipeCard{}, err
		}
	}
	stored := normalizeOwnLines(ingredients)

	hash := ownContentHash(title, description, servings, totalMin, stored, steps, equipment)
	sourceID := uuid.NewString()
	servings32 := int32(servings)
	var rid pgtype.UUID
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		row, err := q.CreateFoodOwnRecipe(ctx, db.CreateFoodOwnRecipeParams{
			WorkspaceID: wid, SourceID: sourceID, Title: title, Description: description,
			Servings: &servings32, TotalMin: totalMin, ContentHash: &hash,
		})
		if err != nil {
			return fmt.Errorf("create recipe: %w", err)
		}
		rid = row.ID
		norm, err := loadNormalizer(ctx, q)
		if err != nil {
			return err
		}
		if err := normalizeOwn(ctx, q, rid, norm.NormalizeOwn(title, servings32, totalMin, stored, steps, equipment, in.HasEquipment), steps, true); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return RecipeCard{}, err
	}
	s.notify(ctx, workspaceID, NotifyRecipes)
	return s.RecipeCard(ctx, userID, workspaceID, workspace.FormatID(rid), nil)
}

// UpdateOwnRecipe changes a hand-written recipe of the space; any member may
// change it. A catalogue id is ErrCatalogueRecipe (HTTP 403).
func (s *Service) UpdateOwnRecipe(ctx context.Context, userID, workspaceID, recipeID string, in OwnRecipePatch) (RecipeCard, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return RecipeCard{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return RecipeCard{}, workspace.ErrNotFound
	}
	rid, err := workspace.ParseID(recipeID)
	if err != nil {
		return RecipeCard{}, workspace.ErrNotFound
	}
	if in.Title == nil && in.Description == nil && in.Servings == nil && in.TotalMin == nil &&
		in.Ingredients == nil && in.Steps == nil && in.Equipment == nil {
		return RecipeCard{}, invalid("Нечего менять: ни одно поле не прислано.")
	}
	row, err := s.st.Queries().GetFoodRecipeForWrite(ctx, rid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return RecipeCard{}, workspace.ErrNotFound
		}
		return RecipeCard{}, fmt.Errorf("read recipe: %w", err)
	}
	if !row.WorkspaceID.Valid {
		return RecipeCard{}, ErrCatalogueRecipe
	}
	if row.WorkspaceID != wid {
		return RecipeCard{}, workspace.ErrNotFound
	}

	title := row.Title
	if in.Title != nil {
		if title, err = checkOwnTitle(*in.Title); err != nil {
			return RecipeCard{}, err
		}
	}
	description := row.Description
	if in.Description != nil {
		if description, err = checkOwnDescription(*in.Description); err != nil {
			return RecipeCard{}, err
		}
	}
	servings := 0
	if row.Servings != nil {
		servings = int(*row.Servings)
	}
	if servings <= 0 {
		prefs, err := s.Prefs(ctx, userID, workspaceID)
		if err != nil {
			return RecipeCard{}, err
		}
		servings = prefs.Servings
	}
	if in.Servings != nil {
		if servings, err = checkOwnServings(in.Servings, servings); err != nil {
			return RecipeCard{}, err
		}
	}
	var totalMin *int32
	if row.TotalMin != nil {
		totalMin = row.TotalMin
	}
	if in.TotalMin != nil {
		if totalMin, err = checkOwnTotalMin(in.TotalMin); err != nil {
			return RecipeCard{}, err
		}
	}
	changedScalars := in.Title != nil || in.Description != nil || in.Servings != nil || in.TotalMin != nil

	var ingredients []string
	if in.Ingredients != nil {
		if ingredients, err = checkOwnLines(*in.Ingredients, 1, maxOwnIngredients, maxOwnIngredientRunes, "ингредиентов"); err != nil {
			return RecipeCard{}, err
		}
		ingredients = normalizeOwnLines(ingredients)
	}
	var steps []string
	if in.Steps != nil {
		if steps, err = checkOwnLines(*in.Steps, 0, maxOwnSteps, maxOwnStepRunes, "шагов"); err != nil {
			return RecipeCard{}, err
		}
	}
	var equipment []string
	if in.Equipment != nil {
		if equipment, err = s.checkOwnEquipment(ctx, *in.Equipment); err != nil {
			return RecipeCard{}, err
		}
	} else if in.Ingredients != nil || in.Steps != nil {
		// The features stage rewrites the equipment from the new text; keep
		// the set the recipe already had instead, unless the request says.
		equipment, err = s.st.Queries().ListFoodOwnRecipeEquipment(ctx, rid)
		if err != nil {
			return RecipeCard{}, fmt.Errorf("read equipment: %w", err)
		}
	}

	servings32 := int32(servings)
	// The hash covers the request: the kept lines and equipment are unknown
	// here, so an edit that changes nothing sent keeps the hash.
	hash := ownContentHash(title, description, servings, totalMin, ingredients, steps, equipment)
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		if _, err := ownRecipeRow(ctx, q, wid, rid); err != nil {
			return err
		}
		if err := q.UpdateFoodOwnRecipe(ctx, db.UpdateFoodOwnRecipeParams{
			ID: rid, Title: title, Description: description,
			Servings: &servings32, TotalMin: totalMin, ContentHash: &hash, WorkspaceID: wid,
		}); err != nil {
			return fmt.Errorf("update recipe: %w", err)
		}
		// The edit resets the markup stamp (the steps may have changed):
		// drop the stale badges next to it.
		if err := clearStepMarkup(ctx, q, rid); err != nil {
			return err
		}
		if changedScalars || in.Ingredients != nil || in.Steps != nil || in.Equipment != nil {
			lines := ingredients
			if in.Ingredients == nil {
				kept, err := q.FoodRecipeCardLines(ctx, rid)
				if err != nil {
					return fmt.Errorf("read ingredients: %w", err)
				}
				lines = make([]string, len(kept))
				for i, l := range kept {
					lines[i] = l.Raw
				}
			}
			texts := steps
			if in.Steps == nil {
				kept, err := q.FoodRecipeCardSteps(ctx, rid)
				if err != nil {
					return fmt.Errorf("read steps: %w", err)
				}
				texts = make([]string, len(kept))
				for i, st := range kept {
					texts[i] = st.Text
				}
			}
			// Without an explicit equipment the stored set wins over the
			// detected one when the text changed (as the stages did), and
			// the detected one wins when only scalars changed.
			equip, useEquip := equipment, in.Equipment != nil
			if in.Equipment == nil && (in.Ingredients != nil || in.Steps != nil) {
				useEquip = true
			}
			norm, err := loadNormalizer(ctx, q)
			if err != nil {
				return err
			}
			n := norm.NormalizeOwn(title, servings32, totalMin, lines, texts, equip, useEquip)
			if err := normalizeOwn(ctx, q, rid, n, texts, in.Ingredients != nil || in.Steps != nil); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return RecipeCard{}, err
	}
	// Saving the review form of an imported recipe finishes its import: the
	// recipe becomes a normal own recipe and the import label goes away.
	if err := s.st.Queries().DoneFoodRecipeImportByRecipe(ctx, rid); err != nil {
		slogWarnImportDone(ctx, err)
	}
	s.notify(ctx, workspaceID, NotifyRecipes)
	return s.RecipeCard(ctx, userID, workspaceID, recipeID, nil)
}

// DeleteOwnRecipe deletes a hand-written recipe of the space; any member may
// delete it. The plan entries keep the dish under its title. A catalogue id
// is ErrCatalogueRecipe (HTTP 403), a missing or foreign one is ErrNotFound.
func (s *Service) DeleteOwnRecipe(ctx context.Context, userID, workspaceID, recipeID string) error {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return workspace.ErrNotFound
	}
	rid, err := workspace.ParseID(recipeID)
	if err != nil {
		return workspace.ErrNotFound
	}
	row, err := s.st.Queries().GetFoodRecipeForWrite(ctx, rid)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return workspace.ErrNotFound
		}
		return fmt.Errorf("read recipe: %w", err)
	}
	if !row.WorkspaceID.Valid {
		return ErrCatalogueRecipe
	}
	if row.WorkspaceID != wid {
		return workspace.ErrNotFound
	}
	n, err := s.st.Queries().DeleteFoodOwnRecipe(ctx, db.DeleteFoodOwnRecipeParams{ID: rid, WorkspaceID: wid})
	if err != nil {
		return fmt.Errorf("delete recipe: %w", err)
	}
	if n == 0 {
		return workspace.ErrNotFound
	}
	s.notify(ctx, workspaceID, NotifyRecipes)
	return nil
}

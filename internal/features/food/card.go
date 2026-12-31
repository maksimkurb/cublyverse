package food

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/importer"
	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Card servings bounds (U-2-5: portions 1–12 in the UI; the API allows up to
// 24 so leftovers math never clips).
const (
	minCardServings = 1
	maxCardServings = 24
)

// RecipeCardIngredient is one scaled ingredient line of the card.
type RecipeCardIngredient struct {
	Pos            int
	GroupName      *string
	IngredientID   *string
	IngredientName *string
	Raw            string
	Qty            *float64
	QtyMax         *float64
	Unit           *string
	Grams          *float64
	Optional       bool
	IsMain         bool
	Have           Have
	Display        string
}

// RecipeCardStep is one cooking step of the card. Annotated, Refs and Timers
// are the LLM markup (F2-7); they are empty until the recipe is marked up,
// and the step shows as written meanwhile (FR-COOK-3). The cooking mode
// shows Annotated as plain text, never as HTML.
type RecipeCardStep struct {
	Pos       int
	Text      string
	Annotated *string
	Refs      []StepRef
	Timers    []StepTimer
	ImageURL  *string
}

// RecipeCardVariant is another version of the dish group.
type RecipeCardVariant struct {
	ID          string
	Title       string
	RatingBayes float64
	Views       int64
	RatingCount int
	SourceName  string
}

// UnsafeMember is a member the recipe is unsafe for.
type UnsafeMember struct {
	UserID      string
	DisplayName string
}

// RecipeCard is the full recipe for the chosen servings.
type RecipeCard struct {
	ID               string
	Title            string
	Description      string
	ImageURL         *string
	TotalMin         *int
	Servings         int
	BaseServings     int
	Cuisine          *string
	Course           []string
	DishType         string
	ProteinKind      string
	RatingValue      *float64
	RatingCount      int
	Views            int64
	Likes            *int
	RatingBayes      float64
	Kcal             *float64
	Protein          *float64
	Fat              *float64
	Carbs            *float64
	Fiber            *float64
	FiberPartial     bool
	Labels           []string
	Allergens        []string
	AllMatched       bool
	SourceCode       string
	SourceName       string
	SourceURL        *string
	SourceDisabled   bool
	SourceNote       *string
	Equipment        []string
	MissingEquipment []string
	Ingredients      []RecipeCardIngredient
	Steps            []RecipeCardStep
	// ExtraImageURLs are the stored article photos that belong to no step;
	// the HTTP adapter signs them like step photos (extra_photos).
	ExtraImageURLs []string
	Variants       []RecipeCardVariant
	VariantsCount  int
	Have           int
	HaveTotal      int
	HaveShare      *float64
	UnsafeFor      []UnsafeMember
	Warning        *string
	// MyStars, MyNeverSuggest, MyReason and MyNote are the caller's own
	// feedback; the reason and the note are visible only to them. Feedback
	// lists everybody's visible marks (stars and never-suggest with the
	// authors). Favorite reports the shared favourite mark of the space.
	MyStars        *int
	MyNeverSuggest bool
	MyReason       *string
	MyNote         *string
	Feedback       []MemberFeedback
	Favorite       bool
	// ImportStatus/ImportStep/ImportError: the URL-import label, as on the
	// summary (nil for recipes not imported from a link).
	ImportStatus *string
	ImportStep   *string
	ImportError  *string
}

// wholeDish reports a dish that is made whole, whatever the family size.
func wholeDish(dishType string) bool {
	return dishType == "bake" || dishType == "dessert"
}

// RecipeCard returns the card of a catalogue or space recipe, scaled to
// servings (the space servings when nil). Hidden and unsafe recipes open by
// link with a warning instead of hiding.
func (s *Service) RecipeCard(ctx context.Context, userID, workspaceID, recipeID string, servings *int) (RecipeCard, error) {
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
	q := s.st.Queries()
	row, err := q.FoodRecipeCardByID(ctx, db.FoodRecipeCardByIDParams{ID: rid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return RecipeCard{}, workspace.ErrNotFound
	}
	if err != nil {
		return RecipeCard{}, fmt.Errorf("read recipe: %w", err)
	}
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return RecipeCard{}, err
	}
	want := prefs.Servings
	// A cake is baked whole: without an explicit choice bakes and desserts
	// keep the portions the recipe was written for.
	if wholeDish(row.DishType) {
		want = min(max(servingsOr(row.Servings, want), minCardServings), maxCardServings)
	}
	if servings != nil {
		want = *servings
	}
	if want < minCardServings || want > maxCardServings {
		return RecipeCard{}, invalid("Порций должно быть от %d до %d.", minCardServings, maxCardServings)
	}
	base := servingsOr(row.Servings, prefs.Servings)
	factor := float64(want) / float64(base)

	lines, err := q.FoodRecipeCardLines(ctx, rid)
	if err != nil {
		return RecipeCard{}, fmt.Errorf("read ingredients: %w", err)
	}
	steps, err := q.FoodRecipeCardSteps(ctx, rid)
	if err != nil {
		return RecipeCard{}, fmt.Errorf("read steps: %w", err)
	}
	equipRows, err := q.FoodRecipeCardEquipment(ctx, rid)
	if err != nil {
		return RecipeCard{}, fmt.Errorf("read equipment: %w", err)
	}
	var siblings []db.FoodRecipeCardSiblingsRow
	mainID := rid
	if row.CanonicalID.Valid {
		mainID = row.CanonicalID
	}
	siblings, err = q.FoodRecipeCardSiblings(ctx, db.FoodRecipeCardSiblingsParams{CanonicalID: mainID, ID: rid})
	if err != nil {
		return RecipeCard{}, fmt.Errorf("read variants: %w", err)
	}

	ws, today, err := s.spaceToday(ctx, userID, workspaceID)
	if err != nil {
		return RecipeCard{}, err
	}
	pantry, err := q.ListFoodPantryItems(ctx, ws)
	if err != nil {
		return RecipeCard{}, fmt.Errorf("list pantry: %w", err)
	}
	rowsByIngredient := map[pgtype.UUID][]HaveRow{}
	for _, p := range pantry {
		if !p.IngredientID.Valid {
			continue
		}
		r := HaveRow{Qty: p.Qty, Level: p.Level, ExpiresOn: p.ExpiresOn}
		if p.Unit != nil {
			r.Unit = *p.Unit
		}
		rowsByIngredient[p.IngredientID] = append(rowsByIngredient[p.IngredientID], r)
	}

	ingredients := make([]RecipeCardIngredient, 0, len(lines))
	have, total := 0, 0
	for _, l := range lines {
		scaled := scaleCardLine(l, factor)
		state := HaveNone
		if l.IngredientID.Valid {
			need := HaveNeed{Staple: l.Staple, w: newWeights(l.PieceGrams, l.MlGrams, l.UnitGrams, l.SuggestUnit)}
			if scaled.Qty != nil {
				need.Qty = scaled.Qty
			}
			if scaled.Unit != nil {
				need.Unit = *scaled.Unit
			}
			if scaled.Grams != nil {
				need.Grams = scaled.Grams
			}
			state = HaveState(need, rowsByIngredient[l.IngredientID], today)
		}
		total++
		switch state {
		case HaveYes:
			have++
		}
		ingredients = append(ingredients, scaled.withHave(state))
	}
	var share *float64
	if total > 0 {
		v := float64(have) / float64(total)
		share = &v
	}

	equipment := make([]string, 0, len(equipRows))
	for _, e := range equipRows {
		equipment = append(equipment, e)
	}
	spaceEquip := map[string]bool{}
	for _, code := range prefs.Equipment {
		spaceEquip[code] = true
	}
	var missing []string
	for _, code := range equipment {
		if !spaceEquip[code] {
			missing = append(missing, code)
		}
	}

	unsafeFor, err := s.cardUnsafeFor(ctx, wid, row.Title, row.Allergens, row.AllMatched, lines)
	if err != nil {
		return RecipeCard{}, err
	}
	mine, visible, favorite, err := s.feedbackForCard(ctx, wid, parseUser(userID), row.ID)
	if err != nil {
		return RecipeCard{}, err
	}
	sourceDisabled := !row.SourceEnabled
	var sourceNote *string
	if sourceDisabled {
		note := importer.SourceDisabledText
		sourceNote = &note
	}
	warning := cardWarning(unsafeFor, sourceDisabled)

	variants := make([]RecipeCardVariant, 0, len(siblings)+1)
	for _, v := range siblings {
		variants = append(variants, RecipeCardVariant{
			ID: workspace.FormatID(v.ID), Title: v.Title,
			RatingBayes: v.RatingBayes, Views: v.Views, RatingCount: int(v.RatingCount), SourceName: v.SourceName,
		})
	}
	if row.CanonicalID.Valid {
		main, err := q.FoodRecipeCardByID(ctx, db.FoodRecipeCardByIDParams{ID: mainID, WorkspaceID: wid})
		if err == nil {
			variants = append(variants, RecipeCardVariant{
				ID: workspace.FormatID(main.ID), Title: main.Title,
				RatingBayes: main.RatingBayes, Views: main.Views, RatingCount: int(main.RatingCount), SourceName: main.SourceName,
			})
		} else if !errors.Is(err, pgx.ErrNoRows) {
			return RecipeCard{}, fmt.Errorf("read main version: %w", err)
		}
	}
	slices.SortFunc(variants, func(a, b RecipeCardVariant) int {
		if a.RatingBayes != b.RatingBayes {
			if a.RatingBayes > b.RatingBayes {
				return -1
			}
			return 1
		}
		if a.Views != b.Views {
			if a.Views > b.Views {
				return -1
			}
			return 1
		}
		return strings.Compare(a.ID, b.ID)
	})

	cardSteps := make([]RecipeCardStep, 0, len(steps))
	for _, st := range steps {
		cardSteps = append(cardSteps, RecipeCardStep{
			Pos: int(st.Pos), Text: st.Text, ImageURL: st.ImageUrl,
			Annotated: st.TextAnnotated,
			Refs:      decodeStepRefs(st.Refs),
			Timers:    decodeStepTimers(st.Timers),
		})
	}
	card := RecipeCard{
		ID: workspace.FormatID(row.ID), Title: row.Title, Description: row.Description,
		ImageURL: row.ImageUrl, TotalMin: pgInt(row.TotalMin),
		Servings: want, BaseServings: base,
		Cuisine: row.Cuisine, Course: orEmpty(row.Course),
		DishType: row.DishType, ProteinKind: row.ProteinKind,
		RatingValue: row.RatingValue, RatingCount: int(row.RatingCount), Views: row.Views, Likes: pgInt(row.Likes),
		RatingBayes: row.RatingBayes,
		Kcal:        row.Kcal, Protein: row.Protein, Fat: row.Fat, Carbs: row.Carbs, Fiber: row.Fiber,
		FiberPartial: row.FiberPartial, Labels: orEmpty(row.Labels),
		Allergens: orEmpty(row.Allergens), AllMatched: row.AllMatched,
		SourceCode: row.Source, SourceName: row.SourceName, SourceURL: row.SourceUrl,
		SourceDisabled: sourceDisabled, SourceNote: sourceNote,
		Equipment: orEmpty(equipment), MissingEquipment: orEmpty(missing),
		Ingredients: ingredients, Steps: cardSteps, ExtraImageURLs: orEmpty(row.ExtraImageUrls),
		Variants: variants, VariantsCount: len(variants),
		Have: have, HaveTotal: total, HaveShare: share,
		UnsafeFor: unsafeFor, Warning: warning,
		MyStars: mine.Stars, MyNeverSuggest: mine.NeverSuggest,
		MyReason: mine.Reason, MyNote: mine.Note,
		Feedback: visible, Favorite: favorite,
	}
	card.ImportStatus, card.ImportStep, card.ImportError = s.importStatusForCard(ctx, row.ID)
	return card, nil
}

// scaledCardLine is a line with quantities multiplied by the servings factor.
type scaledCardLine struct {
	line   db.FoodRecipeCardLinesRow
	Qty    *float64
	QtyMax *float64
	Unit   *string
	Grams  *float64
}

// scaleCardLine multiplies the quantities of a line by factor and renders the
// screen text: quantities in the list, brackets with the weight for piece
// units, "по вкусу" for lines without a quantity.
func scaleCardLine(l db.FoodRecipeCardLinesRow, factor float64) scaledCardLine {
	out := scaledCardLine{line: l}
	if l.Qty != nil {
		v := *l.Qty * factor
		out.Qty = &v
	}
	if l.QtyMax != nil {
		v := *l.QtyMax * factor
		out.QtyMax = &v
	}
	if l.Unit != nil {
		u := *l.Unit
		out.Unit = &u
	}
	if l.Grams != nil {
		v := *l.Grams * factor
		out.Grams = &v
	}
	return out
}

func (s scaledCardLine) withHave(state Have) RecipeCardIngredient {
	var ingredientID, ingredientName *string
	if s.line.IngredientID.Valid {
		id := workspace.FormatID(s.line.IngredientID)
		ingredientID = &id
	}
	if s.line.IngredientName != nil {
		name := *s.line.IngredientName
		ingredientName = &name
	}
	var groupName *string
	if s.line.GroupName != nil {
		g := *s.line.GroupName
		groupName = &g
	}
	display := s.display()
	return RecipeCardIngredient{
		Pos: int(s.line.Pos), GroupName: groupName,
		IngredientID: ingredientID, IngredientName: ingredientName, Raw: s.line.Raw,
		Qty: s.Qty, QtyMax: s.QtyMax, Unit: s.Unit, Grams: s.Grams,
		Optional: s.line.Optional, IsMain: s.line.IsMain,
		Have: state, Display: display,
	}
}

// qtylessDisplay is the screen quantity of a line without a quantity: the
// amount tail of the raw line after the « — » separator when the source gave
// one (even unparseable), else «по вкусу» for optional lines, else «—». Never
// the ingredient name itself. Mirrors qtylessDisplay in
// web/src/features/food/catalog.ts.
func qtylessDisplay(raw string, optional bool) string {
	if _, amount := importer.SplitLine(raw); amount != "" {
		return amount
	}
	if optional {
		return "по вкусу"
	}
	return "—"
}

func (s scaledCardLine) display() string {
	if s.Qty == nil && s.QtyMax == nil {
		return qtylessDisplay(s.line.Raw, s.line.Optional)
	}
	unit := ""
	if s.Unit != nil {
		unit = *s.Unit
	}
	if unit != "" && !units.Known(unit) {
		return s.line.Raw
	}
	a := units.Amount{Kind: units.KindQty, Qty: 0, Unit: unit, Text: s.line.Raw}
	if s.Qty != nil {
		a.Qty = *s.Qty
	}
	if s.QtyMax != nil {
		a.QtyMax = *s.QtyMax
	}
	var piece, ml float64
	if s.line.MlGrams != nil {
		ml = *s.line.MlGrams
	}
	w := newWeights(s.line.PieceGrams, s.line.MlGrams, s.line.UnitGrams, s.line.SuggestUnit)
	if p, ok := pieceWeight(w, unit); ok {
		piece = p
	}
	_ = ml
	return units.FormatWithGrams(a, true, piece, mlValue(s.line.MlGrams))
}

func mlValue(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

// pieceWeight is the effective weight of one unit for display: the
// ingredient's own weight for the unit, else the typical weight, else the
// piece weight (the same order the importer uses).
func pieceWeight(w weights, unit string) (float64, bool) {
	if p := w.unit[unit]; p > 0 {
		return p, true
	}
	if g, ok := units.DefaultGrams(unit); ok {
		return g, true
	}
	if w.piece > 0 {
		return w.piece, true
	}
	return 0, false
}

// cardUnsafeFor lists the members the recipe is unsafe for: an allergen of
// theirs, a "never eat" ingredient by id or by the raw text of a matched
// line, or an unrecognised line while they have an allergy (DESIGN §4).
func (s *Service) cardUnsafeFor(ctx context.Context, wid pgtype.UUID, title string, allergens []string, allMatched bool, lines []db.FoodRecipeCardLinesRow) ([]UnsafeMember, error) {
	rows, err := s.st.Queries().ListFoodMemberDiets(ctx, wid)
	if err != nil {
		return nil, fmt.Errorf("list member diets: %w", err)
	}
	var out []UnsafeMember
	for _, m := range rows {
		res := nutrition.AllergenResult{Allergens: allergens, AllMatched: allMatched}
		if nutrition.Unsafe(res, m.Allergens) {
			out = append(out, UnsafeMember{UserID: workspace.FormatID(m.UserID), DisplayName: displayNameOf(m.DisplayName)})
			continue
		}
		never := map[pgtype.UUID]bool{}
		for _, id := range m.NeverIngredients {
			never[id] = true
		}
		if len(never) == 0 {
			continue
		}
		var names []string
		if needsNames(lines, never) {
			ids := make([]pgtype.UUID, 0, len(never))
			for id := range never {
				ids = append(ids, id)
			}
			named, err := s.st.Queries().FoodIngredientNamesByIDs(ctx, ids)
			if err != nil {
				return nil, fmt.Errorf("read never names: %w", err)
			}
			for _, n := range named {
				names = append(names, n.Name)
			}
		}
		if violatesCardNever(lines, title, never, names) {
			out = append(out, UnsafeMember{UserID: workspace.FormatID(m.UserID), DisplayName: displayNameOf(m.DisplayName)})
		}
	}
	return out, nil
}

func displayNameOf(name *string) string {
	if name == nil {
		return ""
	}
	return *name
}

// needsNames reports whether any matched line carries a never-eat id, so the
// text check is worth the name lookup.
func needsNames(lines []db.FoodRecipeCardLinesRow, never map[pgtype.UUID]bool) bool {
	for _, l := range lines {
		if l.IngredientID.Valid && never[l.IngredientID] {
			return true
		}
	}
	return true
}

// violatesCardNever reports a "never eat" hit by id or by the title/raw text
// of a matched line. Unmatched lines never count (DESIGN §4).
func violatesCardNever(lines []db.FoodRecipeCardLinesRow, title string, never map[pgtype.UUID]bool, names []string) bool {
	if title != "" && len(names) > 0 && neverInText(title, names) {
		return true
	}
	for _, l := range lines {
		if l.IngredientID.Valid && never[l.IngredientID] {
			return true
		}
		if l.IngredientID.Valid && len(names) > 0 && neverInText(l.Raw, names) {
			return true
		}
	}
	return false
}

// cardWarning composes the screen warning in Russian: who the recipe is
// unsafe for, and whether the source is switched off. Nil when neither.
func cardWarning(unsafeFor []UnsafeMember, sourceDisabled bool) *string {
	var parts []string
	if len(unsafeFor) > 0 {
		names := make([]string, 0, len(unsafeFor))
		for _, m := range unsafeFor {
			if m.DisplayName != "" {
				names = append(names, m.DisplayName)
			}
		}
		if len(names) == 0 {
			parts = append(parts, "Рецепт небезопасен для участника пространства.")
		} else {
			parts = append(parts, "Небезопасно для "+strings.Join(names, ", ")+".")
		}
	}
	if sourceDisabled {
		parts = append(parts, "Источник отключён.")
	}
	if len(parts) == 0 {
		return nil
	}
	w := strings.Join(parts, " ")
	return &w
}

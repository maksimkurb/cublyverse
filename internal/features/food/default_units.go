package food

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/units"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// productUnit is the default unit of one product for one space: the
// dictionary's own one and the household's habit ("" when none).
type productUnit struct {
	Catalogue string
	Household string
}

// Effective is the unit to offer for the product.
func (u productUnit) Effective() string {
	if u.Household != "" {
		return u.Household
	}
	return u.Catalogue
}

// catalogueUnit is the default unit the dictionary gives a product, "" when
// neither a pin, the weights nor the aisle say anything.
func catalogueUnit(in suggestInput) string {
	if _, unit := suggestDefault(in); unit != nil {
		return *unit
	}
	return ""
}

func suggestInputOf(row db.FoodIngredientsByIDsRow) suggestInput {
	return suggestInput{
		Aisle: row.Aisle, PieceGrams: row.PieceGrams, MlGrams: row.MlGrams, UnitGrams: row.UnitGrams,
		Spicy: row.Spicy, SuggestQty: row.SuggestQty, SuggestUnit: row.SuggestUnit,
	}
}

// householdUnits is the unit this space last chose for each of the products; a
// product it never chose one for is absent.
func (s *Service) householdUnits(ctx context.Context, ws pgtype.UUID, ids []pgtype.UUID) (map[pgtype.UUID]string, error) {
	return householdUnitsIn(ctx, s.st.Queries(), ws, ids)
}

// householdUnitsIn is householdUnits read through q, for a transaction.
func householdUnitsIn(ctx context.Context, q *db.Queries, ws pgtype.UUID, ids []pgtype.UUID) (map[pgtype.UUID]string, error) {
	out := map[pgtype.UUID]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := q.ListFoodHouseholdUnits(ctx, db.ListFoodHouseholdUnitsParams{WorkspaceID: ws, Ids: ids})
	if err != nil {
		return nil, fmt.Errorf("read household units: %w", err)
	}
	for _, r := range rows {
		out[r.IngredientID] = r.Unit
	}
	return out, nil
}

// productUnits is the default unit of every product of info for the space.
func (s *Service) productUnits(ctx context.Context, ws pgtype.UUID, info map[pgtype.UUID]db.FoodIngredientsByIDsRow) (map[pgtype.UUID]productUnit, error) {
	ids := make([]pgtype.UUID, 0, len(info))
	for id := range info {
		ids = append(ids, id)
	}
	household, err := s.householdUnits(ctx, ws, ids)
	if err != nil {
		return nil, err
	}
	out := make(map[pgtype.UUID]productUnit, len(info))
	for id, row := range info {
		out[id] = productUnit{Catalogue: catalogueUnit(suggestInputOf(row)), Household: household[id]}
	}
	return out, nil
}

// bareUnit is the unit of a quantity given without one («молоко 2»): the
// product's default unit, see units.BareUnit. It is nil when there is no
// quantity, the product is not in the dictionary or nothing is known about it.
func (s *Service) bareUnit(ctx context.Context, ws, ingredient pgtype.UUID, qty *float64) (*string, error) {
	if qty == nil || !ingredient.Valid {
		return nil, nil
	}
	info, err := s.ingredientInfo(ctx, []pgtype.UUID{ingredient})
	if err != nil {
		return nil, err
	}
	product, err := s.productUnits(ctx, ws, info)
	if err != nil {
		return nil, err
	}
	u := product[ingredient]
	return unitOrNil(units.BareUnit(*qty, u.Catalogue, u.Household)), nil
}

// recipeAmount puts an amount a recipe asked for into the form of a list line.
// A count in a recipe is a count of its own piece, so where that is not the
// «шт» of the shop (a clove and a head of garlic) it is stored by weight, and
// the list shows it in the product's measure.
func (s *Service) recipeAmount(ctx context.Context, ingredient pgtype.UUID, qty *float64, unit *string) (*float64, *string, error) {
	if qty == nil || (unit != nil && canonUnit(*unit) != "pcs") {
		return qty, unit, nil
	}
	info, err := s.ingredientInfo(ctx, []pgtype.UUID{ingredient})
	if err != nil {
		return nil, nil, err
	}
	row, ok := info[ingredient]
	if !ok {
		return qty, unit, nil
	}
	measure := ""
	if row.SuggestUnit != nil {
		measure = *row.SuggestUnit
	}
	w := newWeights(row.PieceGrams, row.MlGrams, row.UnitGrams, row.SuggestUnit)
	switch {
	case units.ShopPieceGrams(measure, w.piece, w.unit) == w.piece:
		return qty, unit, nil
	case w.piece > 0:
		grams, g := roundQty(*qty*w.piece), "g"
		return &grams, &g, nil
	case w.unit[units.ShopUnit] > 0:
		// A count with no weight («3 листа салата») asks to buy one.
		one, pcs := 1.0, "pcs"
		return &one, &pcs, nil
	}
	return qty, unit, nil
}

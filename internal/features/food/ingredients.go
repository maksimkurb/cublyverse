package food

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/nutrition"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// IngredientRef is one approved ingredient of the dictionary.
type IngredientRef struct {
	ID    string
	Name  string
	Aisle string
}

// SearchIngredients looks up the approved ingredient dictionary by a prefix
// over the folded name and synonyms (DESIGN §3 «Разбор ингредиентов»,
// F2-4). The query is folded like the catalogue index (lower case, «ё» as
// «е»): «свек», «свёкла» and «буряк» all find свекла. An empty query returns
// an empty list without touching the reference table.
func (s *Service) SearchIngredients(ctx context.Context, userID, workspaceID, query string, limit int) ([]IngredientRef, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	folded := strings.TrimSpace(nutrition.Normalize(query))
	if folded == "" {
		return []IngredientRef{}, nil
	}
	if limit < 1 || limit > 50 {
		limit = 20
	}
	rows, err := s.st.Queries().SearchFoodIngredients(ctx, db.SearchFoodIngredientsParams{
		Query:    folded,
		RowLimit: int32(limit),
	})
	if err != nil {
		return nil, fmt.Errorf("search ingredients: %w", err)
	}
	out := make([]IngredientRef, 0, len(rows))
	for _, row := range rows {
		out = append(out, IngredientRef{
			ID:    workspace.FormatID(row.ID),
			Name:  row.Name,
			Aisle: row.Aisle,
		})
	}
	return out, nil
}

// ingredientRefs resolves ingredient ids to names and aisles for display. A
// missing row (deleted since) is skipped; drafts are shown: the member picked
// them when they were approved.
func (s *Service) ingredientRefs(ctx context.Context, ids []pgtype.UUID) ([]IngredientRef, error) {
	if len(ids) == 0 {
		return []IngredientRef{}, nil
	}
	rows, err := s.st.Queries().ListFoodIngredientRefs(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("list ingredient refs: %w", err)
	}
	byID := make(map[string]IngredientRef, len(rows))
	for _, row := range rows {
		byID[workspace.FormatID(row.ID)] = IngredientRef{
			ID:    workspace.FormatID(row.ID),
			Name:  row.Name,
			Aisle: row.Aisle,
		}
	}
	out := make([]IngredientRef, 0, len(ids))
	for _, id := range ids {
		if ref, ok := byID[workspace.FormatID(id)]; ok {
			out = append(out, ref)
		}
	}
	return out, nil
}

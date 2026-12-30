package importer

import (
	"context"
	"log/slog"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// recomputeRecipeCounts refreshes food_ingredients.recipe_count after the
// visible catalogue changed. The counts only order search suggestions, so a
// failure is logged and never fails the change that was already committed.
func recomputeRecipeCounts(ctx context.Context, q *db.Queries, log *slog.Logger) {
	n, err := q.FoodRecomputeIngredientRecipeCounts(ctx)
	if err != nil {
		log.Warn("food catalogue: cannot recompute ingredient recipe counts", "error", err)
		return
	}
	log.Info("food catalogue: ingredient recipe counts recomputed", "changed", n)
}

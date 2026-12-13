package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Notifier kinds of this story (DESIGN §6; F7-1 maps them to stream
// entities).
const (
	// NotifyFeedback is sent when somebody's rating, "never suggest" mark,
	// reason or note changes.
	NotifyFeedback = "feedback"
	// NotifyFavorite is sent when a recipe is marked or unmarked as a
	// favourite of the space.
	NotifyFavorite = "favorite"
)

// Listed reasons of PUT /recipes/{rid}/feedback (U-2-8): "fatty" (жирно),
// "long" (долго), "spicy" (остро) and "dislike:<ingredient_id>" (не люблю X,
// where X is one of the recipe's own ingredients). Anything else is rejected:
// a free text goes into Note with Reason cleared.
const (
	FeedbackReasonFatty         = "fatty"
	FeedbackReasonLong          = "long"
	FeedbackReasonSpicy         = "spicy"
	FeedbackReasonDislikePrefix = "dislike:"
)

// Tags a listed reason writes to the caller's notes (DESIGN §2). "Не люблю X"
// never touches the caller's dislike list: only the tagged note counts for
// the suggestions (DESIGN §4).
const (
	FeedbackTagFatty            = "fatty"
	FeedbackTagLong             = "long"
	FeedbackTagSpicy            = "spicy"
	FeedbackTagIngredientPrefix = "ing:"
)

// FeedbackNoteSource marks the notes the feedback endpoint manages: one
// tagged note per listed reason and one untagged note per free text, both
// bound to the recipe. Notes of other sources are never touched.
const FeedbackNoteSource = "ui"

// maxFeedbackNoteLen caps a free-text note, like a voice text (DESIGN §7).
const maxFeedbackNoteLen = 1000

// FeedbackInput is the new whole state of the caller's feedback: PUT
// replaces the row, so an absent value clears its column (a blank note or
// reason counts as absent). A row with every field cleared is deleted.
type FeedbackInput struct {
	Stars *int
	// NeverSuggest hides the dish from the suggestions of the whole space.
	// Only its author clears it back: the row belongs to the caller.
	NeverSuggest bool
	Reason       *string
	Note         *string
}

// MyFeedback is the caller's own feedback, including the reason and the note
// that nobody else sees.
type MyFeedback struct {
	Stars        *int
	NeverSuggest bool
	Reason       *string
	Note         *string
}

// MemberFeedback is what every member may see of one member's feedback: the
// stars and the "never suggest" mark with the author. The reason and the note
// stay with the author (FR-COLLAB-5).
type MemberFeedback struct {
	UserID       string
	DisplayName  string
	Stars        *int
	NeverSuggest bool
}

// parsedReason is a validated listed reason with the note tag it writes.
type parsedReason struct {
	// reason is the normalized value stored in food_recipe_feedback.reason.
	reason string
	// tag is the note tag (DESIGN §2): fatty, long, spicy or ing:<id>.
	tag string
	// text is the human readable note text shown in the profile.
	text string
	// ingredient is set for "dislike X".
	ingredient pgtype.UUID
	listed     bool
}

// parseFeedbackReason validates a listed reason. A blank value means "no
// reason". A dislike value carries the reference ingredient after the colon;
// whether it is one of the recipe's own ingredients is checked by the caller
// against the recipe lines (or RecipeHasIngredient), because this helper is
// pure.
func parseFeedbackReason(value, ingredientName string) (parsedReason, error) {
	switch value {
	case "":
		return parsedReason{}, nil
	case FeedbackReasonFatty:
		return parsedReason{reason: value, tag: FeedbackTagFatty, text: "жирно", listed: true}, nil
	case FeedbackReasonLong:
		return parsedReason{reason: value, tag: FeedbackTagLong, text: "долго", listed: true}, nil
	case FeedbackReasonSpicy:
		return parsedReason{reason: value, tag: FeedbackTagSpicy, text: "остро", listed: true}, nil
	}
	if rest, ok := strings.CutPrefix(value, FeedbackReasonDislikePrefix); ok {
		id, err := workspace.ParseID(strings.TrimSpace(rest))
		if err != nil {
			return parsedReason{}, invalid("Продукт для причины «не люблю» должен быть из этого рецепта.")
		}
		name := strings.TrimSpace(ingredientName)
		if name == "" {
			name = workspace.FormatID(id)
		}
		return parsedReason{
			reason:     FeedbackReasonDislikePrefix + workspace.FormatID(id),
			tag:        FeedbackTagIngredientPrefix + workspace.FormatID(id),
			text:       "не люблю " + name,
			ingredient: id,
			listed:     true,
		}, nil
	}
	return parsedReason{}, invalid("Неизвестная причина «%s».", value)
}

// normalizeFeedbackNote trims a free text; a blank value means "no note".
func normalizeFeedbackNote(value string) (*string, error) {
	note := strings.TrimSpace(value)
	if note == "" {
		return nil, nil
	}
	if len([]rune(note)) > maxFeedbackNoteLen {
		return nil, invalid("Заметка — не длиннее %d символов.", maxFeedbackNoteLen)
	}
	return &note, nil
}

// checkFeedbackStars rejects a rating outside 1–5.
func checkFeedbackStars(stars *int) (*int16, error) {
	if stars == nil {
		return nil, nil
	}
	if *stars < 1 || *stars > 5 {
		return nil, invalid("Оценка — от 1 до 5.")
	}
	v := int16(*stars)
	return &v, nil
}

// SetFeedback replaces the caller's whole feedback row for a recipe of the
// catalogue or the space. A listed reason is also remembered as a tagged note
// of the caller, a free text as an untagged one; "не люблю X" leaves the
// caller's dislike list alone. Clearing every field deletes the row and its
// managed notes.
func (s *Service) SetFeedback(ctx context.Context, userID, workspaceID, recipeID string, in FeedbackInput) (MyFeedback, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return MyFeedback{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return MyFeedback{}, workspace.ErrNotFound
	}
	uid, err := workspace.ParseID(userID)
	if err != nil {
		return MyFeedback{}, workspace.ErrNotFound
	}
	rid, err := workspace.ParseID(recipeID)
	if err != nil {
		return MyFeedback{}, workspace.ErrNotFound
	}
	stars, err := checkFeedbackStars(in.Stars)
	if err != nil {
		return MyFeedback{}, err
	}
	var reasonValue string
	if in.Reason != nil {
		reasonValue = strings.TrimSpace(*in.Reason)
	}
	var noteValue string
	if in.Note != nil {
		noteValue = *in.Note
	}
	note, err := normalizeFeedbackNote(noteValue)
	if err != nil {
		return MyFeedback{}, err
	}
	q := s.st.Queries()
	// The ingredient name for the "не люблю X" note text; looked up before
	// the transaction, like the membership check.
	var ingredientName string
	if id, ok := dislikeIngredientID(reasonValue); ok {
		names, err := q.FoodIngredientNamesByIDs(ctx, []pgtype.UUID{id})
		if err != nil {
			return MyFeedback{}, fmt.Errorf("read ingredient name: %w", err)
		}
		if len(names) == 0 {
			return MyFeedback{}, invalid("Продукт для причины «не люблю» должен быть из этого рецепта.")
		}
		ingredientName = names[0].Name
	}
	parsed, err := parseFeedbackReason(reasonValue, ingredientName)
	if err != nil {
		return MyFeedback{}, err
	}
	if _, ok := dislikeIngredientID(parsed.reason); ok {
		has, err := q.RecipeHasIngredient(ctx, db.RecipeHasIngredientParams{RecipeID: rid, IngredientID: parsed.ingredient})
		if err != nil {
			return MyFeedback{}, fmt.Errorf("check recipe ingredient: %w", err)
		}
		if !has {
			return MyFeedback{}, invalid("Продукт для причины «не люблю» должен быть из этого рецепта.")
		}
	}

	var out MyFeedback
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		if _, err := q.FoodRecipeCardByID(ctx, db.FoodRecipeCardByIDParams{ID: rid, WorkspaceID: wid}); err != nil {
			if errors.Is(err, pgx.ErrNoRows) {
				return workspace.ErrNotFound
			}
			return fmt.Errorf("read recipe: %w", err)
		}
		empty := stars == nil && !in.NeverSuggest && !parsed.listed && note == nil
		if empty {
			if _, err := q.DeleteFoodFeedback(ctx, db.DeleteFoodFeedbackParams{WorkspaceID: wid, RecipeID: rid, UserID: uid}); err != nil {
				return fmt.Errorf("delete feedback: %w", err)
			}
		} else {
			var reason, noteText *string
			if parsed.listed {
				reason = &parsed.reason
			}
			if note != nil {
				noteText = note
			}
			row, err := q.UpsertFoodFeedback(ctx, db.UpsertFoodFeedbackParams{
				WorkspaceID: wid, RecipeID: rid, UserID: uid,
				Stars: stars, NeverSuggest: in.NeverSuggest,
				Reason: reason, Note: noteText,
			})
			if err != nil {
				return fmt.Errorf("upsert feedback: %w", err)
			}
			out = myFeedbackOf(row.Stars, row.NeverSuggest, row.Reason, row.Note)
		}
		if err := syncFeedbackNotes(ctx, q, wid, uid, workspace.FormatID(rid), parsed, note, s.now()); err != nil {
			return err
		}
		return nil
	})
	if err != nil {
		return MyFeedback{}, err
	}
	s.notify(ctx, workspaceID, NotifyFeedback)
	return out, nil
}

// dislikeIngredientID reports whether the reason is a "dislike X" value and
// returns the ingredient it names.
func dislikeIngredientID(reason string) (pgtype.UUID, bool) {
	rest, ok := strings.CutPrefix(reason, FeedbackReasonDislikePrefix)
	if !ok || strings.TrimSpace(rest) == "" {
		return pgtype.UUID{}, false
	}
	id, err := workspace.ParseID(strings.TrimSpace(rest))
	if err != nil {
		return pgtype.UUID{}, false
	}
	return id, true
}

// syncFeedbackNotes replaces the notes this endpoint manages for the recipe:
// the tagged note of a listed reason and the untagged note of a free text.
// Notes of other sources and of other recipes are kept.
func syncFeedbackNotes(ctx context.Context, q *db.Queries, wid, uid pgtype.UUID, recipeID string, parsed parsedReason, note *string, now time.Time) error {
	if err := q.EnsureFoodMemberPrefs(ctx, db.EnsureFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid}); err != nil {
		return fmt.Errorf("ensure member prefs: %w", err)
	}
	row, err := q.LockFoodMemberPrefs(ctx, db.LockFoodMemberPrefsParams{WorkspaceID: wid, UserID: uid})
	if err != nil {
		return fmt.Errorf("lock member prefs: %w", err)
	}
	var notes []Note
	if err := json.Unmarshal(row.Notes, &notes); err != nil {
		return fmt.Errorf("decode notes: %w", err)
	}
	kept := make([]Note, 0, len(notes))
	for _, n := range notes {
		if n.Source == FeedbackNoteSource && n.RecipeID == recipeID {
			continue
		}
		kept = append(kept, n)
	}
	at := now.UTC().Format(time.RFC3339)
	if parsed.listed {
		kept = append(kept, Note{
			ID: uuid.NewString(), Text: parsed.text, RecipeID: recipeID,
			Tags: []string{parsed.tag}, Source: FeedbackNoteSource, At: at,
		})
	}
	if note != nil {
		kept = append(kept, Note{
			ID: uuid.NewString(), Text: *note, RecipeID: recipeID,
			Tags: []string{}, Source: FeedbackNoteSource, At: at,
		})
	}
	encoded, err := json.Marshal(kept)
	if err != nil {
		return fmt.Errorf("encode notes: %w", err)
	}
	return q.UpdateFoodMemberPrefs(ctx, db.UpdateFoodMemberPrefsParams{
		WorkspaceID: wid, UserID: uid,
		Allergens: row.Allergens, NeverIngredients: row.NeverIngredients,
		DislikeIngredients: row.DislikeIngredients, Notes: encoded,
		Notify: row.Notify, OnboardedAt: row.OnboardedAt,
	})
}

// myFeedbackOf converts a feedback row to the caller's own view.
func myFeedbackOf(stars *int16, neverSuggest bool, reason, note *string) MyFeedback {
	out := MyFeedback{NeverSuggest: neverSuggest, Reason: reason, Note: note}
	if stars != nil {
		v := int(*stars)
		out.Stars = &v
	}
	return out
}

// starsInt converts a nullable smallint rating to a nullable int.
func starsInt(stars *int16) *int {
	if stars == nil {
		return nil
	}
	v := int(*stars)
	return &v
}

// feedbackForCard reads what the card shows: the caller's own feedback with
// the private fields, everybody's visible marks, and whether the recipe is a
// favourite of the space.
func (s *Service) feedbackForCard(ctx context.Context, wid, uid, rid pgtype.UUID) (MyFeedback, []MemberFeedback, bool, error) {
	q := s.st.Queries()
	rows, err := q.ListFoodRecipeFeedback(ctx, db.ListFoodRecipeFeedbackParams{WorkspaceID: wid, RecipeID: rid})
	if err != nil {
		return MyFeedback{}, nil, false, fmt.Errorf("list feedback: %w", err)
	}
	mine := MyFeedback{}
	visible := make([]MemberFeedback, 0, len(rows))
	for _, row := range rows {
		visible = append(visible, MemberFeedback{
			UserID:        workspace.FormatID(row.UserID),
			DisplayName:   displayNameOf(row.DisplayName),
			Stars:         starsInt(row.Stars),
			NeverSuggest:  row.NeverSuggest,
		})
		if row.UserID == uid {
			mine.Stars = starsInt(row.Stars)
			mine.NeverSuggest = row.NeverSuggest
		}
	}
	own, err := q.GetFoodFeedback(ctx, db.GetFoodFeedbackParams{WorkspaceID: wid, RecipeID: rid, UserID: uid})
	switch {
	case err == nil:
		mine.Stars = starsInt(own.Stars)
		mine.NeverSuggest = own.NeverSuggest
		mine.Reason = own.Reason
		mine.Note = own.Note
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return MyFeedback{}, nil, false, fmt.Errorf("read own feedback: %w", err)
	}
	_, err = q.GetFoodFavorite(ctx, db.GetFoodFavoriteParams{WorkspaceID: wid, RecipeID: rid})
	switch {
	case err == nil:
	case errors.Is(err, pgx.ErrNoRows):
	default:
		return MyFeedback{}, nil, false, fmt.Errorf("read favorite: %w", err)
	}
	return mine, visible, err == nil, nil
}

// SetFavorite marks a recipe of the catalogue or the space as a favourite
// shared by the whole space. A repeated call changes nothing.
func (s *Service) SetFavorite(ctx context.Context, userID, workspaceID, recipeID string) error {
	wid, rid, by, err := s.favoriteTarget(ctx, userID, workspaceID, recipeID)
	if err != nil {
		return err
	}
	if _, err := s.st.Queries().FoodRecipeCardByID(ctx, db.FoodRecipeCardByIDParams{ID: rid, WorkspaceID: wid}); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return workspace.ErrNotFound
		}
		return fmt.Errorf("read recipe: %w", err)
	}
	if err := s.st.Queries().UpsertFoodFavorite(ctx, db.UpsertFoodFavoriteParams{WorkspaceID: wid, RecipeID: rid, AddedBy: by}); err != nil {
		return fmt.Errorf("mark favorite: %w", err)
	}
	s.notify(ctx, workspaceID, NotifyFavorite)
	return nil
}

// RemoveFavorite unmarks a favourite of the space; a recipe that was never
// marked is a no-op. Any member may unmark.
func (s *Service) RemoveFavorite(ctx context.Context, userID, workspaceID, recipeID string) error {
	wid, rid, _, err := s.favoriteTarget(ctx, userID, workspaceID, recipeID)
	if err != nil {
		return err
	}
	n, err := s.st.Queries().DeleteFoodFavorite(ctx, db.DeleteFoodFavoriteParams{WorkspaceID: wid, RecipeID: rid})
	if err != nil {
		return fmt.Errorf("unmark favorite: %w", err)
	}
	if n > 0 {
		s.notify(ctx, workspaceID, NotifyFavorite)
	}
	return nil
}

// favoriteTarget checks the space and parses the ids of a favourite change.
func (s *Service) favoriteTarget(ctx context.Context, userID, workspaceID, recipeID string) (wid, rid, by pgtype.UUID, err error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return wid, rid, by, err
	}
	if wid, err = workspace.ParseID(workspaceID); err != nil {
		return wid, rid, by, workspace.ErrNotFound
	}
	if rid, err = workspace.ParseID(recipeID); err != nil {
		return wid, rid, by, workspace.ErrNotFound
	}
	return wid, rid, parseUser(userID), nil
}

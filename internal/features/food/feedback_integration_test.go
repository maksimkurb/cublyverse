package food_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// feedbackFixture is a food space of two members with a recipe of two
// recognised ingredients.
type feedbackFixture struct {
	*env
	svc      *food.Service
	notifier *recorder
	owner    string
	friend   string
	space    string
	recipe   string
	pork     string
	beef     string
}

func newFeedbackFixture(t *testing.T) *feedbackFixture {
	t.Helper()
	e := newEnv(t)
	e.seedReference(t)
	rec := &recorder{}
	f := &feedbackFixture{env: e, notifier: rec}
	f.svc = food.New(e.st, e.workspaces, food.WithNotifier(rec))
	f.owner = e.user(t, "owner")
	f.friend = e.user(t, "friend")
	space, err := e.workspaces.Create(context.Background(), f.owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	f.space = space.ID
	if err := e.workspaces.AddMember(context.Background(), f.owner, f.space, f.friend); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"свинина", "говядина", "лук"} {
		var id string
		if err := e.st.Pool().QueryRow(context.Background(),
			`INSERT INTO food_ingredients (name) VALUES ($1) RETURNING id::text`, name).Scan(&id); err != nil {
			t.Fatalf("insert ingredient: %v", err)
		}
		switch name {
		case "свинина":
			f.pork = id
		case "говядина":
			f.beef = id
		}
	}
	if err := e.st.Pool().QueryRow(context.Background(),
		`INSERT INTO food_recipes (workspace_id, source, source_id, title) VALUES ($1, 'manual', 'r1', 'Жаркое') RETURNING id::text`,
		f.space).Scan(&f.recipe); err != nil {
		t.Fatalf("insert recipe: %v", err)
	}
	e.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw) VALUES ($1, 0, $2, 'свинина 500 г')`, f.recipe, f.pork)
	e.exec(t, `INSERT INTO food_recipe_ingredients (recipe_id, pos, ingredient_id, raw) VALUES ($1, 1, $2, 'говядина 200 г')`, f.recipe, f.beef)
	return f
}

func (f *feedbackFixture) set(t *testing.T, user, recipe string, in food.FeedbackInput) food.MyFeedback {
	t.Helper()
	out, err := f.svc.SetFeedback(context.Background(), user, f.space, recipe, in)
	if err != nil {
		t.Fatalf("SetFeedback: %v", err)
	}
	return out
}

func (f *feedbackFixture) setErr(user, recipe string, in food.FeedbackInput) error {
	_, err := f.svc.SetFeedback(context.Background(), user, f.space, recipe, in)
	return err
}

func (f *feedbackFixture) notes(t *testing.T, user string) []food.Note {
	t.Helper()
	prefs, err := f.svc.MemberPrefs(context.Background(), user, f.space)
	if err != nil {
		t.Fatalf("MemberPrefs: %v", err)
	}
	return prefs.Notes
}

func fstars(v int) *int     { return &v }
func fstr(v string) *string { return &v }

func TestSetFeedbackStarsVisibleToAll(t *testing.T) {
	f := newFeedbackFixture(t)
	ctx := context.Background()

	got := f.set(t, f.owner, f.recipe, food.FeedbackInput{Stars: fstars(5), NeverSuggest: true})
	if got.Stars == nil || *got.Stars != 5 || !got.NeverSuggest {
		t.Fatalf("feedback = %+v, want 5 stars and never suggest", got)
	}

	// The friend's card shows the stars and the mark with the author, but no
	// reason and no note.
	card, err := f.svc.RecipeCard(ctx, f.friend, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if card.MyStars != nil || card.MyNeverSuggest || card.MyReason != nil || card.MyNote != nil {
		t.Fatalf("friend's own feedback = %+v, want empty", card)
	}
	if len(card.Feedback) != 1 {
		t.Fatalf("feedback = %+v, want the owner's row", card.Feedback)
	}
	seen := card.Feedback[0]
	if seen.Stars == nil || *seen.Stars != 5 || !seen.NeverSuggest || seen.UserID == "" {
		t.Errorf("visible = %+v, want 5 stars, never suggest and the author", seen)
	}
	if card.Favorite {
		t.Errorf("favorite = true, want false")
	}
}

func TestSetFeedbackReasonAndNotePrivate(t *testing.T) {
	f := newFeedbackFixture(t)
	ctx := context.Background()

	got := f.set(t, f.owner, f.recipe, food.FeedbackInput{Stars: fstars(2), Reason: fstr("fatty")})
	if got.Reason == nil || *got.Reason != "fatty" {
		t.Fatalf("reason = %+v, want fatty", got.Reason)
	}

	// The author's card shows the reason; the friend's card does not.
	own, err := f.svc.RecipeCard(ctx, f.owner, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if own.MyReason == nil || *own.MyReason != "fatty" {
		t.Errorf("own reason = %+v, want fatty", own.MyReason)
	}
	other, err := f.svc.RecipeCard(ctx, f.friend, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if other.MyReason != nil || other.MyNote != nil {
		t.Errorf("friend sees reason %+v note %+v, want nothing", other.MyReason, other.MyNote)
	}
	for _, m := range other.Feedback {
		if m.UserID == "" || m.DisplayName == "" {
			t.Errorf("visible row = %+v, want the author named", m)
		}
	}

	// A free text clears the listed reason and is stored untagged.
	got = f.set(t, f.owner, f.recipe, food.FeedbackInput{Stars: fstars(2), Note: fstr("too salty")})
	if got.Reason != nil {
		t.Errorf("reason = %+v, want cleared", got.Reason)
	}
	if got.Note == nil || *got.Note != "too salty" {
		t.Errorf("note = %+v, want the text", got.Note)
	}
	other, err = f.svc.RecipeCard(ctx, f.friend, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if other.MyNote != nil {
		t.Errorf("friend sees note %+v, want nothing", other.MyNote)
	}
	if len(other.Feedback) != 1 || other.Feedback[0].Stars == nil || *other.Feedback[0].Stars != 2 {
		t.Errorf("feedback = %+v, want the 2 stars still visible", other.Feedback)
	}
}

func TestSetFeedbackReasonsWriteTaggedNotes(t *testing.T) {
	f := newFeedbackFixture(t)

	cases := []struct {
		name   string
		reason string
		tag    string
	}{
		{"fatty", "fatty", "fatty"},
		{"long", "long", "long"},
		{"spicy", "spicy", "spicy"},
		{"dislike", "dislike:" + f.pork, "ing:" + f.pork},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := f.set(t, f.owner, f.recipe, food.FeedbackInput{Reason: fstr(tc.reason)})
			if got.Reason == nil || *got.Reason != tc.reason {
				t.Fatalf("reason = %+v, want %q", got.Reason, tc.reason)
			}
			notes := f.notes(t, f.owner)
			var found *food.Note
			for i, n := range notes {
				if n.RecipeID != "" && n.Source == "ui" && slices.Contains(n.Tags, tc.tag) {
					found = &notes[i]
				}
			}
			if found == nil {
				t.Fatalf("notes = %+v, want a tagged note %q for the recipe", notes, tc.tag)
			}
			if len(found.Tags) != 1 {
				t.Errorf("tags = %v, want exactly [%s]", found.Tags, tc.tag)
			}
		})
	}

	// A free text is stored without tags and does not touch the dislike list.
	got := f.set(t, f.owner, f.recipe, food.FeedbackInput{Note: fstr("too salty")})
	if got.Reason != nil {
		t.Errorf("reason = %+v, want NULL", got.Reason)
	}
	notes := f.notes(t, f.owner)
	var untagged int
	for _, n := range notes {
		if n.RecipeID != "" && n.Source == "ui" && len(n.Tags) == 0 {
			untagged++
			if n.Text != "too salty" {
				t.Errorf("note text = %q, want the free text", n.Text)
			}
		}
	}
	if untagged != 1 {
		t.Errorf("notes = %+v, want exactly one untagged recipe note", notes)
	}
	prefs, err := f.svc.MemberPrefs(context.Background(), f.owner, f.space)
	if err != nil {
		t.Fatal(err)
	}
	if len(prefs.DislikeIngredients) != 0 {
		t.Errorf("dislike list = %v, a «не люблю» reason must not change it", prefs.DislikeIngredients)
	}
}

func TestSetFeedbackValidation(t *testing.T) {
	f := newFeedbackFixture(t)

	for _, in := range []food.FeedbackInput{
		{Stars: fstars(0)},
		{Stars: fstars(6)},
		{Reason: fstr("вкусно")},
		{Reason: fstr("жирно")},
		{Reason: fstr("dislike:not-a-uuid")},
		{Reason: fstr("dislike:00000000-0000-4000-8000-000000000000")},
		{Note: fstr(strings.Repeat("x", 1001))},
	} {
		if err := f.setErr(f.owner, f.recipe, in); !isValidation(err) {
			t.Errorf("SetFeedback(%+v) = %v, want a validation error", in, err)
		}
	}

	// "dislike X" needs X from this recipe: the other fixture ingredient is
	// fine, an unknown id is not.
	if err := f.setErr(f.owner, f.recipe, food.FeedbackInput{Reason: fstr("dislike:" + f.beef)}); err != nil {
		t.Errorf("dislike of a recipe ingredient = %v, want nil", err)
	}
}

func TestSetFeedbackClearsRowAndNotes(t *testing.T) {
	f := newFeedbackFixture(t)
	ctx := context.Background()

	f.set(t, f.owner, f.recipe, food.FeedbackInput{Stars: fstars(1), NeverSuggest: true, Reason: fstr("spicy")})
	got := f.set(t, f.owner, f.recipe, food.FeedbackInput{})
	if got.Stars != nil || got.NeverSuggest || got.Reason != nil || got.Note != nil {
		t.Fatalf("feedback = %+v, want the row gone", got)
	}
	if n := f.count(t, "food_recipe_feedback"); n != 0 {
		t.Errorf("feedback table has %d rows, want 0", n)
	}
	for _, n := range f.notes(t, f.owner) {
		if n.RecipeID != "" && n.Source == "ui" {
			t.Errorf("managed note %+v outlived the cleared feedback", n)
		}
	}
	card, err := f.svc.RecipeCard(ctx, f.friend, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if len(card.Feedback) != 0 {
		t.Errorf("feedback = %+v, want none visible", card.Feedback)
	}
}

func TestNeverSuggestBelongsToItsAuthor(t *testing.T) {
	f := newFeedbackFixture(t)

	f.set(t, f.owner, f.recipe, food.FeedbackInput{NeverSuggest: true})
	// The friend's own update touches only the friend's row.
	f.set(t, f.friend, f.recipe, food.FeedbackInput{Stars: fstars(4)})

	card, err := f.svc.RecipeCard(context.Background(), f.friend, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	byUser := map[string]food.MemberFeedback{}
	for _, m := range card.Feedback {
		byUser[m.UserID] = m
	}
	if len(byUser) != 2 {
		t.Fatalf("feedback = %+v, want both members", card.Feedback)
	}
	if card.MyStars == nil || *card.MyStars != 4 || card.MyNeverSuggest {
		t.Errorf("friend's own = %+v, want 4 stars and no mark", card)
	}
	if n := f.count(t, "food_recipe_feedback"); n != 2 {
		t.Errorf("feedback table has %d rows, want 2", n)
	}
}

func TestSetFeedbackForeignSpaceAndUnknownRecipe(t *testing.T) {
	f := newFeedbackFixture(t)
	ctx := context.Background()

	stranger := f.user(t, "stranger")
	other, err := f.workspaces.Create(ctx, stranger, workspace.AppFood, "Чужая")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.setErr(stranger, f.recipe, food.FeedbackInput{Stars: fstars(3)}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("stranger feedback = %v, want ErrNotFound", err)
	}
	if _, err := f.svc.SetFeedback(ctx, f.owner, other.ID, f.recipe, food.FeedbackInput{Stars: fstars(3)}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("foreign space feedback = %v, want ErrNotFound", err)
	}
	unknown := "00000000-0000-4000-8000-000000000001"
	if err := f.setErr(f.owner, unknown, food.FeedbackInput{Stars: fstars(3)}); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("unknown recipe feedback = %v, want ErrNotFound", err)
	}
	if err := f.svc.SetFavorite(ctx, f.owner, f.space, unknown); !errors.Is(err, workspace.ErrNotFound) {
		t.Errorf("unknown recipe favorite = %v, want ErrNotFound", err)
	}
}

func TestFavoritesMarkSpaceAndShowOnCard(t *testing.T) {
	f := newFeedbackFixture(t)
	ctx := context.Background()

	if err := f.svc.SetFavorite(ctx, f.owner, f.space, f.recipe); err != nil {
		t.Fatalf("SetFavorite: %v", err)
	}
	// Repeated marking changes nothing and notifies once more at most.
	if err := f.svc.SetFavorite(ctx, f.friend, f.space, f.recipe); err != nil {
		t.Fatalf("SetFavorite again: %v", err)
	}
	if n := f.count(t, "food_favorites"); n != 1 {
		t.Fatalf("favorites has %d rows, want 1", n)
	}
	for _, user := range []string{f.owner, f.friend} {
		card, err := f.svc.RecipeCard(ctx, user, f.space, f.recipe, nil)
		if err != nil {
			t.Fatalf("RecipeCard: %v", err)
		}
		if !card.Favorite {
			t.Errorf("card of %s has no favourite mark", user)
		}
	}
	if err := f.svc.RemoveFavorite(ctx, f.friend, f.space, f.recipe); err != nil {
		t.Fatalf("RemoveFavorite: %v", err)
	}
	if err := f.svc.RemoveFavorite(ctx, f.friend, f.space, f.recipe); err != nil {
		t.Fatalf("RemoveFavorite again: %v", err)
	}
	card, err := f.svc.RecipeCard(ctx, f.owner, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if card.Favorite {
		t.Errorf("favourite mark outlived its removal")
	}
}

func TestFeedbackNotifiesMutations(t *testing.T) {
	f := newFeedbackFixture(t)
	ctx := context.Background()

	before := f.notifier.count()
	f.set(t, f.owner, f.recipe, food.FeedbackInput{Stars: fstars(5)})
	if err := f.svc.SetFavorite(ctx, f.owner, f.space, f.recipe); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.RemoveFavorite(ctx, f.owner, f.space, f.recipe); err != nil {
		t.Fatal(err)
	}
	if got := f.notifier.kinds[before:]; !slices.Equal(got, []string{food.NotifyFeedback, food.NotifyFavorite, food.NotifyFavorite}) {
		t.Errorf("notified = %v, want feedback then favorite twice", f.notifier.kinds)
	}
}

func TestLeaverFeedbackStopsShowing(t *testing.T) {
	f := newFeedbackFixture(t)
	ctx := context.Background()

	f.set(t, f.friend, f.recipe, food.FeedbackInput{Stars: fstars(5), NeverSuggest: true, Reason: fstr("fatty")})
	if err := f.workspaces.RemoveMember(ctx, f.owner, f.space, f.friend); err != nil {
		t.Fatalf("remove member: %v", err)
	}
	card, err := f.svc.RecipeCard(ctx, f.owner, f.space, f.recipe, nil)
	if err != nil {
		t.Fatalf("RecipeCard: %v", err)
	}
	if len(card.Feedback) != 0 {
		t.Errorf("feedback = %+v, the leaver's marks must stop applying", card.Feedback)
	}
	if n := f.count(t, "food_recipe_feedback"); n != 0 {
		t.Errorf("feedback table has %d rows of the leaver", n)
	}
}

package food

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"log/slog"
	"math"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Step markup (F2-7, DESIGN §3 "Разметка шагов"): the LLM annotation of the
// steps of a recipe put in the plan, so the cooking mode can show the
// quantities inline (FR-COOK-2). The markup is computed and fully validated in
// memory first and then written in one transaction; nothing raw is ever
// stored and fixed up later.
//
// Rules, all from DESIGN §3:
//   - only in the background, when a recipe is put in the plan (SetPlanSlot
//     triggers it); opening a recipe never calls the LLM,
//   - one markup per recipe at a time (single-flight, in-process and across
//     replicas through an advisory lock),
//   - no more than the daily limit of recipes a day; when the limit runs
//     out the markup waits for the next trigger,
//   - an invalid answer is dropped: the steps show as they are, without
//     badges (FR-COOK-3).

// Markup bounds (DESIGN §3).
const (
	// markupMinRatio and markupMaxRatio bound the annotated text length
	// against the source step, in runes. The annotated side is measured
	// without its bracketed [...] badge segments: badges are insertions by
	// design, and on a short step two of them legitimately push the full
	// text past the upper bound (the original «Посолить.» case).
	markupMinRatio = 0.7
	markupMaxRatio = 1.5
	// markupMaxTimer bounds one timer from the step text.
	markupMaxTimer = 24 * 3600
	// lockKeyMarkup is the advisory lock key of step markup within
	// LockClassFood.
	lockKeyMarkup int32 = 3
)

// StepRef is one ingredient quantity named by a marked up step: share of the
// ingredient line at ingredient_pos, with the badge span in the annotated
// text (Unicode code points, as food_recipe_steps.refs).
type StepRef struct {
	IngredientPos int
	Share         float64
	Span          [2]int
}

// StepTimer is one timer named by a marked up step, in seconds, with the span
// in the annotated text (Unicode code points, as food_recipe_steps.timers).
type StepTimer struct {
	Seconds int
	Span    [2]int
}

// MarkedStep is the validated markup of one recipe step.
type MarkedStep struct {
	Pos           int32
	TextAnnotated string
	Refs          []StepRef
	Timers        []StepTimer
}

// markupClient is the chat endpoint the markup calls. *agent.Chat implements
// it; tests inject a fake.
type markupClient interface {
	Complete(ctx context.Context, r agent.ChatRequest) (agent.ChatResponse, error)
	Configured() bool
}

// WithMarkupEnricher attaches the LLM client for step markup and the daily
// limit of marked up recipes (FOOD_ENRICH_DAILY_LIMIT). Without it the plan
// still works, only no recipe gets markup.
func WithMarkupEnricher(client markupClient, dailyLimit int) Option {
	return func(s *Service) {
		s.markup = client
		s.markupLimit = dailyLimit
	}
}

// markupState is the in-flight set of recipe markups of this replica.
type markupState struct {
	mu   sync.Mutex
	busy map[string]bool
}

// markupNumber finds the number tokens of a step: integers, decimals with a
// dot or a comma, and the vulgar fraction glyphs.
var markupNumber = regexp.MustCompile(`[0-9]+(?:[.,][0-9]+)?|[½⅓⅔¼¾⅛⅜⅝⅞]`)

// isMarkupLetter reports the runes words are made of.
func isMarkupLetter(r rune) bool { return unicode.IsLetter(r) }

// numbersOf returns every number token of the text, in order.
func numbersOf(text string) []string { return markupNumber.FindAllString(text, -1) }

// stripMarkupBadges removes the bracketed [...] badge segments from an
// annotated step. A nested '[' inside a badge keeps the segment open until
// the matching ']'; an unclosed '[' drops the rest of the text (the badge
// text is an insertion, never part of the step).
func stripMarkupBadges(text string) string {
	if !strings.ContainsRune(text, '[') {
		return text
	}
	var b strings.Builder
	b.Grow(len(text))
	depth := 0
	for _, r := range text {
		switch {
		case r == '[':
			depth++
		case r == ']' && depth > 0:
			depth--
		case depth == 0:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// wordsAfterNumbers returns the words that name the units, times and
// temperatures of the text: the word right after every number ("200 г",
// "15 минут"), plus one more when the first is a short unit ("200 г муки")
// or an abbreviation ("2 ст. л."). A number followed by another number (a
// range like "10–15") or by a degree sign ("180°C", covered by the degree
// check) names no words.
func wordsAfterNumbers(text string) []string {
	var out []string
	for _, m := range markupNumber.FindAllStringIndex(text, -1) {
		rest := text[m[1]:]
		i := 0
		// Skip the gap between the number and the next word.
		names := true
		for i < len(rest) {
			r, size := utf8.DecodeRuneInString(rest[i:])
			if r == '°' || unicode.IsDigit(r) {
				names = false
				break
			}
			if isMarkupLetter(r) {
				break
			}
			i += size
		}
		if !names {
			continue
		}
		for taken := 0; taken < 2; taken++ {
			for i < len(rest) {
				r, size := utf8.DecodeRuneInString(rest[i:])
				if isMarkupLetter(r) {
					break
				}
				i += size
			}
			start := i
			for i < len(rest) {
				r, size := utf8.DecodeRuneInString(rest[i:])
				if !isMarkupLetter(r) {
					break
				}
				i += size
			}
			if start == i {
				break
			}
			word := strings.ToLower(rest[start:i])
			if utf8.RuneCountInString(word) > 15 {
				break
			}
			out = append(out, word)
			if taken > 0 {
				break
			}
			// The second word counts only as the name of a short unit or
			// an abbreviation: anything longer ends the quantity ("15
			// минут на медленном" names only "минут").
			if utf8.RuneCountInString(word) > 3 {
				break
			}
			i = skipWordGap(rest, i)
			if i < 0 {
				break
			}
		}
	}
	return out
}

// skipWordGap moves past the gap between the two words of an abbreviated
// unit ("ст. л."). It returns -1 when the next word starts another quantity.
func skipWordGap(rest string, i int) int {
	for i < len(rest) {
		r, size := utf8.DecodeRuneInString(rest[i:])
		if unicode.IsDigit(r) {
			return -1
		}
		if isMarkupLetter(r) {
			return i
		}
		i += size
	}
	return -1
}

// markupPrompt builds the chat request for one recipe: the numbered
// ingredient lines and the numbered steps.
func markupPrompt(lines []db.FoodRecipeCardLinesRow, steps []db.FoodRecipeCardStepsRow) agent.ChatRequest {
	var ingredients, texts strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&ingredients, "%d: %s\n", l.Pos, l.Raw)
	}
	for _, st := range steps {
		fmt.Fprintf(&texts, "%d: %s\n", st.Pos, st.Text)
	}
	temp := 0.0
	return agent.ChatRequest{
		Model:    "",
		JSONMode: true,
		Messages: []agent.Message{
			{Role: "system", Content: "You annotate cooking steps with ingredient quantities and timers. Answer with a single JSON object only."},
			{Role: "user", Content: "Recipe ingredients (position: line):\n" + ingredients.String() +
				"\nRecipe steps (position: text):\n" + texts.String() +
				"\nFor every step return {\"pos\", \"text_annotated\", \"refs\", \"timers\"}." +
				" text_annotated keeps the step meaning and order; every number, unit, time and temperature of the step stays in it verbatim (do not rephrase quantities)." +
				" refs lists the ingredient quantities the step uses: {\"ingredient_pos\" (a position from the ingredient list), \"share\" (the share of that line used here, 0 < share <= 1; the shares of one ingredient across all steps sum to at most 1), \"span\" ([start, end) of the badge text in text_annotated, in Unicode code points)}." +
				" timers lists the cooking times named by the step: {\"seconds\", \"span\" ([start, end) in text_annotated, in Unicode code points)}." +
				" A step that uses no ingredient has refs []; a step that names no time has timers []." +
				" Answer schema: {\"steps\": [{\"pos\": <step position>, \"text_annotated\": string, \"refs\": [...], \"timers\": [...]}]}."},
		},
		Temperature: &temp,
	}
}

// markupAnswer is the raw LLM answer: one entry per recipe step.
type markupAnswer struct {
	Steps []struct {
		Pos           int32  `json:"pos"`
		TextAnnotated string `json:"text_annotated"`
		Refs          []struct {
			IngredientPos int     `json:"ingredient_pos"`
			Share         float64 `json:"share"`
			Span          [2]int  `json:"span"`
		} `json:"refs"`
		Timers []struct {
			Seconds int    `json:"seconds"`
			Span    [2]int `json:"span"`
		} `json:"timers"`
	} `json:"steps"`
}

// parseMarkupAnswer decodes the chat answer: the content must be one JSON
// object with the steps.
func parseMarkupAnswer(content string) (markupAnswer, error) {
	var out markupAnswer
	dec := json.NewDecoder(strings.NewReader(content))
	if err := dec.Decode(&out); err != nil {
		return markupAnswer{}, fmt.Errorf("food: markup answer is not JSON")
	}
	return out, nil
}

// validateMarkup checks the decoded answer against DESIGN §3. It reports the
// positions and the counts only, never the texts.
func validateMarkup(lines []db.FoodRecipeCardLinesRow, steps []db.FoodRecipeCardStepsRow, answer markupAnswer) ([]MarkedStep, error) {
	known := make(map[int32]bool, len(lines))
	for _, l := range lines {
		known[l.Pos] = true
	}
	if len(answer.Steps) != len(steps) {
		return nil, fmt.Errorf("food: markup covers %d of %d steps", len(answer.Steps), len(steps))
	}
	shares := make(map[int32]float64, len(lines))
	out := make([]MarkedStep, 0, len(steps))
	for i, st := range steps {
		got := answer.Steps[i]
		if got.Pos != st.Pos {
			return nil, fmt.Errorf("food: markup step %d has pos %d", i, got.Pos)
		}
		annotated := got.TextAnnotated
		if strings.TrimSpace(annotated) == "" {
			return nil, fmt.Errorf("food: markup step %d is empty", st.Pos)
		}
		origLen := utf8.RuneCountInString(st.Text)
		annLen := utf8.RuneCountInString(annotated)
		strippedLen := utf8.RuneCountInString(stripMarkupBadges(annotated))
		if origLen > 0 && (float64(strippedLen) < markupMinRatio*float64(origLen) || float64(strippedLen) > markupMaxRatio*float64(origLen)) {
			return nil, fmt.Errorf("food: markup step %d length %d outside %.1f-%.1f of %d",
				st.Pos, strippedLen, markupMinRatio, markupMaxRatio, origLen)
		}
		lower := strings.ToLower(annotated)
		for _, n := range numbersOf(st.Text) {
			if !strings.Contains(annotated, n) {
				return nil, fmt.Errorf("food: markup step %d lost number %q", st.Pos, n)
			}
		}
		if strings.ContainsRune(st.Text, '°') && !strings.ContainsRune(annotated, '°') {
			return nil, fmt.Errorf("food: markup step %d lost the temperature", st.Pos)
		}
		for _, w := range wordsAfterNumbers(st.Text) {
			if !strings.Contains(lower, w) {
				return nil, fmt.Errorf("food: markup step %d lost %q", st.Pos, w)
			}
		}
		marked := MarkedStep{Pos: st.Pos, TextAnnotated: annotated}
		for _, r := range got.Refs {
			if !known[int32(r.IngredientPos)] {
				return nil, fmt.Errorf("food: markup step %d names unknown ingredient %d", st.Pos, r.IngredientPos)
			}
			if math.IsNaN(r.Share) || r.Share <= 0 || r.Share > 1 {
				return nil, fmt.Errorf("food: markup step %d has share %v", st.Pos, r.Share)
			}
			if r.Span[0] < 0 || r.Span[1] < r.Span[0] || r.Span[1] > annLen {
				return nil, fmt.Errorf("food: markup step %d has span %v", st.Pos, r.Span)
			}
			pos := int32(r.IngredientPos)
			shares[pos] += r.Share
			if shares[pos] > 1+1e-9 {
				return nil, fmt.Errorf("food: markup shares of ingredient %d exceed 1", pos)
			}
			marked.Refs = append(marked.Refs, StepRef{IngredientPos: r.IngredientPos, Share: r.Share, Span: r.Span})
		}
		for _, t := range got.Timers {
			if t.Seconds <= 0 || t.Seconds > markupMaxTimer {
				return nil, fmt.Errorf("food: markup step %d has timer %d s", st.Pos, t.Seconds)
			}
			if t.Span[0] < 0 || t.Span[1] < t.Span[0] || t.Span[1] > annLen {
				return nil, fmt.Errorf("food: markup step %d has timer span %v", st.Pos, t.Span)
			}
			marked.Timers = append(marked.Timers, StepTimer{Seconds: t.Seconds, Span: t.Span})
		}
		out = append(out, marked)
	}
	return out, nil
}

// markupTextSteps keeps only the steps that have text to annotate.
func markupTextSteps(steps []db.FoodRecipeCardStepsRow) []db.FoodRecipeCardStepsRow {
	out := make([]db.FoodRecipeCardStepsRow, 0, len(steps))
	for _, st := range steps {
		if strings.TrimSpace(st.Text) != "" {
			out = append(out, st)
		}
	}
	return out
}

// markupDayStart is the UTC midnight the daily counter counts from.
func markupDayStart(now time.Time) time.Time {
	utc := now.UTC()
	return time.Date(utc.Year(), utc.Month(), utc.Day(), 0, 0, 0, 0, time.UTC)
}

// markupLockKey is the advisory lock key of one recipe: the FNV-1a hash of
// its id within the food lock class.
func markupLockKey(recipeID pgtype.UUID) int32 {
	h := fnv.New32a()
	_, _ = h.Write(recipeID.Bytes[:])
	return int32(h.Sum32())
}

// triggerMarkup starts the background markup of a recipe put in the plan. It
// never blocks the request and never calls the LLM synchronously.
func (s *Service) triggerMarkup(recipeID pgtype.UUID) {
	if s.markup == nil || !s.markup.Configured() {
		return
	}
	if !recipeID.Valid {
		return
	}
	s.triggerMarkupMany([]pgtype.UUID{recipeID})
}

// triggerMarkupIDs starts the background markup of the recipes placed by a
// batch write (week generation, an applied proposal). Duplicates and invalid
// ids are skipped.
func (s *Service) triggerMarkupIDs(ids []string) {
	if s.markup == nil || !s.markup.Configured() {
		return
	}
	seen := map[pgtype.UUID]bool{}
	var out []pgtype.UUID
	for _, id := range ids {
		rid, err := workspace.ParseID(id)
		if err != nil || !rid.Valid || seen[rid] {
			continue
		}
		seen[rid] = true
		out = append(out, rid)
	}
	s.triggerMarkupMany(out)
}

// triggerMarkupMany marks up the recipes one after another in a single
// background goroutine, so a generated week does not fire a burst of
// parallel LLM calls.
func (s *Service) triggerMarkupMany(ids []pgtype.UUID) {
	if len(ids) == 0 {
		return
	}
	go func() {
		ctx := context.Background()
		for _, rid := range ids {
			if err := s.enrichRecipeSteps(ctx, rid); err != nil && !errors.Is(err, context.Canceled) {
				slog.WarnContext(ctx, "food markup failed", slog.String("error", err.Error()))
			}
		}
	}()
}

// enrichRecipeSteps marks up one recipe: single-flight, daily limit, LLM,
// validation, one write. An invalid answer or any failure leaves the recipe
// as it is; the next trigger retries.
func (s *Service) enrichRecipeSteps(ctx context.Context, recipeID pgtype.UUID) error {
	if s.markup == nil || !s.markup.Configured() {
		return nil
	}
	if s.markupLimit <= 0 {
		return nil
	}
	s.markupFlight.mu.Lock()
	if s.markupFlight.busy == nil {
		s.markupFlight.busy = map[string]bool{}
	}
	key := string(recipeID.Bytes[:])
	if s.markupFlight.busy[key] {
		s.markupFlight.mu.Unlock()
		return nil
	}
	s.markupFlight.busy[key] = true
	s.markupFlight.mu.Unlock()
	defer func() {
		s.markupFlight.mu.Lock()
		delete(s.markupFlight.busy, key)
		s.markupFlight.mu.Unlock()
	}()

	release, ok, err := s.st.TryAdvisoryLock(ctx, LockClassFood, lockKeyMarkup^markupLockKey(recipeID))
	if err != nil {
		return fmt.Errorf("take markup lock: %w", err)
	}
	if !ok {
		return nil
	}
	defer release()

	q := s.st.Queries()
	row, err := q.FoodMarkupRecipe(ctx, recipeID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read markup state: %w", err)
	}
	if row.StepsAnnotatedAt.Valid {
		return nil
	}
	if n, err := q.FoodMarkupDayCount(ctx, pgtype.Timestamptz{Time: markupDayStart(s.now()), Valid: true}); err != nil {
		return fmt.Errorf("count marked up recipes: %w", err)
	} else if n >= int64(s.markupLimit) {
		// The limit ran out: the markup waits for the next trigger,
		// tomorrow the counter starts over.
		return nil
	}
	lines, err := q.FoodRecipeCardLines(ctx, recipeID)
	if err != nil {
		return fmt.Errorf("read ingredient lines: %w", err)
	}
	steps, err := q.FoodRecipeCardSteps(ctx, recipeID)
	if err != nil {
		return fmt.Errorf("read steps: %w", err)
	}
	// Photo-only steps (empty text, kept for their photo by the importer)
	// carry no text to annotate: excluding them keeps one empty step from
	// failing the markup of the whole recipe.
	steps = markupTextSteps(steps)
	if len(steps) == 0 {
		return s.writeMarkup(ctx, recipeID, nil)
	}
	resp, err := s.markup.Complete(ctx, markupPrompt(lines, steps))
	if err != nil {
		return fmt.Errorf("markup call: %w", err)
	}
	// Markup is a one-shot call per recipe: delete its Hermes thread so the
	// profile does not accumulate a session per marked-up recipe.
	defer deleteAgentSession(ctx, s.markup, resp.SessionID)
	answer, err := parseMarkupAnswer(resp.Content)
	if err != nil {
		return err
	}
	marked, err := validateMarkup(lines, steps, answer)
	if err != nil {
		return err
	}
	return s.writeMarkup(ctx, recipeID, marked)
}

// writeMarkup stores the validated markup in one transaction: every step row
// first, then the annotated stamp. It re-checks the daily limit inside the
// transaction, so concurrent markups cannot overshoot it far.
func (s *Service) writeMarkup(ctx context.Context, recipeID pgtype.UUID, marked []MarkedStep) error {
	return s.st.InTx(ctx, func(q *db.Queries) error {
		n, err := q.FoodMarkupDayCount(ctx, pgtype.Timestamptz{Time: markupDayStart(s.now()), Valid: true})
		if err != nil {
			return fmt.Errorf("count marked up recipes: %w", err)
		}
		if n >= int64(s.markupLimit) {
			return nil
		}
		for _, m := range marked {
			refs, err := json.Marshal(markupRefsJSON(m.Refs))
			if err != nil {
				return fmt.Errorf("encode refs: %w", err)
			}
			timers, err := json.Marshal(markupTimersJSON(m.Timers))
			if err != nil {
				return fmt.Errorf("encode timers: %w", err)
			}
			annotated := m.TextAnnotated
			if err := q.FoodSaveStepMarkup(ctx, db.FoodSaveStepMarkupParams{
				RecipeID: recipeID, Pos: m.Pos, TextAnnotated: &annotated,
				Refs: refs, Timers: timers,
			}); err != nil {
				return fmt.Errorf("save step markup: %w", err)
			}
		}
		if err := q.FoodMarkRecipeAnnotated(ctx, recipeID); err != nil {
			return fmt.Errorf("stamp recipe annotated: %w", err)
		}
		return nil
	})
}

// markupRefsJSON renders the refs in the stored shape
// [{ingredient_pos, share, span}].
func markupRefsJSON(refs []StepRef) []map[string]any {
	out := make([]map[string]any, 0, len(refs))
	for _, r := range refs {
		out = append(out, map[string]any{
			"ingredient_pos": r.IngredientPos, "share": r.Share, "span": []int{r.Span[0], r.Span[1]},
		})
	}
	return out
}

// markupTimersJSON renders the timers in the stored shape
// [{seconds, span}].
func markupTimersJSON(timers []StepTimer) []map[string]any {
	out := make([]map[string]any, 0, len(timers))
	for _, t := range timers {
		out = append(out, map[string]any{
			"seconds": t.Seconds, "span": []int{t.Span[0], t.Span[1]},
		})
	}
	return out
}

// decodeStepRefs reads the stored refs of a card step. Stored markup passed
// validation on write; when it still does not decode the badges stay hidden
// and the recipe shows as written.
func decodeStepRefs(raw []byte) []StepRef {
	if len(raw) == 0 {
		return nil
	}
	var in []struct {
		IngredientPos int     `json:"ingredient_pos"`
		Share         float64 `json:"share"`
		Span          [2]int  `json:"span"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil
	}
	out := make([]StepRef, 0, len(in))
	for _, r := range in {
		out = append(out, StepRef{IngredientPos: r.IngredientPos, Share: r.Share, Span: r.Span})
	}
	return out
}

// decodeStepTimers reads the stored timers of a card step, hiding the badges
// when the stored value does not decode.
func decodeStepTimers(raw []byte) []StepTimer {
	if len(raw) == 0 {
		return nil
	}
	var in []struct {
		Seconds int    `json:"seconds"`
		Span    [2]int `json:"span"`
	}
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil
	}
	out := make([]StepTimer, 0, len(in))
	for _, t := range in {
		out = append(out, StepTimer{Seconds: t.Seconds, Span: t.Span})
	}
	return out
}

// clearStepMarkup drops the step markup of an own recipe whose content
// changed, next to the steps_annotated_at reset of the recipe update.
func clearStepMarkup(ctx context.Context, q *db.Queries, recipeID pgtype.UUID) error {
	if err := q.FoodClearStepMarkup(ctx, recipeID); err != nil {
		return fmt.Errorf("clear step markup: %w", err)
	}
	return nil
}

package food

import (
	"context"
	"log/slog"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/urlimport"
	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// A failed URL import is logged with its cause and then handed to the agent
// (Hermes) in the background: it reads the cause and the start of the page text
// and says in a few lines why the import failed and what to change. The answer
// is stored next to the job (food_recipe_imports.analysis) and logged, so a
// developer can review failures without reproducing them.
const (
	importAnalysisTimeout   = 2 * time.Minute
	importAnalysisPageRunes = 6000
	importAnalysisMaxRunes  = 2000
	importAnalysisPerHour   = 20
)

const importAnalysisPrompt = `You diagnose failures of a recipe-from-URL importer. The importer fetches a page, reads schema.org/Recipe markup, falls back to an LLM that extracts the recipe from the cleaned page text, then matches ingredients.
You get the URL, the step that failed, the technical cause, whether the page had recipe markup and the start of the cleaned page text.
Answer in at most 8 short lines of plain text: (1) the most likely root cause, (2) whether it is the site (paywall, bot protection, script-rendered page, not a recipe), the page text or our code, (3) one concrete change that would make this URL import. No preamble.`

// draftGaps names what an incomplete draft is missing.
func draftGaps(d urlimport.Draft) string {
	switch {
	case strings.TrimSpace(d.Title) == "" && len(d.Ingredients) == 0:
		return "no title and no ingredient lines"
	case strings.TrimSpace(d.Title) == "":
		return "no title"
	default:
		return "no ingredient lines"
	}
}

// allowImportAnalysis keeps the background calls to the agent bounded.
func (s *Service) allowImportAnalysis() bool {
	s.importAnalysisMu.Lock()
	defer s.importAnalysisMu.Unlock()
	cut := s.now().Add(-time.Hour)
	kept := s.importAnalysisAt[:0]
	for _, t := range s.importAnalysisAt {
		if t.After(cut) {
			kept = append(kept, t)
		}
	}
	s.importAnalysisAt = kept
	if len(kept) >= importAnalysisPerHour {
		return false
	}
	s.importAnalysisAt = append(s.importAnalysisAt, s.now())
	return true
}

// scheduleImportAnalysis asks the agent in a goroutine why the import failed.
// Without a configured agent, or beyond the hourly cap, it does nothing.
func (s *Service) scheduleImportAnalysis(jobID pgtype.UUID, url, step, detail string, hadMarkup bool, pageText string) {
	if s.importDraft == nil || !s.importDraft.Configured() || !s.allowImportAnalysis() {
		return
	}
	s.widgetSync.Add(1)
	go func() {
		defer s.widgetSync.Done()
		ctx, cancel := context.WithTimeout(context.Background(), importAnalysisTimeout)
		defer cancel()
		text := []rune(pageText)
		if len(text) > importAnalysisPageRunes {
			text = text[:importAnalysisPageRunes]
		}
		var b strings.Builder
		b.WriteString("URL: " + url + "\nFailed step: " + step + "\nCause: " + detail + "\n")
		if hadMarkup {
			b.WriteString("Page had recipe markup: yes\n")
		} else {
			b.WriteString("Page had recipe markup: no\n")
		}
		b.WriteString("Page text (start):\n" + string(text))
		resp, err := s.importDraft.Complete(ctx, agent.ChatRequest{Messages: []agent.Message{
			{Role: "system", Content: importAnalysisPrompt},
			{Role: "user", Content: b.String()},
		}})
		if err != nil {
			slog.Warn("food url import: analysis failed", slog.String("error", errKind(err)))
			return
		}
		deleteAgentSession(ctx, s.importDraft, resp.SessionID)
		answer := []rune(strings.TrimSpace(resp.Content))
		if len(answer) > importAnalysisMaxRunes {
			answer = answer[:importAnalysisMaxRunes]
		}
		if len(answer) == 0 {
			return
		}
		if err := s.st.Queries().SetFoodRecipeImportAnalysis(ctx, db.SetFoodRecipeImportAnalysisParams{
			ID: jobID, Analysis: string(answer),
		}); err != nil {
			slog.Warn("food url import: store analysis failed", slog.String("error", errKind(err)))
		}
		slog.Warn("food url import analysis", slog.String("url", url), slog.String("step", step),
			slog.String("analysis", string(answer)))
	}()
}

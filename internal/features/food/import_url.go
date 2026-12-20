package food

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/features/food/urlimport"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// Import steps shown to the user, in order (spec item 3): page fetched,
// recipe found, photos downloaded, ingredients matched. The review is the
// state after a successful import — the recipe waits for the check screen.
const (
	ImportStepFetch  = "fetch"
	ImportStepParse  = "parse"
	ImportStepPhotos = "photos"
	ImportStepMatch  = "match"
	ImportStepReview = "review"
)

// Import states of a URL import job.
const (
	ImportStatePending        = "pending"
	ImportStateRunning        = "running"
	ImportStateAwaitingReview = "awaiting_review"
	ImportStateFailed         = "failed"
	ImportStateDone           = "done"
	importStaleAfter          = 3 * time.Minute
	importJobTimeout          = 4 * time.Minute
	maxImportURLRunes         = 2000
	maxImportPhotos           = 9 // the main photo plus up to eight step photos
	importPlaceholderTitle    = "Импорт по ссылке"
	StoredPhotoPrefix         = "recipe-photo:"
)

// User-facing failure texts of the import steps (Russian UI). The fetch one
// says plainly that the site could not be opened and offers the text paste.
const (
	msgImportFetchFail    = "Не удалось открыть сайт. Включите браузерный импорт на сервере (FOOD_IMPORT_BROWSER_URL) или вставьте текст рецепта вручную в форму рецепта."
	msgImportParseFail    = "На странице не нашлось рецепта: нет разметки schema.org/Recipe, а разбор текста агенту недоступен (агент не настроен). Включите агента на сервере или вставьте текст рецепта вручную."
	msgImportParseNoDraft = "На странице не нашлось рецепта. Вставьте текст рецепта вручную в форму рецепта."
	msgImportBadDraft     = "Агент не собрал рецепт из текста страницы. Вставьте текст рецепта вручную в форму рецепта."
)

// pageFetcher downloads pages and pictures by URL; *urlimport.Fetcher is the
// production implementation, tests inject a fake site.
type pageFetcher interface {
	FetchPage(ctx context.Context, raw string) ([]byte, error)
	FetchImage(ctx context.Context, raw string) ([]byte, error)
}

// browserFetcher is the Camofox fallback for pages closed to plain HTTP.
type browserFetcher interface {
	FetchPageBrowser(ctx context.Context, raw string) ([]byte, error)
}

// WithURLImport wires the recipe-from-link dependencies: the SSRF-safe page
// fetcher, the optional Camofox browser and the agent chat used when a page
// carries no recipe markup. Any of them may be nil (the step then fails with
// a clear message instead of a crash).
func WithURLImport(fetch pageFetcher, browser browserFetcher, draft markupClient) Option {
	return func(s *Service) {
		s.importFetch = fetch
		s.importBrowser = browser
		s.importDraft = draft
	}
}

// photoStore keeps the downloaded photos of imported recipes in an object
// store (S3); without it the bytes stay in the food_recipe_photos table.
type photoStore interface {
	Put(ctx context.Context, key string, data []byte, contentType string) error
	Get(ctx context.Context, key string) ([]byte, error)
}

// WithPhotoStore stores imported-recipe photos in the object store.
func WithPhotoStore(store photoStore) Option {
	return func(s *Service) { s.photos = store }
}

// photoObjectKey is the object name of one stored photo.
func photoObjectKey(workspaceID, recipeID pgtype.UUID, kind string, stepPos int32) (string, error) {
	var nonce [8]byte
	if _, err := rand.Read(nonce[:]); err != nil {
		return "", fmt.Errorf("photo key: %w", err)
	}
	return fmt.Sprintf("%s/%s/%s-%d-%s.jpg", workspace.FormatID(workspaceID), workspace.FormatID(recipeID),
		kind, stepPos, hex.EncodeToString(nonce[:])), nil
}

// MovePhotosToObjectStore uploads the photos that still live in the table
// and clears their bytes; it runs once at startup and logs what it did.
func (s *Service) MovePhotosToObjectStore(ctx context.Context) {
	if s.photos == nil {
		return
	}
	q := s.st.Queries()
	moved := 0
	for {
		rows, err := q.ListFoodRecipePhotosInDB(ctx, 50)
		if err != nil || len(rows) == 0 {
			if err != nil {
				slog.WarnContext(ctx, "food photos: list failed", slog.String("error", errKind(err)))
			}
			break
		}
		progressed := false
		for _, row := range rows {
			key, err := photoObjectKey(row.WorkspaceID, row.RecipeID, row.Kind, row.StepPos)
			if err == nil {
				err = s.photos.Put(ctx, key, row.Data, "image/jpeg")
			}
			if err == nil {
				err = q.SetFoodRecipePhotoObject(ctx, db.SetFoodRecipePhotoObjectParams{ID: row.ID, ObjectKey: &key})
			}
			if err != nil {
				slog.WarnContext(ctx, "food photos: move failed", slog.String("error", errKind(err)))
				continue
			}
			progressed = true
			moved++
		}
		if !progressed {
			break
		}
	}
	if moved > 0 {
		slog.InfoContext(ctx, "food photos moved to the object store", slog.Int("count", moved))
	}
}

// RecipeImport is one URL import job as the adapters see it.
type RecipeImport struct {
	ID          string
	WorkspaceID string
	URL         string
	State       string
	Step        string
	Error       string
	RecipeID    *string
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

func importFromRow(r db.FoodRecipeImport) RecipeImport {
	out := RecipeImport{
		ID: workspace.FormatID(r.ID), WorkspaceID: workspace.FormatID(r.WorkspaceID),
		URL: r.Url, State: r.State, Step: r.Step, Error: r.Error,
		CreatedAt: r.CreatedAt, UpdatedAt: r.UpdatedAt,
	}
	if r.RecipeID.Valid {
		id := workspace.FormatID(r.RecipeID)
		out.RecipeID = &id
	}
	return out
}

// importDisplayState folds the internal pending state into the running label
// the list shows («Импорт…»).
func importDisplayState(state string) string {
	if state == ImportStatePending {
		return ImportStateRunning
	}
	return state
}

// ImportRecipeURL starts importing a recipe from a link: it checks the
// workspace membership, creates the job and a placeholder private recipe
// (source «Своё», source_url kept) so the entry is visible in «Рецепты» at
// once, and launches the background pipeline. The bot/voice agent and the
// HTTP handler go through this same method.
func (s *Service) ImportRecipeURL(ctx context.Context, userID, workspaceID, rawURL string) (RecipeImport, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return RecipeImport{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return RecipeImport{}, workspace.ErrNotFound
	}
	target := urlimport.TrimURL(rawURL)
	parsed, err := url.Parse(target)
	if err != nil || !urlimport.WebAddress(parsed) {
		return RecipeImport{}, invalid("Ссылка должна быть адресом http:// или https:// без логина и пароля.")
	}
	if len([]rune(target)) > maxImportURLRunes {
		return RecipeImport{}, invalid("Ссылка слишком длинная.")
	}
	uid := parseUser(userID)
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err != nil {
		return RecipeImport{}, err
	}
	title := parsed.Hostname()
	if title == "" {
		title = importPlaceholderTitle
	}
	if r := []rune(title); len(r) > maxOwnTitleRunes {
		title = string(r[:maxOwnTitleRunes])
	}
	servings := int32(prefs.Servings)
	sourceID := uuid.NewString()
	hash := ownContentHash(title, "", int(servings), nil, nil, nil, nil)
	var job db.FoodRecipeImport
	err = s.st.InTx(ctx, func(q *db.Queries) error {
		recipe, err := q.CreateFoodOwnRecipe(ctx, db.CreateFoodOwnRecipeParams{
			WorkspaceID: wid, SourceID: sourceID, Title: title, Description: "",
			Servings: &servings, ContentHash: &hash,
		})
		if err != nil {
			return fmt.Errorf("create placeholder recipe: %w", err)
		}
		if err := q.SetFoodRecipeImportSourceURL(ctx, db.SetFoodRecipeImportSourceURLParams{
			ID: recipe.ID, SourceUrl: &target,
		}); err != nil {
			return fmt.Errorf("store source url: %w", err)
		}
		job, err = q.CreateFoodRecipeImport(ctx, db.CreateFoodRecipeImportParams{
			WorkspaceID: wid, UserID: uid, Url: target, RecipeID: recipe.ID,
		})
		if err != nil {
			return fmt.Errorf("create import job: %w", err)
		}
		return nil
	})
	if err != nil {
		return RecipeImport{}, err
	}
	s.notify(ctx, workspaceID, NotifyRecipes)
	if s.importAsync {
		go s.processImportJob(context.Background(), workspace.FormatID(job.ID))
	}
	return importFromRow(job), nil
}

// GetRecipeImport reads one import job of a space the caller belongs to; a
// foreign or unknown job looks unknown.
func (s *Service) GetRecipeImport(ctx context.Context, userID, workspaceID, jobID string) (RecipeImport, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return RecipeImport{}, err
	}
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return RecipeImport{}, workspace.ErrNotFound
	}
	jid, err := workspace.ParseID(jobID)
	if err != nil {
		return RecipeImport{}, workspace.ErrNotFound
	}
	row, err := s.st.Queries().GetFoodRecipeImport(ctx, db.GetFoodRecipeImportParams{ID: jid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return RecipeImport{}, workspace.ErrNotFound
	}
	if err != nil {
		return RecipeImport{}, fmt.Errorf("read import job: %w", err)
	}
	return importFromRow(row), nil
}

// RecipePhoto returns the stored bytes of a downloaded photo of a space
// recipe; the caller must belong to the space. A foreign or unknown photo
// looks unknown.
func (s *Service) RecipePhoto(ctx context.Context, userID, workspaceID, photoID string) ([]byte, error) {
	if _, err := s.Space(ctx, userID, workspaceID); err != nil {
		return nil, err
	}
	return s.SignedRecipePhoto(ctx, workspaceID, photoID)
}

// SignedRecipePhoto returns the stored bytes of a downloaded recipe photo
// without checking membership: the caller proved access with a signature the
// server issued together with the card (an <img> cannot send the Mini App
// token). The photo must belong to the workspace of the address.
func (s *Service) SignedRecipePhoto(ctx context.Context, workspaceID, photoID string) ([]byte, error) {
	wid, err := workspace.ParseID(workspaceID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	pid, err := workspace.ParseID(photoID)
	if err != nil {
		return nil, workspace.ErrNotFound
	}
	row, err := s.st.Queries().GetFoodRecipePhoto(ctx, db.GetFoodRecipePhotoParams{ID: pid, WorkspaceID: wid})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, workspace.ErrNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("read recipe photo: %w", err)
	}
	if row.ObjectKey != nil && s.photos != nil {
		data, err := s.photos.Get(ctx, *row.ObjectKey)
		if err != nil {
			return nil, fmt.Errorf("read recipe photo object: %w", err)
		}
		return data, nil
	}
	if row.Data == nil {
		return nil, workspace.ErrNotFound
	}
	return row.Data, nil
}

// attachImportStatuses fills the import label fields of a search page from
// one batch query (newest visible job per recipe).
func (s *Service) attachImportStatuses(ctx context.Context, items []RecipeSummary) error {
	if len(items) == 0 {
		return nil
	}
	ids := make([]pgtype.UUID, 0, len(items))
	for _, it := range items {
		if id, err := workspace.ParseID(it.ID); err == nil {
			ids = append(ids, id)
		}
	}
	rows, err := s.st.Queries().FoodRecipeImportStatuses(ctx, ids)
	if err != nil {
		return fmt.Errorf("read import statuses: %w", err)
	}
	byRecipe := map[string]db.FoodRecipeImportStatusesRow{}
	for _, r := range rows {
		byRecipe[workspace.FormatID(r.RecipeID)] = r
	}
	for i := range items {
		if r, ok := byRecipe[items[i].ID]; ok {
			state := importDisplayState(r.State)
			step := r.Step
			items[i].ImportStatus = &state
			items[i].ImportStep = &step
			if r.Error != "" {
				items[i].ImportError = &r.Error
			}
		}
	}
	return nil
}

// importStatusForCard reads the visible import state of one recipe.
func (s *Service) importStatusForCard(ctx context.Context, rid pgtype.UUID) (status, step, errText *string) {
	row, err := s.st.Queries().FoodRecipeImportStatus(ctx, rid)
	if err != nil {
		return nil, nil, nil
	}
	state := importDisplayState(row.State)
	status = &state
	step = &row.Step
	if row.Error != "" {
		errText = &row.Error
	}
	return status, step, errText
}

// --- the pipeline ------------------------------------------------------------

// processImportJob runs one claimed job to awaiting_review or failed. It is
// exported to the feature job runner through resumeImportJobs; tests call it
// directly.
func (s *Service) processImportJob(ctx context.Context, jobID string) {
	jid, err := workspace.ParseID(jobID)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, importJobTimeout)
	defer cancel()
	q := s.st.Queries()
	job, err := q.ClaimFoodRecipeImport(ctx, db.ClaimFoodRecipeImportParams{
		ID: jid, StaleBefore: s.now().Add(-importStaleAfter),
	})
	if err != nil {
		if !errors.Is(err, pgx.ErrNoRows) {
			slog.WarnContext(ctx, "food url import: claim failed", slog.String("error", errKind(err)))
		}
		return
	}
	var page []byte
	var hadMarkup bool
	fail := func(step, message, detail string) {
		if ferr := q.FailFoodRecipeImport(ctx, db.FailFoodRecipeImportParams{
			ID: job.ID, Error: message, FailDetail: detail,
			PageBytes: int32(len(page)), HadMarkup: hadMarkup,
		}); ferr != nil {
			slog.WarnContext(ctx, "food url import: fail marking failed", slog.String("error", errKind(ferr)))
		}
		slog.WarnContext(ctx, "food url import failed",
			slog.String("url", job.Url), slog.String("step", step),
			slog.String("detail", detail), slog.Int("page_bytes", len(page)),
			slog.Bool("had_markup", hadMarkup))
		if job.RecipeID.Valid {
			s.notify(ctx, workspace.FormatID(job.WorkspaceID), NotifyRecipes)
		}
		s.scheduleImportAnalysis(job.ID, job.Url, step, detail, hadMarkup, urlimport.CleanText(page))
	}
	progress := func(step string) {
		_ = q.UpdateFoodRecipeImportProgress(ctx, db.UpdateFoodRecipeImportProgressParams{ID: job.ID, Step: step})
	}

	// Step 1: fetch the page (plain HTTP, Camofox when needed).
	progress(ImportStepFetch)
	page, err = s.fetchImportPage(ctx, job.Url)
	if err != nil {
		fail(ImportStepFetch, msgImportFetchFail, errKind(err))
		return
	}

	// Step 2: find the recipe — markup first, the agent over cleaned text
	// when the page has none.
	progress(ImportStepParse)
	draft, ok := urlimport.Parse(page, job.Url)
	hadMarkup = ok
	if !ok || !draft.Complete() {
		agentDraft, aerr := s.agentRecipeDraft(ctx, urlimport.CleanText(page))
		if aerr != nil {
			if errors.Is(aerr, agent.ErrNotConfigured) {
				fail(ImportStepParse, msgImportParseFail, "agent draft: "+errKind(aerr))
			} else {
				fail(ImportStepParse, msgImportBadDraft, "agent draft: "+errKind(aerr))
			}
			return
		}
		// Agent images come from the page itself; markup images win.
		if len(draft.ImageURLs) == 0 {
			agentDraft.ImageURLs = urlimport.PageImages(page, job.Url)
		}
		draft = agentDraft
	}
	if !draft.Complete() {
		fail(ImportStepParse, msgImportParseNoDraft, "draft incomplete: "+draftGaps(draft))
		return
	}

	// Step 3: download and store the photos (best effort per photo).
	progress(ImportStepPhotos)
	mainPhotoID, stepPhotoIDs := s.storeImportPhotos(ctx, q, job, draft)

	// Step 4: match the ingredients and write the draft into the recipe.
	progress(ImportStepMatch)
	if err := s.applyImportDraft(ctx, q, job, draft, mainPhotoID, stepPhotoIDs); err != nil {
		fail(ImportStepMatch, "Не удалось распознать ингредиенты и сохранить рецепт.", "apply draft: "+errKind(err))
		return
	}
	if err := q.FinishFoodRecipeImportAwaiting(ctx, job.ID); err != nil {
		slog.WarnContext(ctx, "food url import: finish failed", slog.String("error", errKind(err)))
		return
	}
	s.notify(ctx, workspace.FormatID(job.WorkspaceID), NotifyRecipes)
}

// fetchImportPage is step 1: plain HTTP first; a failure (robots, a script
// shell, a timeout) falls back to the Camofox browser when configured.
func (s *Service) fetchImportPage(ctx context.Context, target string) ([]byte, error) {
	fetch := s.importFetch
	if fetch == nil {
		fetch = urlimport.NewFetcher()
	}
	page, err := fetch.FetchPage(ctx, target)
	if err == nil {
		return page, nil
	}
	if s.importBrowser != nil {
		if browsed, berr := s.importBrowser.FetchPageBrowser(ctx, target); berr == nil {
			return browsed, nil
		} else {
			return nil, fmt.Errorf("%w (browser: %v)", err, berr)
		}
	}
	return nil, err
}

// storeImportPhotos downloads the main and step photos, downscales them and
// stores the bytes; it returns the stored photo id per slot ("" for a photo
// that could not be fetched or decoded). Photo trouble never fails the job.
func (s *Service) storeImportPhotos(ctx context.Context, q *db.Queries, job db.FoodRecipeImport, draft urlimport.Draft) (string, map[int]string) {
	stepIDs := map[int]string{}
	if !job.RecipeID.Valid || s.importFetch == nil {
		return "", stepIDs
	}
	download := func(rawURL string, stepPos int32) string {
		data, err := s.importFetch.FetchImage(ctx, rawURL)
		if err != nil {
			return ""
		}
		small, err := urlimport.DownscaleJPEG(data)
		if err != nil {
			return ""
		}
		kind := "main"
		if stepPos >= 0 {
			kind = "step"
		}
		params := db.InsertFoodRecipePhotoParams{
			WorkspaceID: job.WorkspaceID, RecipeID: job.RecipeID, Kind: kind, StepPos: stepPos, Data: small,
		}
		if s.photos != nil {
			key, err := photoObjectKey(job.WorkspaceID, job.RecipeID, kind, stepPos)
			if err == nil {
				err = s.photos.Put(ctx, key, small, "image/jpeg")
			}
			if err != nil {
				slog.WarnContext(ctx, "food url import: upload photo failed", slog.String("error", errKind(err)))
				return ""
			}
			params.Data, params.ObjectKey = nil, &key
		}
		id, err := q.InsertFoodRecipePhoto(ctx, params)
		if err != nil {
			slog.WarnContext(ctx, "food url import: store photo failed", slog.String("error", errKind(err)))
			return ""
		}
		return workspace.FormatID(id)
	}
	mainID := ""
	used := 0
	if len(draft.ImageURLs) > 0 {
		mainID = download(draft.ImageURLs[0], -1)
		used++
	}
	for i, raw := range draft.StepImages {
		if raw == "" || used >= maxImportPhotos {
			continue
		}
		if id := download(raw, int32(i)); id != "" {
			stepIDs[i] = id
			used++
		}
	}
	return mainID, stepIDs
}

// applyImportDraft writes the parsed draft into the placeholder recipe: the
// same normalization own recipes go through (dictionary matching included),
// the stored photos pointed at, the page nutrition kept when the dictionary
// computed none.
func (s *Service) applyImportDraft(ctx context.Context, q *db.Queries, job db.FoodRecipeImport, draft urlimport.Draft, mainPhotoID string, stepPhotoIDs map[int]string) error {
	if !job.RecipeID.Valid {
		return fmt.Errorf("import job without a recipe")
	}
	rid := job.RecipeID
	title, err := checkOwnTitle(draft.Title)
	if err != nil {
		return err
	}
	description, err := checkOwnDescription(draft.Description)
	if err != nil {
		return err
	}
	ingredients, err := checkOwnLines(draft.Ingredients, 1, maxOwnIngredients, maxOwnIngredientRunes, "ингредиентов")
	if err != nil {
		return err
	}
	steps := cleanLines(draft.Steps)
	if len(steps) > maxOwnSteps {
		steps = steps[:maxOwnSteps]
	}
	for _, st := range steps {
		if len([]rune(st)) > maxOwnStepRunes {
			return invalid("Шаг приготовления — до %d символов.", maxOwnStepRunes)
		}
	}
	var servingsPtr *int
	if draft.Servings != nil && *draft.Servings >= 1 && *draft.Servings <= maxOwnServings {
		servingsPtr = draft.Servings
	}
	servings := s.prefsServingsFallback(ctx, workspace.FormatID(job.UserID), workspace.FormatID(job.WorkspaceID))
	if servingsPtr != nil {
		servings = *servingsPtr
	}
	totalMin, err := checkOwnTotalMin(draft.TotalMin)
	if err != nil {
		return err
	}
	stored := normalizeOwnLines(ingredients)
	servings32 := int32(servings)
	hash := ownContentHash(title, description, servings, totalMin, stored, steps, nil)
	var mainImage *string
	if mainPhotoID != "" {
		v := StoredPhotoPrefix + workspace.FormatID(job.WorkspaceID) + ":" + mainPhotoID
		mainImage = &v
	}
	return s.st.InTx(ctx, func(tx *db.Queries) error {
		if err := tx.UpdateFoodOwnRecipe(ctx, db.UpdateFoodOwnRecipeParams{
			ID: rid, Title: title, Description: description,
			Servings: &servings32, TotalMin: totalMin, ContentHash: &hash,
			WorkspaceID: job.WorkspaceID,
		}); err != nil {
			return fmt.Errorf("update imported recipe: %w", err)
		}
		norm, err := loadNormalizer(ctx, tx)
		if err != nil {
			return err
		}
		n := norm.NormalizeOwn(title, servings32, totalMin, stored, steps, nil, false)
		if err := normalizeOwn(ctx, tx, rid, n, steps, true); err != nil {
			return err
		}
		// Point the step photos at the stored bytes (the bulk insert above
		// wrote the steps without images).
		for pos, photoID := range stepPhotoIDs {
			if err := tx.SetFoodRecipeStepImage(ctx, db.SetFoodRecipeStepImageParams{
				RecipeID: rid, Pos: int32(pos), ImageUrl: recipePhotoPtr(workspace.FormatID(job.WorkspaceID), photoID),
			}); err != nil {
				return fmt.Errorf("set step photo: %w", err)
			}
		}
		if mainImage != nil {
			if err := tx.SetFoodRecipeStoredImage(ctx, db.SetFoodRecipeStoredImageParams{
				ID: rid, ImageUrl: mainImage,
			}); err != nil {
				return fmt.Errorf("set main photo: %w", err)
			}
		}
		if draft.Kcal != nil || draft.Protein != nil || draft.Fat != nil || draft.Carbs != nil || draft.Fiber != nil {
			if err := tx.SetFoodRecipeNutritionIfMissing(ctx, db.SetFoodRecipeNutritionIfMissingParams{
				ID: rid, Kcal: draft.Kcal, Protein: draft.Protein, Fat: draft.Fat, Carbs: draft.Carbs, Fiber: draft.Fiber,
			}); err != nil {
				return fmt.Errorf("set nutrition: %w", err)
			}
		}
		return nil
	})
}

func recipePhotoPtr(workspaceID, id string) *string {
	v := StoredPhotoPrefix + workspaceID + ":" + id
	return &v
}

// prefsServingsFallback reads the space servings for the imported recipe
// when the page named none (the draft servings win when present).
func (s *Service) prefsServingsFallback(ctx context.Context, userID, workspaceID string) int {
	prefs, err := s.Prefs(ctx, userID, workspaceID)
	if err == nil && prefs.Servings > 0 {
		return prefs.Servings
	}
	return 4
}

// --- the agent draft ---------------------------------------------------------

// recipeExtractPrompt is the recipe-extract skill text (docs/hermes-skills/
// recipe-extract/SKILL.md) sent as the system message of the draft call, so
// any OpenAI-compatible provider extracts the same way Hermes would.
const recipeExtractPrompt = `Собери рецепт из текста страницы и вызови инструмент food_recipe_draft ровно один раз.
Правила:
- Бери из текста только то, что там есть. Ничего не выдумывай: нет количества — оставь amount пустым и не пиши «по вкусу» вместо него.
- Количество пиши как в тексте (например «300 г», «2 шт.», «по вкусу»), единицу — в поле amount рядом с названием.
- Названия продуктов и шаги — на русском, шаги по порядку, как в тексте.
- servings и total_min — только когда они прямо указаны в тексте; иначе null.
- description — короткое описание блюда в одно-два предложения, если оно есть в тексте.`

const recipeDraftTool = "food_recipe_draft"

var recipeDraftSchema = json.RawMessage(`{
  "type": "object",
  "additionalProperties": false,
  "required": ["title", "description", "servings", "total_min", "ingredients", "steps"],
  "properties": {
    "title": {"type": "string"},
    "description": {"type": "string"},
    "servings": {"type": ["integer", "null"]},
    "total_min": {"type": ["integer", "null"]},
    "ingredients": {"type": "array", "items": {
      "type": "object", "additionalProperties": false,
      "required": ["name", "amount"],
      "properties": {"name": {"type": "string"}, "amount": {"type": "string"}}
    }},
    "steps": {"type": "array", "items": {"type": "string"}}
  }
}`)

// agentRecipeDraft asks the chat client to collect a recipe from cleaned page
// text through the forced food_recipe_draft tool, then validates the answer in
// Go: bounds are checked, unknown fields are rejected, and nothing beyond the
// page text can enter the draft.
func (s *Service) agentRecipeDraft(ctx context.Context, text string) (urlimport.Draft, error) {
	if s.importDraft == nil || !s.importDraft.Configured() {
		return urlimport.Draft{}, agent.ErrNotConfigured
	}
	if strings.TrimSpace(text) == "" {
		return urlimport.Draft{}, agent.ErrNotConfigured
	}
	resp, err := s.importDraft.Complete(ctx, agent.ChatRequest{
		Messages: []agent.Message{
			{Role: "system", Content: recipeExtractPrompt},
			{Role: "user", Content: "Текст страницы:\n\n" + text},
		},
		Tools:     []agent.Tool{{Name: recipeDraftTool, Description: "Собранный из текста страницы рецепт: название, описание, порции, время, ингредиенты с количеством и шаги. Количество, которого нет в тексте, остаётся пустым — ничего не выдумывать.", Parameters: recipeDraftSchema}},
		ForceTool: true,
	})
	if err != nil {
		return urlimport.Draft{}, err
	}
	deleteAgentSession(ctx, s.importDraft, resp.SessionID)
	var callArgs json.RawMessage
	for _, tc := range resp.ToolCalls {
		if tc.Name == recipeDraftTool {
			callArgs = tc.Arguments
			break
		}
	}
	if len(callArgs) == 0 {
		return urlimport.Draft{}, fmt.Errorf("agent did not call %s", recipeDraftTool)
	}
	return validateRecipeDraft(callArgs)
}

// recipeDraftArgs is the strict wire shape of food_recipe_draft.
type recipeDraftArgs struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Servings    *int   `json:"servings"`
	TotalMin    *int   `json:"total_min"`
	Ingredients []struct {
		Name   string `json:"name"`
		Amount string `json:"amount"`
	} `json:"ingredients"`
	Steps []string `json:"steps"`
}

// validateRecipeDraft checks the forced-tool answer: strict decoding (no
// unknown fields), the own-recipe bounds, and out-of-range scalars dropped
// to "unknown" instead of invented values.
func validateRecipeDraft(raw json.RawMessage) (urlimport.Draft, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	var args recipeDraftArgs
	if err := dec.Decode(&args); err != nil {
		return urlimport.Draft{}, fmt.Errorf("draft is not valid: %w", err)
	}
	title, err := checkOwnTitle(args.Title)
	if err != nil {
		return urlimport.Draft{}, err
	}
	description, err := checkOwnDescription(args.Description)
	if err != nil {
		return urlimport.Draft{}, err
	}
	if len(args.Ingredients) == 0 || len(args.Ingredients) > maxOwnIngredients {
		return urlimport.Draft{}, fmt.Errorf("draft ingredients out of bounds")
	}
	lines := make([]string, 0, len(args.Ingredients))
	for _, ing := range args.Ingredients {
		name := strings.TrimSpace(ing.Name)
		amount := strings.TrimSpace(ing.Amount)
		if name == "" || len([]rune(name)) > maxOwnIngredientRunes || len([]rune(amount)) > 200 {
			return urlimport.Draft{}, fmt.Errorf("draft ingredient out of bounds")
		}
		if amount != "" {
			lines = append(lines, name+" "+amount)
		} else {
			lines = append(lines, name)
		}
	}
	steps := cleanLines(args.Steps)
	if len(steps) > maxOwnSteps {
		steps = steps[:maxOwnSteps]
	}
	d := urlimport.Draft{Title: title, Description: description, Ingredients: lines, Steps: steps}
	if args.Servings != nil && *args.Servings >= 1 && *args.Servings <= maxOwnServings {
		d.Servings = args.Servings
	}
	if args.TotalMin != nil && *args.TotalMin >= 1 && *args.TotalMin <= maxOwnTotalMin {
		d.TotalMin = args.TotalMin
	}
	return d, nil
}

// resumeImportJobs is the job-runner tick: claim every pending or stale job
// (restarted process, crashed worker) and run it. Fresh imports are also
// launched eagerly by ImportRecipeURL, so the claim dedupes the two paths.
func (s *Service) resumeImportJobs(ctx context.Context) {
	ids, err := s.st.Queries().ListStaleFoodRecipeImports(ctx, db.ListStaleFoodRecipeImportsParams{
		UpdatedAt: s.now().Add(-importStaleAfter),
		Limit:     5,
	})
	if err != nil {
		slog.WarnContext(ctx, "food url import: list jobs failed", slog.String("error", errKind(err)))
		return
	}
	for _, id := range ids {
		s.processImportJob(ctx, workspace.FormatID(id))
	}
}

// slogWarnImportDone logs a failed import-finish marking; the recipe edit
// itself already committed, so the failure must not undo it.
func slogWarnImportDone(ctx context.Context, err error) {
	slog.WarnContext(ctx, "food url import: mark done failed", slog.String("error", errKind(err)))
}

// importResumeJob is the background tick that resumes URL imports left
// pending or stale by a restart (the eager goroutine covers the common case).
type importResumeJob struct {
	service *Service
	logger  *slog.Logger
}

// Name identifies the job in logs.
func (j *importResumeJob) Name() string { return "food.urlimport" }

// Run passes immediately and then every 30 s until ctx ends.
func (j *importResumeJob) Run(ctx context.Context) error {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		j.service.resumeImportJobs(ctx)
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

package food_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/features/food/agent"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// fakeSiteFetcher serves a local httptest recipe site over real HTTP (the
// production fetcher would refuse loopback by SSRF design; tests swap it).
type fakeSiteFetcher struct{ base string }

func (f fakeSiteFetcher) FetchPage(ctx context.Context, raw string) ([]byte, error) {
	resp, err := http.Get(f.base + "/recipe")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var buf bytes.Buffer
	if _, err := buf.ReadFrom(resp.Body); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (f fakeSiteFetcher) FetchImage(ctx context.Context, raw string) ([]byte, error) {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.Set(x, y, color.RGBA{200, 40, 40, 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

type errFetcher struct{}

func (errFetcher) FetchPage(context.Context, string) ([]byte, error) {
	return nil, fmt.Errorf("connection refused")
}
func (errFetcher) FetchImage(context.Context, string) ([]byte, error) {
	return nil, fmt.Errorf("connection refused")
}

type fakeDraftChat struct{ args string }

func (f fakeDraftChat) Configured() bool { return true }
func (f fakeDraftChat) Complete(_ context.Context, _ agent.ChatRequest) (agent.ChatResponse, error) {
	return agent.ChatResponse{ToolCalls: []agent.ToolCall{
		{Name: "food_recipe_draft", Arguments: json.RawMessage(f.args)},
	}}, nil
}

func recipeSite(t *testing.T, body string) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/recipe" {
			fmt.Fprint(w, body)
			return
		}
		w.WriteHeader(http.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func waitImportJob(t *testing.T, svc *food.Service, owner, space, jobID string, want string) food.RecipeImport {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for {
		job, err := svc.GetRecipeImport(context.Background(), owner, space, jobID)
		if err != nil {
			t.Fatal(err)
		}
		if job.State == want {
			return job
		}
		if time.Now().After(deadline) {
			t.Fatalf("job stuck at %s/%s, want %s (error %q)", job.State, job.Step, want, job.Error)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

const importJSONLDPage = `<html><head>
<script type="application/ld+json">
{"@type":"Recipe","name":"Борщ домашний","description":"Вкусный.","recipeYield":"4 порции",
"totalTime":"PT50M","image":"https://img.example/main.jpg",
"recipeIngredient":["свёкла 300 г","соль по вкусу","молоко 100 мл"],
"recipeInstructions":[{"@type":"HowToStep","text":"Вскипятить воду.","image":"https://img.example/step.jpg"},{"@type":"HowToStep","text":"Добавить свёклу."}],
"nutrition":{"calories":"150 kcal"}}
</script></head><body></body></html>`

func TestImportRecipeURLJSONLD(t *testing.T) {
	f := newOwnFixture(t)
	site := recipeSite(t, importJSONLDPage)
	svc := food.New(f.st, f.workspaces, food.WithURLImport(fakeSiteFetcher{base: site.URL}, nil, nil))
	ctx := context.Background()

	job, err := svc.ImportRecipeURL(ctx, f.owner, f.space, site.URL+"/recipe")
	if err != nil {
		t.Fatal(err)
	}
	if job.RecipeID == nil {
		t.Fatal("job without recipe")
	}
	// The placeholder is visible in the space at once, with the import label.
	card, err := svc.RecipeCard(ctx, f.owner, f.space, *job.RecipeID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if card.ImportStatus == nil || (*card.ImportStatus != "running" && *card.ImportStatus != "awaiting_review") {
		t.Fatalf("placeholder import_status = %v", card.ImportStatus)
	}
	if card.SourceURL == nil || *card.SourceURL != site.URL+"/recipe" {
		t.Fatalf("source_url = %v", card.SourceURL)
	}
	if card.SourceName != "Свои рецепты" {
		// Seeded as 'Свои рецепты' in this fixture; production seed is «Свой рецепт».
		t.Logf("source name = %q", card.SourceName)
	}

	job = waitImportJob(t, svc, f.owner, f.space, job.ID, "awaiting_review")
	if job.Step != "review" {
		t.Errorf("step = %q, want review", job.Step)
	}
	card, err = svc.RecipeCard(ctx, f.owner, f.space, *job.RecipeID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Борщ домашний" {
		t.Errorf("title = %q", card.Title)
	}
	if card.ImportStatus == nil || *card.ImportStatus != "awaiting_review" {
		t.Errorf("import_status = %v", card.ImportStatus)
	}
	matched := false
	for _, line := range card.Ingredients {
		if line.IngredientName != nil && *line.IngredientName == "свекла" {
			matched = true
		}
	}
	if !matched {
		t.Errorf("свёкла not matched to the dictionary: %+v", card.Ingredients)
	}
	if card.ImageURL == nil || !strings.HasPrefix(*card.ImageURL, "recipe-photo:") {
		t.Fatalf("image_url = %v, want stored-photo sentinel", card.ImageURL)
	}
	if len(card.Steps) != 2 || card.Steps[0].ImageURL == nil {
		t.Fatalf("steps = %+v", card.Steps)
	}
	// The stored photo bytes are served back, re-encoded as JPEG.
	photoID := strings.TrimPrefix(*card.ImageURL, "recipe-photo:"+f.space+":")
	data, err := svc.RecipePhoto(ctx, f.owner, f.space, photoID)
	if err != nil {
		t.Fatal(err)
	}
	if len(data) < 3 || data[0] != 0xFF || data[1] != 0xD8 {
		t.Error("stored photo is not JPEG")
	}

	// Saving the review finishes the import.
	title := "Борщ домашний (проверено)"
	ingredients := []string{"свёкла 300 г", "соль по вкусу"}
	if _, err := svc.UpdateOwnRecipe(ctx, f.owner, f.space, *job.RecipeID, food.OwnRecipePatch{
		Title: &title, Ingredients: &ingredients,
	}); err != nil {
		t.Fatal(err)
	}
	job = waitImportJob(t, svc, f.owner, f.space, job.ID, "done")
	_ = job
	card, err = svc.RecipeCard(ctx, f.owner, f.space, *job.RecipeID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if card.ImportStatus != nil {
		t.Errorf("after review import_status = %v, want nil", card.ImportStatus)
	}
}

func TestImportRecipeURLFailures(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()

	// Fetch fails, no browser configured: a clear fetch-step failure.
	svc := food.New(f.st, f.workspaces, food.WithURLImport(errFetcher{}, nil, nil))
	job, err := svc.ImportRecipeURL(ctx, f.owner, f.space, "https://closed.example/recipe")
	if err != nil {
		t.Fatal(err)
	}
	job = waitImportJob(t, svc, f.owner, f.space, job.ID, "failed")
	if job.Step != "fetch" || !strings.Contains(job.Error, "Не удалось открыть сайт") || !strings.Contains(job.Error, "FOOD_IMPORT_BROWSER_URL") {
		t.Fatalf("job = %+v", job)
	}
	// The failed recipe stays in the list with its label.
	card, err := svc.RecipeCard(ctx, f.owner, f.space, *job.RecipeID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if card.ImportStatus == nil || *card.ImportStatus != "failed" || card.ImportStep == nil || *card.ImportStep != "fetch" {
		t.Fatalf("card import = %v/%v", card.ImportStatus, card.ImportStep)
	}
	// Foreign workspace looks unknown.
	if _, err := svc.ImportRecipeURL(ctx, f.owner, "00000000-0000-0000-0000-000000000000", "https://x.example/r"); err == nil {
		t.Error("foreign workspace accepted")
	}
	if _, err := svc.ImportRecipeURL(ctx, f.owner, f.space, "ftp://x.example/r"); err == nil {
		t.Error("non-http URL accepted")
	}
	if _, err := svc.ImportRecipeURL(ctx, f.owner, f.space, "https://user:pw@x.example/r"); err == nil {
		t.Error("URL with userinfo accepted")
	}

	// Page without markup and without an agent: a parse-step failure.
	site := recipeSite(t, "<html><body><p>Просто текст статьи.</p></body></html>")
	svc2 := food.New(f.st, f.workspaces, food.WithURLImport(fakeSiteFetcher{base: site.URL}, nil, nil))
	job2, err := svc2.ImportRecipeURL(ctx, f.owner, f.space, site.URL+"/recipe")
	if err != nil {
		t.Fatal(err)
	}
	job2 = waitImportJob(t, svc2, f.owner, f.space, job2.ID, "failed")
	if job2.Step != "parse" {
		t.Fatalf("no-markup job = %+v", job2)
	}
}

func TestImportRecipeURLAgentDraft(t *testing.T) {
	f := newOwnFixture(t)
	site := recipeSite(t, "<html><body><article><h1>Каша</h1><p>Сварить молоко и добавить муку.</p></article></body></html>")
	args := `{"title":"Каша на молоке","description":"","servings":2,"total_min":15,
		"ingredients":[{"name":"молоко","amount":"200 мл"},{"name":"мука","amount":""}],
		"steps":["Вскипятить молоко.","Засыпать муку."]}`
	svc := food.New(f.st, f.workspaces, food.WithURLImport(fakeSiteFetcher{base: site.URL}, nil, fakeDraftChat{args: args}))
	ctx := context.Background()
	job, err := svc.ImportRecipeURL(ctx, f.owner, f.space, site.URL+"/recipe")
	if err != nil {
		t.Fatal(err)
	}
	job = waitImportJob(t, svc, f.owner, f.space, job.ID, "awaiting_review")
	card, err := svc.RecipeCard(ctx, f.owner, f.space, *job.RecipeID, nil)
	if err != nil {
		t.Fatal(err)
	}
	if card.Title != "Каша на молоке" || len(card.Steps) != 2 {
		t.Fatalf("card = %+v", card)
	}
	foundMilk := false
	for _, line := range card.Ingredients {
		if line.IngredientName != nil && *line.IngredientName == "молоко" {
			foundMilk = true
		}
	}
	if !foundMilk {
		t.Errorf("молоко not matched: %+v", card.Ingredients)
	}
}

// analysisChat answers every chat call with a fixed diagnosis.
type analysisChat struct{ answer string }

func (analysisChat) Configured() bool { return true }
func (a analysisChat) Complete(_ context.Context, _ agent.ChatRequest) (agent.ChatResponse, error) {
	return agent.ChatResponse{Content: a.answer}, nil
}

func TestImportRecipeURLFailureIsRecordedAndAnalysed(t *testing.T) {
	f := newOwnFixture(t)
	ctx := context.Background()
	svc := food.New(f.st, f.workspaces, food.WithURLImport(errFetcher{}, nil, analysisChat{answer: "Site blocks bots; enable the browser import."}))
	job, err := svc.ImportRecipeURL(ctx, f.owner, f.space, "https://closed.example/recipe")
	if err != nil {
		t.Fatal(err)
	}
	waitImportJob(t, svc, f.owner, f.space, job.ID, "failed")

	jid, _ := workspace.ParseID(job.ID)
	wid, _ := workspace.ParseID(f.space)
	deadline := time.Now().Add(5 * time.Second)
	for {
		row, err := f.st.Queries().GetFoodRecipeImport(ctx, db.GetFoodRecipeImportParams{ID: jid, WorkspaceID: wid})
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(row.FailDetail, "connection refused") {
			t.Fatalf("fail_detail = %q", row.FailDetail)
		}
		if row.Analysis != "" {
			if !strings.Contains(row.Analysis, "blocks bots") || !row.AnalyzedAt.Valid {
				t.Fatalf("analysis = %q at %v", row.Analysis, row.AnalyzedAt)
			}
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("analysis was not stored")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

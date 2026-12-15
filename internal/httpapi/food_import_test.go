package httpapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/imageproxy"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

// importSiteFetcher is a fetcher over a local httptest recipe site (the real
// fetcher refuses loopback by SSRF design, so the API test swaps it in).
type importSiteFetcher struct{ base string }

func (f importSiteFetcher) FetchPage(_ context.Context, _ string) ([]byte, error) {
	resp, err := http.Get(f.base + "/recipe")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(resp.Body)
}

func (f importSiteFetcher) FetchImage(_ context.Context, _ string) ([]byte, error) {
	// A 1x1 transparent PNG.
	return []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\rIHDR\x00\x00\x00\x01\x00\x00\x00\x01\x08\x06\x00\x00\x00\x1f\x15\xc4\x89\x00\x00\x00\nIDATx\x9cc\x00\x01\x00\x00\x05\x00\x01\r\n-\xb4\x00\x00\x00\x00IEND\xaeB`\x82"), nil
}

const importHTTPPage = `<html><head>
<script type="application/ld+json">
{"@type":"Recipe","name":"Суп по ссылке","recipeYield":"2 порции","totalTime":"PT20M",
"image":"https://img.example/main.jpg",
"recipeIngredient":["соль по вкусу"],
"recipeInstructions":[{"@type":"HowToStep","text":"Сварить."}]}
</script></head><body></body></html>`

func TestFoodRecipeImportOverHTTP(t *testing.T) {
	ctx := context.Background()
	url := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	wss := workspace.New(st)
	mkUser := func(subject string) string {
		t.Helper()
		email := subject + "@example.com"
		name := subject
		u, err := st.Queries().CreateUser(ctx, db.CreateUserParams{
			OidcIssuer: "https://idp", OidcSubject: subject, Email: &email, DisplayName: &name,
		})
		if err != nil {
			t.Fatalf("create user: %v", err)
		}
		return workspace.FormatID(u.ID)
	}
	user := mkUser("owner")
	stranger := mkUser("stranger")
	space, err := wss.Create(ctx, user, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		`INSERT INTO food_sources (code, name) VALUES ('manual', 'Свой рецепт')`,
		`INSERT INTO food_aisles (code, name) VALUES ('other', 'Прочее')`,
		`INSERT INTO food_cuisines (code, name, familiar) VALUES
			('russian', 'Русская', true), ('kazakh', 'Казахская', true), ('uzbek', 'Узбекская', true),
			('ukrainian', 'Украинская', false), ('belarusian', 'Белорусская', false),
			('georgian', 'Грузинская', false), ('caucasian', 'Кавказская', false),
			('european', 'Европейская', true), ('italian', 'Итальянская', false),
			('asian', 'Азиатская', false), ('other', 'Другая', false)
			ON CONFLICT (code) DO NOTHING`,
		`INSERT INTO food_ingredients (name, synonyms, kcal, protein, fat, carbs, fiber) VALUES ('соль', ARRAY['соль'], 0,0,0,0,0)`,
	} {
		if _, err := st.Pool().Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, importHTTPPage)
	}))
	t.Cleanup(site.Close)
	store := &memPhotoStore{objects: map[string][]byte{}}
	svc := food.New(st, wss, food.WithURLImport(importSiteFetcher{base: site.URL}, nil, nil), food.WithPhotoStore(store))
	server := httptest.NewServer(New(Deps{
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Auth:   streamAuth{user: user, stranger: stranger},
		Food:   svc,
		Images: imageproxy.New([]byte("test-key"), slog.New(slog.NewTextHandler(io.Discard, nil))),
	}))
	t.Cleanup(server.Close)

	do := func(method, path, token, body string) (int, []byte) {
		t.Helper()
		req, err := http.NewRequest(method, server.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, data
	}

	// Unauthenticated and foreign requests are refused.
	if code, _ := do(http.MethodPost, "/api/v1/workspaces/"+space.ID+"/food/recipe-imports", "", `{"url":"https://x.example/r"}`); code != http.StatusUnauthorized {
		t.Fatalf("no auth: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/workspaces/"+space.ID+"/food/recipe-imports", "good-stranger", `{"url":"https://x.example/r"}`); code != http.StatusNotFound {
		t.Fatalf("stranger: %d", code)
	}
	if code, _ := do(http.MethodPost, "/api/v1/workspaces/"+space.ID+"/food/recipe-imports", "good", `{"url":"ftp://x.example/r"}`); code != http.StatusBadRequest {
		t.Fatalf("bad scheme: %d", code)
	}

	code, body := do(http.MethodPost, "/api/v1/workspaces/"+space.ID+"/food/recipe-imports", "good", `{"url":"`+site.URL+`/recipe"}`)
	if code != http.StatusCreated {
		t.Fatalf("create: %d %s", code, body)
	}
	var job struct {
		ID       string  `json:"id"`
		State    string  `json:"state"`
		RecipeID *string `json:"recipe_id"`
		URL      string  `json:"url"`
	}
	if err := json.Unmarshal(body, &job); err != nil || job.RecipeID == nil || job.URL != site.URL+"/recipe" {
		t.Fatalf("job = %s (%v)", body, err)
	}

	// Poll to awaiting_review, then read the photo through its endpoint.
	deadline := time.Now().Add(30 * time.Second)
	for {
		_, body = do(http.MethodGet, "/api/v1/workspaces/"+space.ID+"/food/recipe-imports/"+job.ID, "good", "")
		var cur struct {
			State string `json:"state"`
			Step  string `json:"step"`
		}
		if err := json.Unmarshal(body, &cur); err != nil {
			t.Fatalf("job poll: %v %s", err, body)
		}
		if cur.State == "awaiting_review" {
			break
		}
		if cur.State == "failed" {
			t.Fatalf("job failed at %s: %s", cur.Step, body)
		}
		if time.Now().After(deadline) {
			t.Fatalf("job stuck: %s", body)
		}
		time.Sleep(100 * time.Millisecond)
	}

	_, cardBody := do(http.MethodGet, "/api/v1/workspaces/"+space.ID+"/food/recipes/"+*job.RecipeID, "good", "")
	var card struct {
		Title        string  `json:"title"`
		ImportStatus *string `json:"import_status"`
		ImageProxy   *string `json:"image_proxy_url"`
		SourceURL    *string `json:"source_url"`
	}
	if err := json.Unmarshal(cardBody, &card); err != nil {
		t.Fatalf("card: %v %s", err, cardBody)
	}
	if card.Title != "Суп по ссылке" || card.ImportStatus == nil || *card.ImportStatus != "awaiting_review" {
		t.Fatalf("card = %+v", card)
	}
	if card.ImageProxy == nil || !strings.Contains(*card.ImageProxy, "/food/recipe-photos/") {
		t.Fatalf("image_proxy_url = %v", card.ImageProxy)
	}
	code, photo := do(http.MethodGet, *card.ImageProxy, "good", "")
	if code != http.StatusOK || len(photo) < 3 || photo[0] != 0xFF || photo[1] != 0xD8 {
		t.Fatalf("photo: %d %q", code, photo[:min(8, len(photo))])
	}
	// The signature rides in the address, so an <img> without any token
	// (the Mini App Bearer session) loads it; a tampered or missing
	// signature falls back to the session rules.
	if !strings.Contains(*card.ImageProxy, "?s=") {
		t.Fatalf("stored photo address is not signed: %s", *card.ImageProxy)
	}
	if code, photo := do(http.MethodGet, *card.ImageProxy, "", ""); code != http.StatusOK || len(photo) < 3 || photo[0] != 0xFF {
		t.Fatalf("signed photo without a session: %d", code)
	}
	// The bytes live in the object store, not in the table.
	if len(store.objects) == 0 {
		t.Fatal("the photo did not reach the object store")
	}
	var inTable int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_recipe_photos WHERE data IS NOT NULL`).Scan(&inTable); err != nil || inTable != 0 {
		t.Fatalf("photo bytes left in the table: %d (%v)", inTable, err)
	}
	bare, _, _ := strings.Cut(*card.ImageProxy, "?")
	if code, _ := do(http.MethodGet, bare+"?s=AAAA", "", ""); code != http.StatusUnauthorized {
		t.Fatalf("tampered signature without a session: %d", code)
	}
	if code, _ := do(http.MethodGet, bare, "good-stranger", ""); code != http.StatusNotFound {
		t.Fatalf("stranger photo: %d", code)
	}

	// Rows written before the object store keep their bytes until the
	// startup mover uploads them.
	if _, err := st.Pool().Exec(ctx, `INSERT INTO food_recipe_photos (workspace_id, recipe_id, kind, step_pos, data)
		SELECT workspace_id, recipe_id, 'step', 7, '\xffd8ff'::bytea FROM food_recipe_photos LIMIT 1`); err != nil {
		t.Fatal(err)
	}
	before := len(store.objects)
	svc.MovePhotosToObjectStore(ctx)
	var left int
	if err := st.Pool().QueryRow(ctx, `SELECT count(*) FROM food_recipe_photos WHERE object_key IS NULL OR data IS NOT NULL`).Scan(&left); err != nil || left != 0 {
		t.Fatalf("rows still holding bytes after the move: %d (%v)", left, err)
	}
	if len(store.objects) != before+1 {
		t.Fatalf("objects = %d, want %d", len(store.objects), before+1)
	}
}

// memPhotoStore is an in-memory object store.
type memPhotoStore struct {
	mu      sync.Mutex
	objects map[string][]byte
}

func (m *memPhotoStore) Put(_ context.Context, key string, data []byte, _ string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.objects[key] = append([]byte(nil), data...)
	return nil
}

func (m *memPhotoStore) Get(_ context.Context, key string) ([]byte, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	data, ok := m.objects[key]
	if !ok {
		return nil, fmt.Errorf("no object %q", key)
	}
	return data, nil
}

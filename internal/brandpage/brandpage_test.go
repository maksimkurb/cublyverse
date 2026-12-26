package brandpage

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

func render(t *testing.T, title string) string {
	t.Helper()
	var out strings.Builder
	if err := Must("t", `<h1>{{.Title}}</h1>`).Execute(&out, struct{ Title string }{title}); err != nil {
		t.Fatalf("execute: %v", err)
	}
	return out.String()
}

func TestPageEscapesData(t *testing.T) {
	page := render(t, "<script>x</script>")
	if strings.Contains(page, "<script>") {
		t.Fatal("title is not escaped")
	}
}

// The pages load nothing but the WebApp's own fonts, and those files exist.
func TestPageOnlyLoadsShippedFonts(t *testing.T) {
	urls := regexp.MustCompile(`url\("([^"]+)"\)`).FindAllStringSubmatch(render(t, "x"), -1)
	if len(urls) == 0 {
		t.Fatal("no fonts found")
	}
	for _, m := range urls {
		name, ok := strings.CutPrefix(m[1], "/app/fonts/")
		if !ok {
			t.Errorf("foreign resource %q", m[1])
			continue
		}
		if _, err := os.Stat(filepath.Join("..", "..", "web", "public", "fonts", name)); err != nil {
			t.Errorf("font %q: %v", name, err)
		}
	}
}

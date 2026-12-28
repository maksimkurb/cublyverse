package pdf

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/xlsx"
)

// pages counts the pages: their objects are not compressed.
func pages(t *testing.T, sheets ...xlsx.Sheet) int {
	t.Helper()
	data, err := Build("Дневник, 1–2 декабря", sheets)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
		t.Fatal("not a PDF file")
	}
	return len(regexp.MustCompile(`/Type /Page\b`).FindAll(data, -1))
}

func table(rows int) xlsx.Sheet {
	sheet := xlsx.Sheet{Name: "Давление", Columns: []xlsx.Column{{Title: "Дата и время", Width: 20}, {Title: "Верхнее", Width: 10}, {Title: "Заметка", Width: 40}}}
	for range rows {
		sheet.Rows = append(sheet.Rows, []any{xlsx.Date(time.Unix(0, 0).UTC()), 146, "после прогулки"})
	}
	return sheet
}

func TestPages(t *testing.T) {
	from := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	chart := xlsx.Chart{
		Title: "Давление", Height: 100, From: from, To: from.AddDate(0, 0, 27), Min: 60, Max: 180, Step: 20,
		Series: []xlsx.Series{
			{Name: "Верхнее", Color: "1B8A4B", Symbol: xlsx.SymbolCircle, Points: []xlsx.Point{{At: from, Value: 120}, {At: from.AddDate(0, 0, 3), Value: 140}}},
			{Name: "Порог", Color: "C00000", Dashed: true, Points: []xlsx.Point{{At: from, Value: 140}, {At: from.AddDate(0, 0, 27), Value: 140}}},
		},
	}
	long := xlsx.Sheet{Name: "Отчёт", Free: true, OnePage: true, Columns: []xlsx.Column{{Width: 90}}}
	for range 60 {
		long.Rows = append(long.Rows, []any{"строка"})
	}
	for name, test := range map[string]struct {
		sheets []xlsx.Sheet
		want   int
	}{
		"short tables share a page":   {[]xlsx.Sheet{table(5), table(5)}, 1},
		"a long table goes on":        {[]xlsx.Sheet{table(80)}, 2},
		"a free sheet has its page":   {[]xlsx.Sheet{{Free: true, Charts: []xlsx.Chart{chart, chart}}, table(1)}, 2},
		"charts that do not fit":      {[]xlsx.Sheet{{Free: true, Charts: []xlsx.Chart{chart, chart, chart}}}, 2},
		"one page shrinks its text":   {[]xlsx.Sheet{long}, 1},
		"letters outside of the font": {[]xlsx.Sheet{{Free: true, Columns: []xlsx.Column{{Width: 1}}, Rows: [][]any{{"😀 ❤️ 漢字 \x00"}}}}, 1},
	} {
		t.Run(name, func(t *testing.T) {
			if got := pages(t, test.sheets...); got != test.want {
				t.Errorf("%d pages, want %d", got, test.want)
			}
		})
	}
	if _, err := Build("", []xlsx.Sheet{{Free: true, Columns: []xlsx.Column{{Width: 1}}, Rows: [][]any{{true}}}}); err == nil {
		t.Error("an unknown type was accepted")
	}
}

func TestClean(t *testing.T) {
	if got := clean("Анна 😀 ≥ 140\r\n❤️\x00"); got != "Анна □ ≥ 140\n□" {
		t.Errorf("%q", got)
	}
}

func TestWrap(t *testing.T) {
	p := newPrinter("")
	p.SetFont(font, "", 10)
	lines := p.wrap("после прогулки по лесу "+strings.Repeat("ы", 40), 30)
	if len(lines) < 4 || lines[0] != "после" && lines[0] != "после прогулки" || slices.Contains(lines, "") {
		t.Errorf("%q", lines)
	}
	for _, line := range lines {
		if p.GetStringWidth(line) > 28 {
			t.Errorf("%q is too wide", line)
		}
	}
}

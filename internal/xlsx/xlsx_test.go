package xlsx

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestBuild(t *testing.T) {
	zone := time.FixedZone("MSK", 3*3600)
	data, err := Build("Имя & Ко", []Sheet{{
		Name:    "Давление & пульс",
		Columns: []Column{{"Дата", 17}, {"Верхнее", 10}, {"Среднее", 10}, {"Заметка", 30}, {"Пусто", 5}, {"Месяц", 9}},
		Rows:    [][]any{{Date(time.Date(2026, 12, 27, 18, 0, 0, 0, zone)), 134, 5.6, "=1+1 <b>\x01", nil, Month(time.Date(2026, 12, 1, 0, 0, 0, 0, zone))}},
	}, {
		Name: "Графики", Free: true, OnePage: true, Columns: []Column{{"", 10}},
		Rows: [][]any{{Styled{"Вес", Title}}},
		Charts: []Chart{{
			Title: "Вес", Height: 100, From: time.Date(2026, 12, 1, 0, 0, 0, 0, zone), To: time.Date(2026, 12, 28, 0, 0, 0, 0, zone), Min: 70, Max: 80, Step: 2,
			Series: []Series{{Name: "Вес, кг", Color: "257DE0", Symbol: SymbolCircle, Points: []Point{{time.Date(2026, 12, 2, 0, 0, 0, 0, zone), 78.4}}}},
		}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	archive, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, file := range archive.File {
		reader, err := file.Open()
		if err != nil {
			t.Fatal(err)
		}
		body, err := io.ReadAll(reader)
		if err != nil {
			t.Fatal(err)
		}
		files[file.Name] = string(body)
		decoder := xml.NewDecoder(bytes.NewReader(body))
		for {
			if _, err := decoder.Token(); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s is not XML: %v", file.Name, err)
			}
		}
	}
	sheet := files["xl/worksheets/sheet1.xml"]
	for _, want := range []string{
		// 18:00 on the wall clock, whatever the zone of the server.
		`<c r="A2" s="3"><v>46383.75</v></c>`, `<c r="B2" s="6"><v>134</v></c>`, `<c r="C2" s="5"><v>5.6</v></c>`,
		`t="inlineStr"><is><t xml:space="preserve">=1+1 &lt;b&gt;`, `<c r="F2" s="4"><v>46357</v></c>`, `<c r="E2" s="1"/>`,
		`paperSize="9" orientation="portrait" fitToWidth="1" fitToHeight="0"`, `Имя &amp;&amp; Ко`,
	} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the sheet has no %s:\n%s", want, sheet)
		}
	}
	if strings.Contains(sheet, "<f>") {
		t.Errorf("a formula in the sheet:\n%s", sheet)
	}
	if !strings.Contains(files["xl/workbook.xml"], `name="Давление &amp; пульс"`) || files["xl/worksheets/sheet2.xml"] == "" {
		t.Errorf("workbook: %s", files["xl/workbook.xml"])
	}
	for name, want := range map[string]string{
		"xl/workbook.xml":                     `localSheetId="0">&#39;Давление &amp; пульс&#39;!$1:$1<`,
		"xl/worksheets/sheet2.xml":            `<c r="D2" s="5"><v>78.4</v></c>`,
		"xl/charts/chart1.xml":                `<c:f>&#39;Графики&#39;!$D$2:$D$2</c:f>`,
		"xl/drawings/_rels/drawing2.xml.rels": `Target="../charts/chart1.xml"`,
	} {
		if !strings.Contains(files[name], want) {
			t.Errorf("%s has no %s:\n%s", name, want, files[name])
		}
	}
	if columnName(0) != "A" || columnName(25) != "Z" || columnName(26) != "AA" || columnName(702) != "AAA" {
		t.Error("column names")
	}
	if _, err := Build("", []Sheet{{Name: "x", Rows: [][]any{{true}}}}); err == nil {
		t.Error("an unknown cell type is accepted")
	}
}

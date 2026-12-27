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
	data, err := Build([]Sheet{{
		Name:    "Давление & пульс",
		Columns: []Column{{"Дата", 17}, {"Верхнее", 10}, {"Среднее", 10}, {"Заметка", 30}, {"Пусто", 5}, {"Месяц", 9}},
		Rows:    [][]any{{Date(time.Date(2026, 12, 27, 18, 0, 0, 0, zone)), 134, 5.6, "=1+1 <b>\x01", nil, Month(time.Date(2026, 12, 1, 0, 0, 0, 0, zone))}},
	}, {Name: "Вес", Columns: []Column{{"Вес", 10}}}})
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
		`<c r="A2" s="2"><v>46383.75</v></c>`, `<c r="B2" s="0"><v>134</v></c>`, `<c r="C2" s="4"><v>5.6</v></c>`,
		`t="inlineStr"><is><t xml:space="preserve">=1+1 &lt;b&gt;`, `<c r="F2" s="3"><v>46357</v></c>`,
	} {
		if !strings.Contains(sheet, want) {
			t.Errorf("the sheet has no %s:\n%s", want, sheet)
		}
	}
	if strings.Contains(sheet, `r="E2"`) || strings.Contains(sheet, "<f>") {
		t.Errorf("an empty cell or a formula in the sheet:\n%s", sheet)
	}
	if !strings.Contains(files["xl/workbook.xml"], `name="Давление &amp; пульс"`) || files["xl/worksheets/sheet2.xml"] == "" {
		t.Errorf("workbook: %s", files["xl/workbook.xml"])
	}
	if _, err := Build([]Sheet{{Name: "x", Rows: [][]any{{true}}}}); err == nil {
		t.Error("an unknown cell type is accepted")
	}
}

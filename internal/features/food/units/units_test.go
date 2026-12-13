package units

import (
	"bufio"
	"encoding/json"
	"math"
	"os"
	"strings"
	"testing"
)

type expect struct {
	Kind      string   `json:"kind"`
	Qty       float64  `json:"qty"`
	QtyMax    float64  `json:"qty_max"`
	Unit      string   `json:"unit"`
	Full      string   `json:"full"`
	Short     string   `json:"short"`
	WithGrams string   `json:"with_grams"`
	Grams     *float64 `json:"grams"`
	GramsMax  *float64 `json:"grams_max"`
}

type parseVector struct {
	Name       string  `json:"name"`
	Input      string  `json:"input"`
	PieceGrams float64 `json:"piece_grams"`
	MlGrams    float64 `json:"ml_grams"`
	Factor     float64 `json:"factor"`
	Expect     expect  `json:"expect"`
}

type roundVector struct {
	Value float64 `json:"value"`
	Unit  string  `json:"unit"`
	Text  string  `json:"text"`
}

type countVector struct {
	N     float64   `json:"n"`
	Forms [3]string `json:"forms"`
	Text  string    `json:"text"`
}

type vectors struct {
	Parse  []parseVector `json:"parse"`
	Round  []roundVector `json:"round"`
	Plural []countVector `json:"plural"`
}

const vectorsPath = "testdata/vectors.json"

func compute(v parseVector) expect {
	a := Parse(v.Input)
	e := expect{Kind: string(a.Kind), Qty: a.Qty, QtyMax: a.QtyMax, Unit: a.Unit}
	s := Scale(a, v.Factor)
	e.Full = Format(s, false)
	e.Short = Format(s, true)
	e.WithGrams = FormatWithGrams(s, true, v.PieceGrams, v.MlGrams)
	if a.Kind == KindQty {
		if g, ok := Grams(s.Qty, s.Unit, v.PieceGrams, v.MlGrams); ok {
			e.Grams = &g
			if s.QtyMax != 0 {
				gm, _ := Grams(s.QtyMax, s.Unit, v.PieceGrams, v.MlGrams)
				e.GramsMax = &gm
			}
		}
	}
	return e
}

func near(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func nearPtr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return near(*a, *b)
}

// TestUpdateVectors regenerates the parse expectations from the current code
// when UPDATE_VECTORS=1; the result is reviewed by hand before committing.
func TestUpdateVectors(t *testing.T) {
	if os.Getenv("UPDATE_VECTORS") != "1" {
		t.Skip("set UPDATE_VECTORS=1 to regenerate " + vectorsPath)
	}
	raw, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	var vs vectors
	if err := json.Unmarshal(raw, &vs); err != nil {
		t.Fatal(err)
	}
	for i := range vs.Parse {
		vs.Parse[i].Expect = compute(vs.Parse[i])
	}
	for i := range vs.Round {
		vs.Round[i].Text = FormatMass(vs.Round[i].Value, vs.Round[i].Unit)
	}
	for i := range vs.Plural {
		vs.Plural[i].Text = Plural(vs.Plural[i].N, vs.Plural[i].Forms)
	}
	out, _ := json.MarshalIndent(vs, "", "  ")
	if err := os.WriteFile(vectorsPath, append(out, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestVectors(t *testing.T) {
	raw, err := os.ReadFile(vectorsPath)
	if err != nil {
		t.Fatal(err)
	}
	var vs vectors
	if err := json.Unmarshal(raw, &vs); err != nil {
		t.Fatal(err)
	}
	if len(vs.Parse) < 100 {
		t.Fatalf("want 100+ parse vectors, have %d", len(vs.Parse))
	}
	for _, v := range vs.Parse {
		t.Run(v.Name+"/"+v.Input, func(t *testing.T) {
			got, want := compute(v), v.Expect
			if got.Kind != want.Kind || got.Unit != want.Unit || !near(got.Qty, want.Qty) || !near(got.QtyMax, want.QtyMax) {
				t.Errorf("parse: got %+v, want %+v", got, want)
			}
			if got.Full != want.Full || got.Short != want.Short || got.WithGrams != want.WithGrams {
				t.Errorf("format: got %q/%q/%q, want %q/%q/%q", got.Full, got.Short, got.WithGrams, want.Full, want.Short, want.WithGrams)
			}
			if !nearPtr(got.Grams, want.Grams) || !nearPtr(got.GramsMax, want.GramsMax) {
				t.Errorf("grams: got %v/%v, want %v/%v", got.Grams, got.GramsMax, want.Grams, want.GramsMax)
			}
		})
	}
	for _, v := range vs.Round {
		if got := FormatMass(v.Value, v.Unit); got != v.Text {
			t.Errorf("FormatMass(%v, %s) = %q, want %q", v.Value, v.Unit, got, v.Text)
		}
	}
	for _, v := range vs.Plural {
		if got := Plural(v.N, v.Forms); got != v.Text {
			t.Errorf("Plural(%v) = %q, want %q", v.N, got, v.Text)
		}
	}
}

// TestSourceLinesCovered checks that every real povarenok line is in the vectors.
func TestSourceLinesCovered(t *testing.T) {
	f, err := os.Open("testdata/povarenok_ingredient_lines.tsv")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	raw, _ := os.ReadFile(vectorsPath)
	var vs vectors
	if err := json.Unmarshal(raw, &vs); err != nil {
		t.Fatal(err)
	}
	have := map[string]bool{}
	for _, v := range vs.Parse {
		have[v.Name+"\t"+v.Input] = true
	}
	sc := bufio.NewScanner(f)
	n := 0
	for sc.Scan() {
		line := sc.Text()
		if strings.HasPrefix(line, "#") || strings.HasPrefix(line, "kind\t") {
			continue
		}
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		n++
		if !have[parts[2]+"\t"+parts[1]] {
			t.Errorf("line not in vectors: %q", line)
		}
	}
	if n < 100 {
		t.Fatalf("only %d source lines", n)
	}
}

func TestParseNeverPanics(t *testing.T) {
	for _, in := range []string{"", " ", "&#;", "&#99999999999;", "1/0", "9999999999999999999999 г", "-", "2-", "\\", "½½", "1...", "ёё", "3-1 г", "1 \x00 г", "&bogus;"} {
		a := Parse(in)
		_ = Format(Scale(a, 2), false)
		_ = FormatWithGrams(a, true, 5, 1)
	}
}

func TestExplicitCases(t *testing.T) {
	g, ok := Grams(Parse("2 зубчика").Qty, "clove", 5, 0)
	if !ok || g != 10 {
		t.Errorf("clove grams = %v %v", g, ok)
	}
	if Parse("по вкусу").Kind != KindToTaste || Parse("Соль по вкусу").Kind != KindToTaste {
		t.Error("to taste")
	}
	if got := Format(Parse("2-3 ст. л."), false); got != "2–3 ст. л." {
		t.Errorf("range = %q", got)
	}
}

func TestDefaultGramsAndOverridableUnit(t *testing.T) {
	for _, u := range []string{"pinch", "bunch", "can", "pack", "packet", "box", "bottle", "drop", "sprig"} {
		if g, ok := DefaultGrams(u); !ok || g <= 0 {
			t.Errorf("DefaultGrams(%q) = %v, %v; want a positive weight", u, g, ok)
		}
		if !OverridableUnit(u) {
			t.Errorf("OverridableUnit(%q) = false", u)
		}
	}
	for _, u := range []string{"g", "kg", "ml", "l", "tsp", "tbsp", "glass", "pcs", "", "nope"} {
		if _, ok := DefaultGrams(u); ok {
			t.Errorf("DefaultGrams(%q) is defined; a mass, volume, spoon or piece needs none", u)
		}
		if OverridableUnit(u) {
			t.Errorf("OverridableUnit(%q) = true", u)
		}
	}
	// A piece-like unit without a default still takes an ingredient weight.
	for _, u := range []string{"clove", "head", "slice"} {
		if !OverridableUnit(u) {
			t.Errorf("OverridableUnit(%q) = false", u)
		}
	}
}

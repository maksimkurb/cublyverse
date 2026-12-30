package importer

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

func TestRecognizeTypo(t *testing.T) {
	id := func(n byte) pgtype.UUID { return pgtype.UUID{Bytes: [16]byte{n}, Valid: true} }
	m := NewMatcher([]db.FoodIngredientDictionaryRow{
		{ID: id(1), Name: "картофель"},
		{ID: id(2), Name: "мука"},
		{ID: id(3), Name: "сметана"},
		{ID: id(4), Name: "сметанка"},
	}, nil)
	cases := []struct {
		typed string
		want  byte
	}{
		{"картофел", 1},
		{"катрофель", 1},
		{"картофнль", 1},
		{"кортофнль", 1},
		{"щука", 0},
		{"мукк", 0},
		{"сметанна", 0},
		{"парашют", 0},
	}
	for _, tc := range cases {
		got, ok := m.RecognizeTypo(tc.typed)
		if ok != (tc.want != 0) || (ok && got != id(tc.want)) {
			t.Errorf("%q: got %v %v, want ingredient %d", tc.typed, got.Bytes[0], ok, tc.want)
		}
	}
}

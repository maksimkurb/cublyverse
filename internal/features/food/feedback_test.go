package food

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

// parseFeedbackReason is pure: table-driven without a database.
func TestParseFeedbackReason(t *testing.T) {
	id := "0e1b9c2e-6b3a-4f1e-9c2d-1a2b3c4d5e6f"
	var want pgtype.UUID
	if err := want.Scan(id); err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		name   string
		value  string
		names  string
		reason string
		tag    string
		text   string
		listed bool
		bad    bool
	}{
		{"empty", "", "", "", "", "", false, false},
		{"fatty", "fatty", "", "fatty", "fatty", "жирно", true, false},
		{"long", "long", "", "long", "long", "долго", true, false},
		{"spicy", "spicy", "", "spicy", "spicy", "остро", true, false},
		{"dislike", "dislike:" + id, "свинина", "dislike:" + id, "ing:" + id, "не люблю свинина", true, false},
		{"free text", "too salty", "", "", "", "", false, true},
		{"unknown code", "crispy", "", "", "", "", false, true},
		{"dislike garbage", "dislike:xxx", "", "", "", "", false, true},
		{"dislike empty", "dislike:", "", "", "", "", false, true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseFeedbackReason(tc.value, tc.names)
			if tc.bad {
				if err == nil {
					t.Fatalf("parse(%q) = %+v, want an error", tc.value, got)
				}
				return
			}
			if err != nil {
				t.Fatalf("parse(%q) = %v, want nil", tc.value, err)
			}
			if got.reason != tc.reason || got.tag != tc.tag || got.text != tc.text || got.listed != tc.listed {
				t.Errorf("parse(%q) = %+v, want reason %q tag %q text %q listed %v",
					tc.value, got, tc.reason, tc.tag, tc.text, tc.listed)
			}
			if tc.name == "dislike" && got.ingredient != want {
				t.Errorf("ingredient = %v, want %v", got.ingredient, want)
			}
		})
	}
}

package food_test

import (
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
)

func TestDisplayPhoto(t *testing.T) {
	photo := "https://example.com/borsch.jpg"
	sign := func(raw string) string { return "/api/v1/images?s=signed-for-" + raw }
	refused := func(raw string) string { return "" }

	cases := []struct {
		name   string
		source string
		raw    *string
		sign   func(string) string
		want   *string
	}{
		{name: "povarenok without photo gets the placeholder", source: "povarenok", want: str(food.PhotoPlaceholder)},
		{name: "catalogue without photo gets the placeholder without a proxy", source: "povarenok", raw: nil, want: str(food.PhotoPlaceholder)},
		{name: "povarenok with photo is proxied", source: "povarenok", raw: &photo, sign: sign, want: str("/api/v1/images?s=signed-for-" + photo)},
		{name: "povarenok with photo but without a proxy is nil", source: "povarenok", raw: &photo, want: nil},
		{name: "stored photo is proxied", source: "manual", raw: &photo, sign: sign, want: str("/api/v1/images?s=signed-for-" + photo)},
		{name: "space recipe without photo is nil", source: "manual", sign: sign, want: nil},
		{name: "missing proxy is nil", source: "manual", raw: &photo, want: nil},
		{name: "refused photo is nil", source: "manual", raw: &photo, sign: refused, want: nil},
		{name: "future source with photo is proxied", source: "eda", raw: &photo, sign: sign, want: str("/api/v1/images?s=signed-for-" + photo)},
		{name: "future source without photo gets the placeholder", source: "eda", sign: sign, want: str(food.PhotoPlaceholder)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := food.DisplayPhoto(tc.source, tc.raw, tc.sign)
			if tc.want == nil {
				if got != nil {
					t.Fatalf("DisplayPhoto(%q) = %q, want nil", tc.source, *got)
				}
				return
			}
			if got == nil || *got != *tc.want {
				t.Fatalf("DisplayPhoto(%q) = %v, want %q", tc.source, got, *tc.want)
			}
		})
	}
}

func TestDisplayStepPhoto(t *testing.T) {
	photo := "https://example.com/step1.jpg"
	sign := func(raw string) string { return "/api/v1/images?s=signed-for-" + raw }

	if got := food.DisplayStepPhoto(&photo, sign); got == nil || *got != "/api/v1/images?s=signed-for-"+photo {
		t.Fatalf("step photo = %v, want it proxied", got)
	}
	if got := food.DisplayStepPhoto(nil, sign); got != nil {
		t.Fatalf("missing step photo = %q, want nil", *got)
	}
	if got := food.DisplayStepPhoto(&photo, nil); got != nil {
		t.Fatalf("step photo without proxy = %q, want nil", *got)
	}
	// Steps never get the recipe placeholder.
	if got := food.DisplayStepPhoto(nil, sign); got != nil && *got == food.PhotoPlaceholder {
		t.Fatalf("step photo = placeholder, want nil")
	}
}

func TestDisplayExtraPhotos(t *testing.T) {
	one := "https://example.com/extra1.jpg"
	two := "https://example.com/extra2.jpg"
	sign := func(raw string) string {
		if raw == two {
			return ""
		}
		return "/api/v1/images?s=signed-for-" + raw
	}
	got := food.DisplayExtraPhotos([]string{one, "", two}, sign)
	if len(got) != 1 || got[0] != "/api/v1/images?s=signed-for-"+one {
		t.Fatalf("extra photos = %q, want only the signed first one", got)
	}
	if got := food.DisplayExtraPhotos([]string{one}, nil); len(got) != 0 {
		t.Fatalf("extra photos without a proxy = %q, want none", got)
	}
	if got := food.DisplayExtraPhotos(nil, sign); got == nil || len(got) != 0 {
		t.Fatalf("extra photos nil = %q, want an empty list", got)
	}
}

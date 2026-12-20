package food

import (
	"regexp"
	"strings"
)

// PhotoPlaceholder is the stable photo marker the API returns for catalogue
// recipes that carry no photo. Catalogue photos come from the dataset
// (povarenok `main_image_url`, an https address on the povarenok.ru host;
// anything else is rejected at import and stored as NULL) and are fetched
// on view through the imageproxy, which sends a browser User-Agent: the
// site answers 403 to other agents but 200 to a browser one, and
// robots.txt allows the image paths. It is a WebApp asset path, not an
// imageproxy address.
const PhotoPlaceholder = "food/placeholder.svg"

// povarenokThumb matches the size suffix of a povarenok cache thumbnail
// (`…/data/cache/2018apr/02/48/2307206_59692-710x550x.jpg`, `…-300x0.jpg`);
// the same path without the suffix is the original picture.
var povarenokThumb = regexp.MustCompile(`^(https://(?:www\.)?povarenok\.ru/data/cache/.+?)-\d+x\d*x?(\.(?:jpe?g|png))$`)

// FullSizePhoto maps a povarenok thumbnail address to the original picture:
// the dataset stores the 300-pixel step thumbnails and the 710x550 recipe
// ones, which look blurry on a phone. Other addresses are returned as they are.
func FullSizePhoto(raw string) string {
	if m := povarenokThumb.FindStringSubmatch(raw); m != nil {
		return m[1] + m[2]
	}
	if strings.HasPrefix(raw, "https://www.povarenok.ru/images/recipes/step/small/") {
		return strings.Replace(raw, "/step/small/", "/step/", 1)
	}
	return raw
}

// DisplayPhoto maps a stored recipe photo to the address the client shows:
// the proxied address for a stored photo, the placeholder for a catalogue
// recipe without one, nil for a space recipe without one. sign is the
// imageproxy signer (nil when the proxy is not configured); a photo the
// proxy refuses to sign becomes nil, so the client's device never fetches
// the source site directly.
func DisplayPhoto(source string, raw *string, sign func(string) string) *string {
	if raw == nil {
		if source == "manual" {
			return nil
		}
		out := PhotoPlaceholder
		return &out
	}
	return DisplayStepPhoto(raw, sign)
}

// DisplayExtraPhotos maps the stored article photos to the addresses the
// client shows, in order: each extra photo is signed like a step photo, and
// one the proxy refuses (or cannot sign at all) is omitted, so the client
// never fetches the source site directly.
func DisplayExtraPhotos(raw []string, sign func(string) string) []string {
	out := make([]string, 0, len(raw))
	for _, r := range raw {
		if r == "" {
			continue
		}
		if p := DisplayStepPhoto(&r, sign); p != nil {
			out = append(out, *p)
		}
	}
	return out
}

// DisplayStepPhoto maps a stored step photo to the address the client shows:
// the proxied address when the step stored one, nil otherwise. Steps never
// get the recipe placeholder: a step without a photo shows its text only.
func DisplayStepPhoto(raw *string, sign func(string) string) *string {
	if raw == nil || sign == nil {
		return nil
	}
	if proxied := sign(*raw); proxied != "" {
		return &proxied
	}
	return nil
}

// StoredPhotoURL maps a stored-photo sentinel (recipe-photo:<workspace>:<id>,
// written by the URL importer) to the scoped endpoint address the client
// shows. It returns "" for anything that is not a sentinel.
func StoredPhotoURL(raw string) string {
	rest, ok := strings.CutPrefix(raw, StoredPhotoPrefix)
	if !ok {
		return ""
	}
	ws, id, found := strings.Cut(rest, ":")
	if !found || ws == "" || id == "" {
		return ""
	}
	return "/api/v1/workspaces/" + ws + "/food/recipe-photos/" + id
}

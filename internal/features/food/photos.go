package food

// PhotoPlaceholder is the stable photo marker the API returns for catalogue
// recipes that carry no photo. Catalogue photos come from the dataset
// (povarenok `main_image_url`, an https address on the povarenok.ru host;
// anything else is rejected at import and stored as NULL) and are fetched
// on view through the imageproxy, which sends a browser User-Agent: the
// site answers 403 to other agents but 200 to a browser one, and
// robots.txt allows the image paths. It is a WebApp asset path, not an
// imageproxy address.
const PhotoPlaceholder = "food/placeholder.svg"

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

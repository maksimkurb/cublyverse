package food

// PhotoPlaceholder is the stable photo marker the API returns for catalogue
// sources that never carry photos. The povarenok site answers 403 to our
// requests (DESIGN §3), so its image_url stays NULL and nothing is ever
// fetched or signed for it; the client renders this marker instead. It is a
// WebApp asset path, not an imageproxy address.
const PhotoPlaceholder = "food/placeholder.svg"

// photoPlaceholderSource reports whether recipes of the source never carry
// photos and get the placeholder instead of a proxied address.
func photoPlaceholderSource(source string) bool {
	return source == "povarenok"
}

// DisplayPhoto maps a stored recipe photo to the address the client shows:
// the placeholder for sources without photos, the proxied address for a
// stored photo, nil when there is nothing to show. sign is the imageproxy
// signer (nil when the proxy is not configured); a photo the proxy refuses
// to sign becomes nil, so the client's device never fetches the source site
// directly.
func DisplayPhoto(source string, raw *string, sign func(string) string) *string {
	if photoPlaceholderSource(source) {
		out := PhotoPlaceholder
		return &out
	}
	return DisplayStepPhoto(raw, sign)
}

// DisplayStepPhoto maps a stored step photo to the address the client shows:
// the proxied address when the step stored one, nil otherwise. Steps never
// get the placeholder: a step without a photo shows its text only.
func DisplayStepPhoto(raw *string, sign func(string) string) *string {
	if raw == nil || sign == nil {
		return nil
	}
	if proxied := sign(*raw); proxied != "" {
		return &proxied
	}
	return nil
}

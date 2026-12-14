package httpapi

import (
	"net/http/httptest"
	"testing"
)

// TestIsSameOriginBinaryUpload: the voice stream's raw PCM upload passes the
// CSRF rule only for our own page's octet-stream POST; everything a
// cross-site attacker could send stays refused.
func TestIsSameOriginBinaryUpload(t *testing.T) {
	tests := []struct {
		name        string
		path        string
		method      string
		contentType string
		origin      string
		referer     string
		want        bool
	}{
		{"own page stream", "/api/v1/workspaces/w/food/voice/stream", "POST", "application/octet-stream", "https://verse.cubly.ru", "", true},
		{"own page PCM stream", "/api/v1/workspaces/w/food/voice/stream", "POST", "audio/L16; rate=16000; channels=1", "https://verse.cubly.ru", "", true},
		{"referer fallback", "/api/v1/workspaces/w/food/voice/stream", "POST", "application/octet-stream", "", "https://verse.cubly.ru/app/food", true},
		{"cross-site origin", "/api/v1/workspaces/w/food/voice/stream", "POST", "application/octet-stream", "https://evil.example", "", false},
		{"no origin at all", "/api/v1/workspaces/w/food/voice/stream", "POST", "application/octet-stream", "", "", false},
		{"json is handled by the json rule", "/api/v1/workspaces/w/food/voice/stream", "POST", "application/json", "https://verse.cubly.ru", "", false},
		{"other path stays json-only", "/api/v1/workspaces/w/food/voice", "POST", "application/octet-stream", "https://verse.cubly.ru", "", false},
		{"html form content type", "/api/v1/workspaces/w/food/voice/stream", "POST", "application/x-www-form-urlencoded", "https://verse.cubly.ru", "", false},
		{"multipart form content type", "/api/v1/workspaces/w/food/voice/stream", "POST", "multipart/form-data; boundary=x", "https://verse.cubly.ru", "", false},
		{"plain text form content type", "/api/v1/workspaces/w/food/voice/stream", "POST", "text/plain", "https://verse.cubly.ru", "", false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest(tc.method, tc.path, nil)
			r.Host = "verse.cubly.ru"
			if tc.contentType != "" {
				r.Header.Set("Content-Type", tc.contentType)
			}
			if tc.origin != "" {
				r.Header.Set("Origin", tc.origin)
			}
			if tc.referer != "" {
				r.Header.Set("Referer", tc.referer)
			}
			if got := isSameOriginBinaryUpload(r); got != tc.want {
				t.Fatalf("isSameOriginBinaryUpload = %v, want %v", got, tc.want)
			}
		})
	}
}

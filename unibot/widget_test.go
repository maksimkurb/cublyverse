package unibot

import (
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

// incompressibleHTML builds a valid document whose payload is base64 of
// pseudo-random bytes: zlib cannot shrink it much, which is what the compressed
// limit test needs.
func incompressibleHTML(payload int) string {
	var b strings.Builder
	b.WriteString("<div>")
	seed := []byte("unibot-widget-test")
	for written := 0; written < payload; {
		seed = sha256Sum(seed)
		chunk := base64.StdEncoding.EncodeToString(seed)
		if written+len(chunk) > payload {
			chunk = chunk[:payload-written]
		}
		b.WriteString(chunk)
		written += len(chunk)
	}
	b.WriteString("</div>")
	return b.String()
}

func sha256Sum(in []byte) []byte {
	sum := sha256.Sum256(in)
	return sum[:]
}

func TestValidateWidget(t *testing.T) {
	valid := Widget{
		HTML:         "<h3>Список</h3><button>Купить</button>",
		Caption:      "Список «Купить»",
		AllowQueries: true,
		ChatData:     `{"rows":[]}`,
		PublicData:   `{"v":1}`,
		Width:        320,
		Height:       240,
	}
	tests := []struct {
		name    string
		widget  Widget
		wantErr string
	}{
		{name: "valid", widget: valid},
		{name: "minimal", widget: Widget{HTML: "<b>x</b>"}},
		{name: "empty html", widget: Widget{}, wantErr: "html is required"},
		{name: "nul", widget: Widget{HTML: "<b>x</b>\x00"}, wantErr: "NUL"},
		{name: "invalid utf8", widget: Widget{HTML: string([]byte{0xff, 0xfe})}, wantErr: "UTF-8"},
		{
			name:    "html over 32768 bytes",
			widget:  Widget{HTML: strings.Repeat("a", MaxWidgetHTMLBytes+1)},
			wantErr: "max 32768",
		},
		{
			name:    "compressed over 4096 bytes",
			widget:  Widget{HTML: incompressibleHTML(8000)},
			wantErr: "compresses to",
		},
		{
			name:    "caption over 1024 characters",
			widget:  Widget{HTML: "<b>x</b>", Caption: strings.Repeat("я", MaxWidgetCaptionChars+1)},
			wantErr: "caption",
		},
		{
			name:    "chat data over 1024 bytes",
			widget:  Widget{HTML: "<b>x</b>", ChatData: strings.Repeat("x", MaxWidgetDataBytes+1)},
			wantErr: "chat data",
		},
		{
			name:    "public data over 1024 bytes",
			widget:  Widget{HTML: "<b>x</b>", PublicData: strings.Repeat("x", MaxWidgetDataBytes+1)},
			wantErr: "public data",
		},
		{
			name:    "negative size",
			widget:  Widget{HTML: "<b>x</b>", Width: -1},
			wantErr: "negative",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := ValidateWidget(tt.widget)
			if tt.wantErr == "" {
				if err != nil {
					t.Fatalf("ValidateWidget() = %v, want nil", err)
				}
				return
			}
			if err == nil || !strings.Contains(err.Error(), tt.wantErr) {
				t.Fatalf("ValidateWidget() = %v, want an error containing %q", err, tt.wantErr)
			}
		})
	}
}

func TestValidateWidgetAcceptsTheExactLimits(t *testing.T) {
	// A document that is small enough after compression fills the HTML limit
	// exactly; the caption is exactly 1024 characters and the state exactly
	// 1024 bytes.
	html := "<b>" + strings.Repeat("a", MaxWidgetHTMLBytes-len("<b></b>")) + "</b>"
	widget := Widget{
		HTML:     html,
		Caption:  strings.Repeat("я", MaxWidgetCaptionChars),
		ChatData: strings.Repeat("x", MaxWidgetDataBytes),
	}
	if got := len(html); got != MaxWidgetHTMLBytes {
		t.Fatalf("html is %d bytes, test wants exactly %d", got, MaxWidgetHTMLBytes)
	}
	if err := ValidateWidget(widget); err != nil {
		t.Fatalf("ValidateWidget() at the limits = %v, want nil", err)
	}
}

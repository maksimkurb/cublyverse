package unibot

import (
	"bytes"
	"compress/zlib"
	"errors"
	"fmt"
	"unicode/utf8"
)

// Widget limits of the Telegram Bot API (10.4). They are checked before a
// transport is called, so an oversized widget fails with a clear error
// instead of a messenger response.
const (
	// MaxWidgetHTMLBytes is the UTF-8 size limit of the widget document.
	MaxWidgetHTMLBytes = 32768
	// MaxWidgetCompressedBytes is the limit after zlib level 9 compression.
	MaxWidgetCompressedBytes = 4096
	// MaxWidgetDataBytes bounds ChatData and PublicData.
	MaxWidgetDataBytes = 1024
	// MaxWidgetCaptionChars bounds Caption in characters, not bytes.
	MaxWidgetCaptionChars = 1024
	// MaxWidgetQueryBytes bounds the data a widget sends with request().
	MaxWidgetQueryBytes = 64
	// MaxWidgetAnswerBytes bounds the data of one answer.
	MaxWidgetAnswerBytes = 1024
)

// Widget is an interactive HTML widget attached to a message (Telegram Bot API
// 10.4): one self-contained HTML document plus the state the bot may change
// later. The code is immutable after sending; ChatData is per message and can
// be rewritten by the bot, PublicData is shared by every message showing the
// widget.
type Widget struct {
	// HTML is the complete document with inline CSS and JavaScript. It must
	// not contain NUL and must fit both size limits.
	HTML string
	// Caption is the plain-text caption shown under (or above) the widget. It
	// is also what messengers without widget support show instead.
	Caption string
	// AllowQueries lets the widget send requests to the bot.
	AllowQueries bool
	// ChatData is the per-message state, read by the widget as chatData.
	ChatData string
	// PublicData is the state shared by every message showing the widget.
	PublicData string
	// Width and Height are size anchors in logical pixels; 0 is automatic.
	Width  int
	Height int
	// IsShared creates a shared widget: one server object shown by many
	// messages. Cublyverse uses static widgets only.
	IsShared bool
}

// ValidateWidget checks the widget against the Bot API limits: non-empty
// valid UTF-8 HTML without NUL, at most MaxWidgetHTMLBytes and
// MaxWidgetCompressedBytes after zlib level 9, the caption, the state and the
// size anchors.
func ValidateWidget(w Widget) error {
	if w.HTML == "" {
		return errors.New("widget html is required")
	}
	if !utf8.ValidString(w.HTML) {
		return errors.New("widget html is not valid UTF-8")
	}
	if len(w.HTML) > MaxWidgetHTMLBytes {
		return fmt.Errorf("widget html is %d bytes, max %d", len(w.HTML), MaxWidgetHTMLBytes)
	}
	for i, r := range w.HTML {
		if r == 0 {
			return fmt.Errorf("widget html contains NUL at byte %d", i)
		}
	}
	compressed, err := CompressWidgetHTML(w.HTML)
	if err != nil {
		return fmt.Errorf("compress widget html: %w", err)
	}
	if len(compressed) > MaxWidgetCompressedBytes {
		return fmt.Errorf("widget html compresses to %d bytes, max %d", len(compressed), MaxWidgetCompressedBytes)
	}
	if utf8.RuneCountInString(w.Caption) > MaxWidgetCaptionChars {
		return fmt.Errorf("widget caption is %d characters, max %d", utf8.RuneCountInString(w.Caption), MaxWidgetCaptionChars)
	}
	if len(w.ChatData) > MaxWidgetDataBytes {
		return fmt.Errorf("widget chat data is %d bytes, max %d", len(w.ChatData), MaxWidgetDataBytes)
	}
	if len(w.PublicData) > MaxWidgetDataBytes {
		return fmt.Errorf("widget public data is %d bytes, max %d", len(w.PublicData), MaxWidgetDataBytes)
	}
	if w.Width < 0 || w.Height < 0 {
		return errors.New("widget width and height cannot be negative")
	}
	return nil
}

// CompressWidgetHTML compresses the document the way the server measures it:
// zlib at the maximum compression level.
func CompressWidgetHTML(html string) ([]byte, error) {
	var buf bytes.Buffer
	writer, err := zlib.NewWriterLevel(&buf, zlib.BestCompression)
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write([]byte(html)); err != nil {
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

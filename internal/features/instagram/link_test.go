package instagram

import (
	"errors"
	"testing"
)

func TestParseLink(t *testing.T) {
	ok := func(code string, slide int) Link { return Link{Code: code, Slide: slide} }
	tests := []struct {
		raw  string
		want Link
		err  error
	}{
		{raw: "https://www.instagram.com/reel/Abc_12-x/", want: ok("Abc_12-x", 0)},
		{raw: "https://instagram.com/reels/AAAAAAA", want: ok("AAAAAAA", 0)},
		{raw: "http://www.instagram.com/p/AAAAAAA/?igsh=xyz", want: ok("AAAAAAA", 0)},
		{raw: "https://WWW.Instagram.COM/tv/AAAAAAA/", want: ok("AAAAAAA", 0)},
		{raw: "www.instagram.com/reel/AAAAAAA", want: ok("AAAAAAA", 0)},
		{raw: "instagram.com/some.name/reel/AAAAAAA/", want: ok("AAAAAAA", 0)},
		{raw: "https://www.instagram.com/p/AAAAAAA/?img_index=3&igsh=1", want: ok("AAAAAAA", 3)},
		{raw: "https://www.instagram.com/p/AAAAAAA/?img_index=-1", want: ok("AAAAAAA", 0)},
		{raw: "https://www.instagram.com/p/AAAAAAA/?img_index=999999", want: ok("AAAAAAA", 0)},
		{raw: "https://www.instagram.com/share/reel/AAAAAAA", err: ErrShareLink},
		{raw: "https://www.instagram.com/share/AAAAAAA", err: ErrShareLink},
		{raw: "https://www.instagram.com/stories/someone/123456789/", err: ErrUnsupportedLink},
		{raw: "https://www.instagram.com/someone/", err: ErrUnsupportedLink},
		{raw: "https://www.instagram.com/", err: ErrUnsupportedLink},
		{raw: "https://www.instagram.com/reels/audio/123456789/", err: ErrUnsupportedLink},
		{raw: "https://www.instagram.com/explore/tags/food/", err: ErrUnsupportedLink},
		{raw: "https://www.instagram.com/reel/abc/", err: ErrUnsupportedLink},
		{raw: "https://www.instagram.com/reel/AAAA%2FAAA/", err: ErrUnsupportedLink},
		{raw: "https://instagram.com.evil.example/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "https://evil.example/instagram.com/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "evil.example/instagram.com/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "https://user@www.instagram.com/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "https://www.instagram.com:8443/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "https://127.0.0.1/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "ftp://www.instagram.com/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "https://m.instagram.com/reel/AAAAAAA", err: ErrNotInstagram},
		{raw: "http://[::1", err: ErrNotInstagram},
	}
	for _, tt := range tests {
		t.Run(tt.raw, func(t *testing.T) {
			got, err := ParseLink(tt.raw)
			if !errors.Is(err, tt.err) || got != tt.want {
				t.Fatalf("ParseLink = %+v, %v; want %+v, %v", got, err, tt.want, tt.err)
			}
		})
	}
}

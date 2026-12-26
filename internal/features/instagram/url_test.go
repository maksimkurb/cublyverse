package instagram

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	unibot "github.com/maksimkurb/cublyverse/unibot"
)

func urlRig(t *testing.T, size int64) *rig {
	t.Helper()
	r := newRig(t)
	r.s.size = func(context.Context, string) (int64, error) { return size, nil }
	return r
}

func TestURLRouteGuest(t *testing.T) {
	r := urlRig(t, maxURLBytes)
	expect(t, r.submit(t, request("q1")), "answer q1 "+textLoading, "replace inline url:best.mp4")
	if len(r.downloads) != 0 {
		t.Fatalf("downloads = %q", r.downloads)
	}
	v := r.messenger.videos[0]
	if v.Width != 0 || v.Height != 0 || v.Duration != 0 || v.CaptionHTML != wantCaption {
		t.Fatalf("video = %+v", v)
	}
	// A repeat reuses the address without asking Instagram.
	expect(t, r.submit(t, request("q2")), "answer q2 "+textLoading, "replace inline url:best.mp4")
	if r.extractor.calls != 1 {
		t.Fatalf("extractions = %d, want 1", r.extractor.calls)
	}
	r.now = r.now.Add(urlTTL)
	r.submit(t, request("q3"))
	if r.extractor.calls != 2 {
		t.Fatalf("extractions = %d after expiry, want 2", r.extractor.calls)
	}
}

func TestURLRoutePrivateStoresTheFile(t *testing.T) {
	r := urlRig(t, 1)
	expect(t, r.submit(t, request("")),
		"send 42 "+textLoading,
		"sendVideo 42 url:best.mp4 silent=false",
		"delete text",
	)
	if got := r.cache.rows[Link{Code: testCode}].File.ID; got != "by-url" {
		t.Fatalf("cached file = %q", got)
	}
	expect(t, r.submit(t, request("q")), "answerVideo q file:by-url")
}

func TestURLRouteNoSoundLine(t *testing.T) {
	r := urlRig(t, 1)
	r.extractor.post.Items[0].NoAudio = true
	r.submit(t, request("q"))
	if got := r.messenger.videos[0].CaptionHTML; !strings.HasSuffix(got, "\n"+captionSilent) {
		t.Fatalf("caption = %q", got)
	}
}

func TestUploadWhenTooLargeOrUnknown(t *testing.T) {
	for name, size := range map[string]func(context.Context, string) (int64, error){
		"too large": func(context.Context, string) (int64, error) { return maxURLBytes + 1, nil },
		"unknown":   func(context.Context, string) (int64, error) { return 0, errors.New("unknown") },
	} {
		t.Run(name, func(t *testing.T) {
			r := newRig(t)
			r.s.size = size
			expect(t, r.submit(t, request("q")),
				"answer q "+textLoading, "sendVideo 42 path silent=true", "replace inline file:new", "delete video")
		})
	}
}

// failURL makes every delivery by address return err.
func failURL(r *rig, err error) {
	r.messenger.fail = func(_ string, v unibot.Video) error {
		if v.URL != "" {
			return err
		}
		return nil
	}
}

func TestRejectedURLFallsBackToUpload(t *testing.T) {
	r := urlRig(t, 1)
	failURL(r, unibot.ErrURLRejected)
	expect(t, r.submit(t, request("q")),
		"answer q "+textLoading, "replace inline url:best.mp4",
		"sendVideo 42 path silent=true", "replace inline file:new", "delete video")

	r = urlRig(t, 1)
	failURL(r, unibot.ErrURLRejected)
	expect(t, r.submit(t, request("")),
		"send 42 "+textLoading, "sendVideo 42 url:best.mp4 silent=false",
		"sendVideo 42 path silent=false", "delete text")
}

func TestRejectedCachedURLIsExtractedAgain(t *testing.T) {
	r := urlRig(t, 1)
	r.submit(t, request("q1"))
	failURL(r, unibot.ErrURLRejected)
	calls := r.submit(t, request("q2"))
	expect(t, calls,
		"answer q2 "+textLoading, "replace inline url:best.mp4", // the cached address
		"replace inline url:best.mp4", // a fresh one
		"sendVideo 42 path silent=true", "replace inline file:new", "delete video")
	if r.extractor.calls != 2 {
		t.Fatalf("extractions = %d, want 2", r.extractor.calls)
	}
}

func TestOtherURLErrorsDoNotFallBack(t *testing.T) {
	for name, err := range map[string]error{
		"blocked":           unibot.ErrChatUnavailable,
		"message not found": errors.New("telegram editMessageMedia: message to edit not found"),
	} {
		t.Run(name, func(t *testing.T) {
			r := urlRig(t, 1)
			failURL(r, err)
			calls := r.submit(t, request("q"))
			want := 4 // with the reason in the private chat
			if name == "blocked" {
				want = 3
			}
			if len(calls) != want || !strings.HasPrefix(calls[2], "edit inline ") || len(r.downloads) != 0 {
				t.Fatalf("calls = %q downloads = %q", calls, r.downloads)
			}
		})
	}
}

func TestTimeout(t *testing.T) {
	timeout := fmt.Errorf("telegram sendVideo: %w", context.DeadlineExceeded)
	// The video may have arrived: never send it a second time.
	r := urlRig(t, 1)
	failURL(r, timeout)
	expect(t, r.submit(t, request("")),
		"send 42 "+textLoading, "sendVideo 42 url:best.mp4 silent=false", "edit text reason")

	// Replacing a guest message again is safe.
	r = urlRig(t, 1)
	failURL(r, timeout)
	expect(t, r.submit(t, request("q")),
		"answer q "+textLoading, "replace inline url:best.mp4",
		"sendVideo 42 path silent=true", "replace inline file:new", "delete video")
}

func TestURLCache(t *testing.T) {
	now := time.Unix(1_700_000_000, 0)
	address := func(expires time.Time) string {
		return fmt.Sprintf("https://v.fbcdn.net/v.mp4?oe=%X", expires.Unix())
	}
	var c urlCache
	link := Link{Code: testCode}

	c.put(link, address(now.Add(10*time.Minute)), "c", now)
	if _, ok := c.get(link, now.Add(4*time.Minute)); !ok {
		t.Fatal("the address is gone too early")
	}
	if _, ok := c.get(link, now.Add(5*time.Minute)); ok {
		t.Fatal("the address outlives its signature")
	}
	c.put(link, address(now.Add(time.Minute)), "c", now)
	if _, ok := c.get(link, now); ok {
		t.Fatal("an address about to expire is kept")
	}
	c.put(link, address(now.Add(100*time.Hour)), "c", now)
	if _, ok := c.get(link, now.Add(urlTTL)); ok {
		t.Fatal("the address is kept longer than an hour")
	}
	for i := range urlCacheSize + 10 {
		c.put(Link{Code: testCode, Slide: i}, "https://v.fbcdn.net/v.mp4", "c", now.Add(time.Duration(i)*time.Millisecond))
	}
	if len(c.entries) != urlCacheSize {
		t.Fatalf("entries = %d", len(c.entries))
	}
}

func TestSize(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodHead {
			t.Errorf("method = %s", r.Method)
		}
		w.Header().Set("Content-Type", "video/mp4")
		switch r.URL.Path {
		case "/ok":
			w.Header().Set("Content-Length", "123")
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			w.Header().Set("Content-Length", "1")
		case "/foreign":
			http.Redirect(w, r, "http://evil.example/ok", http.StatusFound)
		}
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	d := newDownloaderWith(func(u *url.URL) bool { return u.Host == host }, nil)

	if size, err := d.Size(context.Background(), server.URL+"/ok"); err != nil || size != 123 {
		t.Fatalf("Size = %d, %v", size, err)
	}
	for _, raw := range []string{server.URL + "/unknown", server.URL + "/html", server.URL + "/foreign", "http://evil.example/ok"} {
		if _, err := d.Size(context.Background(), raw); err == nil {
			t.Errorf("%s: no error", raw)
		}
	}
}

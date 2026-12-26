package instagram

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCDNAddress(t *testing.T) {
	for raw, want := range map[string]bool{
		"https://video.cdn.fbcdn.net/v.mp4":       true,
		"https://scontent.cdninstagram.com/v.mp4": true,
		"https://VIDEO.FBCDN.NET:443/v.mp4":       true,
		"http://video.fbcdn.net/v.mp4":            false,
		"https://video.fbcdn.net:8443/v.mp4":      false,
		"https://u@video.fbcdn.net/v.mp4":         false,
		"https://fbcdn.net/v.mp4":                 false,
		"https://evilfbcdn.net/v.mp4":             false,
		"https://fbcdn.net.evil.example/v.mp4":    false,
		"https://127.0.0.1/v.mp4":                 false,
	} {
		u, err := url.Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		if got := cdnAddress(u); got != want {
			t.Errorf("cdnAddress(%s) = %v, want %v", raw, got, want)
		}
	}
}

func TestDownload(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "video/mp4")
		switch r.URL.Path {
		case "/ok":
			_, _ = io.WriteString(w, "12345")
		case "/redirect":
			http.Redirect(w, r, "/ok", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		case "/foreign":
			http.Redirect(w, r, "http://evil.example/ok", http.StatusFound)
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = io.WriteString(w, "x")
		case "/big":
			w.Header().Set("Content-Length", "11")
			_, _ = io.WriteString(w, strings.Repeat("x", 11))
		case "/big-chunked":
			for range 11 {
				_, _ = io.WriteString(w, "x")
				w.(http.Flusher).Flush()
			}
		case "/broken":
			w.Header().Set("Content-Length", "8")
			_, _ = io.WriteString(w, "123")
		case "/slow":
			w.(http.Flusher).Flush()
			select {
			case <-r.Context().Done():
			case <-time.After(5 * time.Second):
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	host := strings.TrimPrefix(server.URL, "http://")
	d := newDownloaderWith(func(u *url.URL) bool { return u.Host == host }, nil)
	d.maxBytes = 10
	d.timeout = 500 * time.Millisecond

	fetch := func(path string) (int64, string, error) {
		file := filepath.Join(t.TempDir(), "v.mp4")
		size, err := d.Download(context.Background(), server.URL+path, file)
		data, _ := os.ReadFile(file)
		return size, string(data), err
	}
	for _, path := range []string{"/ok", "/redirect"} {
		if size, data, err := fetch(path); err != nil || size != 5 || data != "12345" {
			t.Errorf("%s: size %d data %q err %v", path, size, data, err)
		}
	}
	for _, path := range []string{"/loop", "/foreign", "/html", "/broken", "/slow", "/missing"} {
		_, _, err := fetch(path)
		if err == nil || errors.Is(err, errTooLarge) {
			t.Errorf("%s: err = %v", path, err)
		} else if strings.Contains(err.Error(), host) || strings.Contains(err.Error(), "evil.example") {
			t.Errorf("%s: the error carries an address: %v", path, err)
		}
	}
	for _, path := range []string{"/big", "/big-chunked"} {
		if _, _, err := fetch(path); !errors.Is(err, errTooLarge) {
			t.Errorf("%s: err = %v, want too large", path, err)
		}
	}
	if _, err := d.Download(context.Background(), "http://evil.example/ok", filepath.Join(t.TempDir(), "v")); err == nil {
		t.Error("a foreign host is fetched")
	}
}

// The name check is not enough: a name may resolve inside the network.
func TestDownloadRefusesInternalAddresses(t *testing.T) {
	server := httptest.NewTLSServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the internal server was reached")
	}))
	defer server.Close()
	d := newDownloader()
	d.allowed = func(*url.URL) bool { return true }
	_, err := d.Download(context.Background(), server.URL, filepath.Join(t.TempDir(), "v"))
	if err == nil || !strings.Contains(err.Error(), "not") {
		t.Fatalf("err = %v, want a refused address", err)
	}
}

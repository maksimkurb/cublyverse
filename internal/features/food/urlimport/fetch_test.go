package urlimport

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"syscall"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/imageproxy"
)

func permissiveControl(_, _ string, _ syscall.RawConn) error { return nil }

func TestSSRFControl(t *testing.T) {
	for _, tc := range []struct {
		addr string
		ok   bool
	}{
		{"127.0.0.1:443", false},
		{"10.0.0.5:443", false},
		{"192.168.1.1:80", false},
		{"169.254.169.254:80", false},
		{"[::1]:443", false},
		{"93.184.216.34:443", true},
		{"93.184.216.34:80", true},
		{"93.184.216.34:8080", false}, // web ports only
		{"100.64.0.1:443", false},     // CGNAT is not public
	} {
		err := imageproxy.PublicDialControl("tcp", tc.addr, nil)
		if tc.ok && err != nil {
			t.Errorf("%s: refused, want allowed (%v)", tc.addr, err)
		}
		if !tc.ok && err == nil {
			t.Errorf("%s: allowed, want refused", tc.addr)
		}
	}
}

func TestWebAddress(t *testing.T) {
	for _, tc := range []struct {
		raw string
		ok  bool
	}{
		{"https://example.ru/r", true},
		{"http://example.ru/r", true},
		{"ftp://example.ru/r", false},
		{"https://user:pass@example.ru/r", false},
		{"/relative", false},
		{"", false},
	} {
		u, err := url.Parse(tc.raw)
		if (err == nil && WebAddress(u)) != tc.ok {
			t.Errorf("%q: WebAddress mismatch", tc.raw)
		}
	}
}

func TestFetcherRoundTrip(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/page":
			fmt.Fprint(w, "<html><body>ok</body></html>")
		case "/redir":
			http.Redirect(w, r, "/page", http.StatusFound)
		case "/loop":
			http.Redirect(w, r, "/loop", http.StatusFound)
		default:
			w.WriteHeader(http.StatusTeapot)
		}
	}))
	defer srv.Close()
	f := NewFetcherWithControl(permissiveControl)
	ctx := context.Background()
	body, err := f.FetchPage(ctx, srv.URL+"/page")
	if err != nil || !strings.Contains(string(body), "ok") {
		t.Fatalf("page: %v %q", err, body)
	}
	if _, err := f.FetchPage(ctx, srv.URL+"/redir"); err != nil {
		t.Errorf("one redirect should pass: %v", err)
	}
	if _, err := f.FetchPage(ctx, srv.URL+"/loop"); err == nil {
		t.Error("redirect loop must be refused")
	}
	if _, err := f.FetchPage(ctx, srv.URL+"/missing"); err == nil {
		t.Error("non-200 must fail")
	}
	if _, err := f.FetchPage(ctx, "ftp://example.ru/x"); err == nil {
		t.Error("non-http scheme must fail")
	}
}

func TestBrowserFallbackClient(t *testing.T) {
	var sawAuth bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "Bearer secret" {
			sawAuth = true
		}
		switch {
		case r.URL.Path == "/tabs" && r.Method == http.MethodPost:
			fmt.Fprint(w, `{"tabId":"t1"}`)
		case strings.HasPrefix(r.URL.Path, "/tabs/t1/navigate"):
			fmt.Fprint(w, `{}`)
		case strings.HasPrefix(r.URL.Path, "/tabs/t1/evaluate"):
			fmt.Fprint(w, `{"result":"<html><body>rendered</body></html>"}`)
		default:
			fmt.Fprint(w, `{}`)
		}
	}))
	defer srv.Close()
	b := &Browser{BaseURL: srv.URL, APIKey: "secret"}
	page, err := b.FetchPageBrowser(context.Background(), "https://closed.example/r")
	if err != nil || !strings.Contains(string(page), "rendered") {
		t.Fatalf("browser page: %v %q", err, page)
	}
	if !sawAuth {
		t.Error("api key was not sent")
	}
	if (&Browser{}).Configured() {
		t.Error("empty browser must report unconfigured")
	}
}

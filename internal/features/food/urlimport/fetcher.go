// Package urlimport downloads a recipe page by URL for the «recipe from a
// link» import: a plain HTTP fetch under the same SSRF protections as the
// image proxy (public addresses on web ports only, bounded size, time and
// redirects), a Camofox browser fallback for pages closed to robots, the
// deterministic schema.org/Recipe parser, and the photo downscaler that
// stores downloaded pictures as small JPEGs in our own database.
package urlimport

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"

	"github.com/maksimkurb/cublyverse/internal/imageproxy"
)

const (
	// PageUserAgent looks like a browser's: some recipe sites refuse anything
	// else (the same UA the image proxy sends).
	PageUserAgent = "Mozilla/5.0 (X11; Linux x86_64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/140.0.0.0 Safari/537.36"
	// MaxPageBytes bounds one downloaded page.
	MaxPageBytes = 5 << 20
	// MaxImageBytes bounds one downloaded picture before downscaling.
	MaxImageBytes = 12 << 20
	fetchTimeout  = 25 * time.Second
	maxRedirects  = 5
)

// WebAddress reports whether u is an http(s) URL without userinfo — the only
// addresses the import fetchers dial.
func WebAddress(u *url.URL) bool {
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != "" && u.User == nil
}

// ErrStatus is a non-200 answer from the fetched address. It carries the
// status only, never the body.
type ErrStatus struct {
	Status int
	URL    string
}

func (e *ErrStatus) Error() string { return fmt.Sprintf("fetch %s: status %d", e.URL, e.Status) }

// Fetcher is the SSRF-safe HTTP client of the plain (non-browser) import path.
type Fetcher struct {
	client *http.Client
}

// NewFetcher returns a fetcher that dials public web addresses only.
func NewFetcher() *Fetcher { return NewFetcherWithControl(imageproxy.PublicDialControl) }

// NewFetcherWithControl returns a fetcher whose dial control is control;
// tests inject a permissive one to talk to a local httptest server.
func NewFetcherWithControl(control func(network, address string, c syscall.RawConn) error) *Fetcher {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: control}
	return &Fetcher{client: &http.Client{
		Timeout: fetchTimeout,
		Transport: &http.Transport{
			DialContext:         dialer.DialContext,
			ForceAttemptHTTP2:   true,
			MaxIdleConnsPerHost: 2,
			IdleConnTimeout:     30 * time.Second,
		},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects || !WebAddress(req.URL) {
				return errors.New("redirect refused")
			}
			return nil
		},
	}}
}

func (f *Fetcher) get(ctx context.Context, raw, accept string, limit int64) ([]byte, error) {
	parsed, err := url.Parse(raw)
	if err != nil || !WebAddress(parsed) {
		return nil, fmt.Errorf("bad address %q", raw)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return nil, fmt.Errorf("build request: %w", err)
	}
	req.Header.Set("User-Agent", PageUserAgent)
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Language", "ru-RU,ru;q=0.9,en;q=0.5")
	resp, err := f.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, &ErrStatus{Status: resp.StatusCode, URL: raw}
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", raw, err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("fetch %s: larger than %d bytes", raw, limit)
	}
	return body, nil
}

// FetchPage downloads one HTML page.
func (f *Fetcher) FetchPage(ctx context.Context, raw string) ([]byte, error) {
	return f.get(ctx, raw, "text/html,application/xhtml+xml;q=0.9,*/*;q=0.5", MaxPageBytes)
}

// FetchImage downloads one picture (any raster type the stdlib can decode
// later; the caller re-encodes it as JPEG).
func (f *Fetcher) FetchImage(ctx context.Context, raw string) ([]byte, error) {
	return f.get(ctx, raw, "image/jpeg,image/png,image/gif,image/webp,*/*;q=0.5", MaxImageBytes)
}

// TrimURL cuts surrounding whitespace and a trailing punctuation the user
// often copies along with a link; it does not guess inside the address.
func TrimURL(raw string) string {
	return strings.TrimRight(strings.TrimSpace(raw), "\"'>),.")
}

package instagram

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/maksimkurb/cublyverse/internal/imageproxy"
)

const (
	// maxVideoBytes leaves room under the 50 MB upload limit of the Bot API.
	maxVideoBytes   = 49 << 20
	downloadTimeout = 90 * time.Second
	maxRedirects    = 3
)

var errTooLarge = errors.New("video is too large")

// cdnSuffixes are the only hosts a video is fetched from.
var cdnSuffixes = []string{".fbcdn.net", ".cdninstagram.com"}

// cdnAddress reports whether a video may be fetched from u.
func cdnAddress(u *url.URL) bool {
	if u.Scheme != "https" || u.User != nil || (u.Port() != "" && u.Port() != "443") {
		return false
	}
	host := strings.ToLower(u.Hostname())
	for _, suffix := range cdnSuffixes {
		if strings.HasSuffix(host, suffix) {
			return true
		}
	}
	return false
}

// downloader streams a video from the CDN into a file. The addresses come from
// an outside answer, so both the name and the resolved address are checked. Its
// errors never contain the address.
type downloader struct {
	client   *http.Client
	allowed  func(*url.URL) bool
	maxBytes int64
	timeout  time.Duration
}

func newDownloader() *downloader {
	return newDownloaderWith(cdnAddress, imageproxy.PublicDialControl)
}

func newDownloaderWith(allowed func(*url.URL) bool, control func(string, string, syscall.RawConn) error) *downloader {
	dialer := &net.Dialer{Timeout: 10 * time.Second, Control: control}
	// No proxy from the environment: it would bypass the address check.
	d := &downloader{allowed: allowed, maxBytes: maxVideoBytes, timeout: downloadTimeout}
	d.client = &http.Client{
		Transport: &http.Transport{DialContext: dialer.DialContext, ForceAttemptHTTP2: true, IdleConnTimeout: time.Minute},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) > maxRedirects || !d.allowed(req.URL) {
				return errors.New("redirect refused")
			}
			return nil
		},
	}
	return d
}

// Download writes the video at raw into the new file path and returns its size.
func (d *downloader) Download(ctx context.Context, raw, path string) (int64, error) {
	target, err := url.Parse(raw)
	if err != nil || !d.allowed(target) {
		return 0, errors.New("download: address is not allowed")
	}
	ctx, cancel := context.WithTimeout(ctx, d.timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, raw, nil)
	if err != nil {
		return 0, errors.New("download: bad address")
	}
	resp, err := d.client.Do(req)
	if err != nil {
		return 0, fmt.Errorf("download: %w", withoutURL(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 0, fmt.Errorf("download: status %d", resp.StatusCode)
	}
	if mediaType, _, _ := mime.ParseMediaType(resp.Header.Get("Content-Type")); mediaType != "video/mp4" {
		return 0, fmt.Errorf("download: unexpected type %q", mediaType)
	}
	if resp.ContentLength > d.maxBytes {
		return 0, errTooLarge
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return 0, fmt.Errorf("download: %w", err)
	}
	defer file.Close()
	size, err := io.Copy(file, io.LimitReader(resp.Body, d.maxBytes+1))
	switch {
	case err != nil:
		return 0, fmt.Errorf("download: %w", withoutURL(err))
	case size > d.maxBytes:
		return 0, errTooLarge
	}
	if err := file.Close(); err != nil {
		return 0, fmt.Errorf("download: %w", err)
	}
	return size, nil
}

func withoutURL(err error) error {
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return urlErr.Err
	}
	return err
}

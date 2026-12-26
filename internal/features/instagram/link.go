// Package instagram answers a mention of the bot (or a link sent to it) with
// the video of an Instagram post. See docs/INSTAGRAM_VIDEO.md.
package instagram

import (
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Link is an Instagram post named by a URL.
type Link struct {
	Code  string // [A-Za-z0-9_-]{5,64}
	Slide int    // from img_index; 0 means not set
}

// URL is the address of the post, built by us from the validated code.
func (l Link) URL() string { return "https://www.instagram.com/p/" + l.Code + "/" }

var (
	// ErrNotInstagram: the address does not point at Instagram.
	ErrNotInstagram = errors.New("not an instagram link")
	// ErrShareLink: a short /share/ link, which cannot be resolved.
	ErrShareLink = errors.New("instagram share link")
	// ErrUnsupportedLink: a story, a profile or another page without a post.
	ErrUnsupportedLink = errors.New("unsupported instagram link")
)

var codePattern = regexp.MustCompile(`^[A-Za-z0-9_-]{5,64}$`)

// maxSlide bounds img_index; a post has at most 20 slides.
const maxSlide = 100

// ParseLink reads a post address. Only the exact hosts instagram.com and
// www.instagram.com without user information or a port are accepted; only the
// post code leaves this function.
func ParseLink(raw string) (Link, error) {
	raw = strings.TrimSpace(raw)
	// Messengers detect addresses written without a scheme.
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.User != nil {
		return Link{}, ErrNotInstagram
	}
	if host := strings.ToLower(u.Host); host != "instagram.com" && host != "www.instagram.com" {
		return Link{}, ErrNotInstagram
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if parts[0] == "share" {
		return Link{}, ErrShareLink
	}
	// The post path may follow the name of its author.
	if len(parts) == 3 && parts[0] != "stories" {
		parts = parts[1:]
	}
	if len(parts) != 2 {
		return Link{}, ErrUnsupportedLink
	}
	switch parts[0] {
	case "reel", "reels", "p", "tv":
	default:
		return Link{}, ErrUnsupportedLink
	}
	if !codePattern.MatchString(parts[1]) {
		return Link{}, ErrUnsupportedLink
	}
	link := Link{Code: parts[1]}
	if n, err := strconv.Atoi(u.Query().Get("img_index")); err == nil && n > 0 && n <= maxSlide {
		link.Slide = n
	}
	return link, nil
}

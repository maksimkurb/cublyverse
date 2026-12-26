package extract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	ytdlpTimeout   = 45 * time.Second
	ytdlpWaitDelay = 5 * time.Second
	maxStdout      = 5 << 20
	maxStderr      = 64 << 10
	// maxStderrExcerpt bounds what an error carries into the logs.
	maxStderrExcerpt = 300
)

// YTDLP asks yt-dlp, without any sign-in, for the description of a post. The
// program only returns JSON: it downloads nothing.
type YTDLP struct {
	// Path is the yt-dlp executable.
	Path string
	// Timeout bounds one run; zero means 45 seconds.
	Timeout time.Duration
}

// Name implements Extractor.
func (y *YTDLP) Name() string { return "yt-dlp" }

// Extract implements Extractor. code must already be validated: it is the only
// input that reaches the command line, as part of an address built here.
func (y *YTDLP) Extract(ctx context.Context, code string) (Post, error) {
	home, err := os.MkdirTemp("", "cublyverse-ytdlp-*")
	if err != nil {
		return Post{}, fmt.Errorf("%w: temp dir: %w", ErrBroken, err)
	}
	defer os.RemoveAll(home)

	timeout := y.Timeout
	if timeout <= 0 {
		timeout = ytdlpTimeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, y.Path,
		"--ignore-config", "--no-plugin-dirs", "--no-cache-dir",
		"--use-extractors", "Instagram", "--force-ipv4", "--socket-timeout", "15",
		"--no-warnings", "--no-progress", "--ignore-no-formats-error",
		"-J", "https://www.instagram.com/p/"+code+"/")
	// An explicit environment: the secrets of the application stay here.
	cmd.Env = []string{"PATH=" + os.Getenv("PATH"), "HOME=" + home, "TMPDIR=" + home}
	cmd.Dir = home
	cmd.WaitDelay = ytdlpWaitDelay
	stdout, stderr := &capped{max: maxStdout}, &capped{max: maxStderr}
	cmd.Stdout, cmd.Stderr = stdout, stderr

	if err := cmd.Run(); err != nil {
		switch {
		case ctx.Err() != nil:
			return Post{}, ctx.Err()
		case runCtx.Err() != nil:
			return Post{}, fmt.Errorf("%w: timed out after %s", ErrBroken, timeout)
		}
		return Post{}, classify(err, stderr.buf.String())
	}
	if stdout.overflow {
		return Post{}, fmt.Errorf("%w: output is larger than %d bytes", ErrBroken, maxStdout)
	}
	return parsePost(stdout.buf.Bytes())
}

var urlPattern = regexp.MustCompile(`https?://\S+`)

// classify turns the message of a failed run into an error of this package.
func classify(err error, stderr string) error {
	contains := func(fragments ...string) bool {
		return slices.ContainsFunc(fragments, func(f string) bool { return strings.Contains(stderr, f) })
	}
	// Addresses are dropped: CDN links must not reach the logs.
	excerpt := strings.TrimSpace(urlPattern.ReplaceAllString(stderr, "<url>"))
	if utf8.RuneCountInString(excerpt) > maxStderrExcerpt {
		excerpt = string([]rune(excerpt)[:maxStderrExcerpt])
	}
	switch {
	case contains("exceeded the rate-limit", "HTTP Error 429"):
		return fmt.Errorf("%w: %s", ErrRateLimited, excerpt)
	case contains("isn't available to everyone", "seen by certain audiences", "Restricted Video"):
		return fmt.Errorf("%w: %s", ErrRestricted, excerpt)
	case contains("empty media response", "need to log in", "only available for registered users"):
		return fmt.Errorf("%w: %s", ErrUnavailable, excerpt)
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return fmt.Errorf("%w: %w", ErrBroken, err)
	}
	return fmt.Errorf("%w: exit %d: %s", ErrBroken, exit.ExitCode(), excerpt)
}

type ytInfo struct {
	Type    string     `json:"_type"`
	Channel string     `json:"channel"`
	Formats []ytFormat `json:"formats"`
	Entries []ytInfo   `json:"entries"`
}

type ytFormat struct {
	ID     string `json:"format_id"`
	Ext    string `json:"ext"`
	URL    string `json:"url"`
	ACodec string `json:"acodec"`
}

func parsePost(data []byte) (Post, error) {
	var info ytInfo
	if err := json.Unmarshal(data, &info); err != nil {
		return Post{}, fmt.Errorf("%w: parse output: %w", ErrBroken, err)
	}
	slides := []ytInfo{info}
	if info.Type == "playlist" {
		slides = info.Entries
	}
	if len(slides) == 0 {
		return Post{}, fmt.Errorf("%w: the post has no slides", ErrBroken)
	}
	post := Post{Author: info.Channel}
	var videos, separateTracksOnly int
	for _, slide := range slides {
		if post.Author == "" {
			post.Author = slide.Channel
		}
		item := Item{NoAudio: true}
		// yt-dlp lists formats from worst to best. DASH formats have separate
		// tracks and are not used.
		for _, format := range slices.Backward(slide.Formats) {
			if format.URL == "" || format.Ext != "mp4" || strings.HasPrefix(format.ID, "dash-") {
				continue
			}
			item.VideoURLs = append(item.VideoURLs, format.URL)
			item.NoAudio = item.NoAudio && format.ACodec == "none"
		}
		switch {
		case len(item.VideoURLs) > 0:
			videos++
		case len(slide.Formats) > 0:
			separateTracksOnly++
			item.NoAudio = false
		default:
			item.NoAudio = false
		}
		post.Items = append(post.Items, item)
	}
	if videos == 0 && separateTracksOnly > 0 {
		return Post{}, fmt.Errorf("%w: only separate video and audio tracks", ErrBroken)
	}
	return post, nil
}

// capped keeps the first max bytes and drops the rest, so a talkative process
// neither grows the memory nor blocks on its pipe.
type capped struct {
	buf      bytes.Buffer
	max      int
	overflow bool
}

func (c *capped) Write(p []byte) (int, error) {
	if room := c.max - c.buf.Len(); len(p) > room {
		c.overflow = true
		c.buf.Write(p[:max(room, 0)])
	} else {
		c.buf.Write(p)
	}
	return len(p), nil
}

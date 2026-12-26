// Package extract finds the video files of an Instagram post.
package extract

import (
	"context"
	"errors"
	"sync"
	"time"
)

// Extractor reads one post by its code.
type Extractor interface {
	Name() string
	Extract(ctx context.Context, code string) (Post, error)
}

// Post is a post with its slides.
type Post struct {
	Author string
	Items  []Item // in slide order
}

// Item is one slide.
type Item struct {
	VideoURLs []string // ready MP4 files, best first; empty means a photo
	NoAudio   bool
}

var (
	// ErrUnavailable: the post is deleted, private or behind a sign-in.
	ErrUnavailable = errors.New("post is unavailable")
	// ErrRestricted: Instagram shows the post only to a part of its users, for
	// example to adults, and never without a sign-in.
	ErrRestricted = errors.New("post has a restricted audience")
	// ErrRateLimited: Instagram limits anonymous requests.
	ErrRateLimited = errors.New("instagram rate limit")
	// ErrBroken: the extractor itself failed.
	ErrBroken = errors.New("extractor failed")
)

// rateLimitPause is how long the primary source is left alone after a rate
// limit answer.
const rateLimitPause = 10 * time.Minute

// Chain calls the fallback after any failure of the primary source, except a
// cancelled context.
type Chain struct {
	primary, fallback Extractor
	now               func() time.Time

	mu           sync.Mutex
	blockedUntil time.Time
}

// NewChain returns a chain. A nil fallback means there is none: the error of
// the primary source is the answer.
func NewChain(primary, fallback Extractor, now func() time.Time) *Chain {
	if now == nil {
		now = time.Now
	}
	return &Chain{primary: primary, fallback: fallback, now: now}
}

// Name is the name of the primary source.
func (c *Chain) Name() string { return c.primary.Name() }

// Extract implements Extractor.
func (c *Chain) Extract(ctx context.Context, code string) (Post, error) {
	c.mu.Lock()
	blocked := c.now().Before(c.blockedUntil)
	c.mu.Unlock()

	err := ErrRateLimited
	if !blocked {
		var post Post
		if post, err = c.primary.Extract(ctx, code); err == nil {
			return post, nil
		}
		if errors.Is(err, ErrRateLimited) {
			c.mu.Lock()
			c.blockedUntil = c.now().Add(rateLimitPause)
			c.mu.Unlock()
		}
	}
	if c.fallback == nil || ctx.Err() != nil {
		return Post{}, err
	}
	return c.fallback.Extract(ctx, code)
}

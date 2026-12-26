package instagram

import (
	"net/url"
	"strconv"
	"sync"
	"time"
)

const (
	// maxURLBytes is what Telegram downloads by address (20 MB), with a margin.
	maxURLBytes  = 20_000_000
	urlCacheSize = 128
	urlTTL       = time.Hour
	// urlExpiryMargin keeps an address from expiring while Telegram reads it.
	urlExpiryMargin = 5 * time.Minute
)

type urlEntry struct {
	url, caption string
	expires      time.Time
}

// urlCache keeps the CDN addresses that were handed to Telegram, so a repeat
// does not ask Instagram again: a guest message replaced by address yields no
// file id. It is bounded, in memory only and never logged.
type urlCache struct {
	mu      sync.Mutex
	entries map[Link]urlEntry
}

func (c *urlCache) get(link Link, now time.Time) (urlEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[link]
	if ok && !now.Before(entry.expires) {
		delete(c.entries, link)
		return urlEntry{}, false
	}
	return entry, ok
}

func (c *urlCache) put(link Link, address, caption string, now time.Time) {
	expires := now.Add(urlTTL)
	// Instagram signs its addresses until the hex unix time in "oe".
	if u, err := url.Parse(address); err == nil {
		if oe, err := strconv.ParseInt(u.Query().Get("oe"), 16, 64); err == nil {
			if limit := time.Unix(oe, 0).Add(-urlExpiryMargin); limit.Before(expires) {
				expires = limit
			}
		}
	}
	if !now.Before(expires) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[Link]urlEntry{}
	}
	if _, ok := c.entries[link]; !ok && len(c.entries) >= urlCacheSize {
		var oldest Link
		var first time.Time
		for key, entry := range c.entries {
			if first.IsZero() || entry.expires.Before(first) {
				oldest, first = key, entry.expires
			}
		}
		delete(c.entries, oldest)
	}
	c.entries[link] = urlEntry{url: address, caption: caption, expires: expires}
}

func (c *urlCache) drop(link Link) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.entries, link)
}

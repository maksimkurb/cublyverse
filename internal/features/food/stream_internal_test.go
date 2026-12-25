package food

import (
	"sync"
	"testing"
	"time"
)

// TestSubscriptionSendDuringClose checks that a stream closed in the middle of
// a delivery never panics with a send on a closed channel, which would take the
// whole process down. Run with -race it also covers the session check setter.
func TestSubscriptionSendDuringClose(t *testing.T) {
	hub := NewHub(nil, nil, StreamConfig{})
	for range 2000 {
		sub := &Subscription{hub: hub, WorkspaceID: "w", C: make(chan []byte, 4)}
		var wg sync.WaitGroup
		wg.Add(3)
		go func() {
			defer wg.Done()
			for range 3 {
				now := time.Now()
				sub.send(wireMessage{Type: "keepalive", ServerTime: &now})
			}
		}()
		go func() { defer wg.Done(); sub.Close() }()
		go func() { defer wg.Done(); sub.SetSessionCheck(nil); sub.sessionValid() }()
		wg.Wait()
	}
}

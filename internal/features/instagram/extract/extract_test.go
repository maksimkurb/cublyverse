package extract

import (
	"context"
	"errors"
	"testing"
	"time"
)

type stub struct {
	name  string
	err   error
	calls int
}

func (s *stub) Name() string { return s.name }
func (s *stub) Extract(context.Context, string) (Post, error) {
	s.calls++
	return Post{Author: s.name}, s.err
}

func TestChain(t *testing.T) {
	ctx := context.Background()
	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	primary, fallback := &stub{name: "a"}, &stub{name: "b"}
	chain := NewChain(primary, fallback, clock)
	if post, err := chain.Extract(ctx, "x"); err != nil || post.Author != "a" || fallback.calls != 0 {
		t.Fatalf("primary success: %+v %v", post, err)
	}
	primary.err = ErrUnavailable
	if post, err := chain.Extract(ctx, "x"); err != nil || post.Author != "b" {
		t.Fatalf("fallback: %+v %v", post, err)
	}
	primary.err = ErrRateLimited
	_, _ = chain.Extract(ctx, "x")
	calls := primary.calls
	now = now.Add(9 * time.Minute)
	if _, err := chain.Extract(ctx, "x"); err != nil || primary.calls != calls {
		t.Fatalf("the primary is called while paused: %v", err)
	}
	now = now.Add(2 * time.Minute)
	primary.err = nil
	if post, _ := chain.Extract(ctx, "x"); post.Author != "a" {
		t.Fatalf("the pause did not end: %+v", post)
	}

	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	primary.err, fallback.calls = context.Canceled, 0
	if _, err := chain.Extract(cancelled, "x"); !errors.Is(err, context.Canceled) || fallback.calls != 0 {
		t.Fatalf("cancelled: %v, fallback calls %d", err, fallback.calls)
	}
}

func TestChainWithoutFallback(t *testing.T) {
	primary := &stub{name: "a", err: ErrRateLimited}
	chain := NewChain(primary, nil, nil)
	for range 2 {
		if _, err := chain.Extract(context.Background(), "x"); !errors.Is(err, ErrRateLimited) {
			t.Fatalf("err = %v", err)
		}
	}
	if primary.calls != 1 {
		t.Fatalf("calls = %d, want 1", primary.calls)
	}
}

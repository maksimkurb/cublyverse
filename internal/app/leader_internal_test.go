package app

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
)

func TestLeaderHandsOver(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.Start(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	type process struct {
		started, finish chan struct{}
		stop            context.CancelFunc
		done            chan error
	}
	start := func() process {
		l := newLeader(st, slog.New(slog.DiscardHandler))
		l.retry = 20 * time.Millisecond
		runCtx, cancel := context.WithCancel(ctx)
		p := process{started: make(chan struct{}), finish: make(chan struct{}), stop: cancel, done: make(chan error, 1)}
		go func() {
			p.done <- l.run(runCtx, func(ctx context.Context) error {
				close(p.started)
				<-ctx.Done()
				<-p.finish // the messengers take a moment to stop
				return nil
			})
		}()
		return p
	}
	wait := func(what string, c <-chan struct{}) {
		t.Helper()
		select {
		case <-c:
		case <-time.After(10 * time.Second):
			t.Fatalf("timeout: %s", what)
		}
	}
	waits := func(what string, c <-chan struct{}) {
		t.Helper()
		select {
		case <-c:
			t.Fatalf("second process works: %s", what)
		case <-time.After(300 * time.Millisecond):
		}
	}

	old := start()
	defer old.stop()
	wait("the first process starts", old.started)

	next := start()
	defer next.stop()
	waits("the first one runs", next.started)
	old.stop()
	waits("the first one is still stopping", next.started)
	close(old.finish)
	wait("the second process takes over", next.started)

	// A process that never got the lock stops at once.
	third := start()
	third.stop()
	select {
	case err := <-third.done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a waiting process did not stop")
	}
	next.stop()
	close(next.finish)
}

// A lost connection must not leave the running process without its lock.
func TestLeaderTakesLostLockAgain(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	st, err := store.Open(ctx, testdb.Start(t))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	l := newLeader(st, slog.New(slog.DiscardHandler))
	l.retry, l.check = 20*time.Millisecond, 20*time.Millisecond
	done := make(chan error, 1)
	go func() {
		done <- l.run(ctx, func(ctx context.Context) error {
			<-ctx.Done()
			return nil
		})
	}()

	// The test databases share a server, so only locks of this one count.
	pid := func() (pid int) {
		_ = st.Pool().QueryRow(ctx, `SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND classid = $1 AND granted
			AND database = (SELECT oid FROM pg_database WHERE datname = current_database())`, leaderLockClass).Scan(&pid)
		return pid
	}
	waitPid := func(what string, ok func(int) bool) int {
		t.Helper()
		for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
			if p := pid(); ok(p) {
				return p
			}
			if time.Now().After(deadline) {
				t.Fatalf("timeout: %s", what)
			}
		}
	}
	first := waitPid("the lock is taken", func(p int) bool { return p != 0 })
	if _, err := st.Pool().Exec(ctx, "SELECT pg_terminate_backend($1)", first); err != nil {
		t.Fatal(err)
	}
	waitPid("the lock is taken again", func(p int) bool { return p != 0 && p != first })
	cancel()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

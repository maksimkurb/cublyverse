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
		l.retry, l.check = 20*time.Millisecond, 20*time.Millisecond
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

	// A lost connection must not leave the running process without its lock.
	pid := func() (pid int) {
		_ = st.Pool().QueryRow(ctx, "SELECT pid FROM pg_locks WHERE locktype = 'advisory' AND classid = $1 AND granted", leaderLockClass).Scan(&pid)
		return pid
	}
	first := pid()
	if _, err := st.Pool().Exec(ctx, "SELECT pg_terminate_backend($1)", first); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(10 * time.Second); pid() == 0 || pid() == first; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the lock was not taken again")
		}
	}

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

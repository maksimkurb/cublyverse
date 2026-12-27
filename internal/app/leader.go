package app

import (
	"context"
	"log/slog"
	"time"

	"github.com/maksimkurb/cublyverse/internal/store"
)

// The advisory lock of the process that runs the messengers and the jobs.
const (
	leaderLockClass int32 = 0x4c454144 // "LEAD"
	leaderLockKey   int32 = 1
)

// leader keeps the messengers and the background jobs in one process while two
// of them serve HTTP during an upgrade: Telegram allows a single poller per
// token, and the Matrix crypto database a single writer.
type leader struct {
	store  *store.Store
	logger *slog.Logger
	// retry is the pause between attempts to take the lock, check the one
	// between checks that it is still held.
	retry, check time.Duration
}

func newLeader(st *store.Store, logger *slog.Logger) *leader {
	return &leader{store: st, logger: logger, retry: time.Second, check: 10 * time.Second}
}

// run waits for the lock, calls work and holds the lock until work returns. It
// returns nil without calling work when ctx ends first.
func (l *leader) run(ctx context.Context, work func(context.Context) error) error {
	lock := l.acquire(ctx)
	if lock == nil {
		return nil
	}
	l.logger.Info("this process now runs the messengers and the jobs")

	holdCtx, stop := context.WithCancel(context.Background())
	held := make(chan struct{})
	go func() {
		defer close(held)
		l.hold(holdCtx, lock)
	}()
	defer func() {
		stop()
		<-held
	}()
	return work(ctx)
}

// acquire tries until the lock is taken; it returns nil when ctx ends.
func (l *leader) acquire(ctx context.Context) *store.SessionLock {
	waiting := false
	for {
		lock, err := l.store.TrySessionLock(ctx, leaderLockClass, leaderLockKey)
		if lock != nil {
			return lock
		}
		if ctx.Err() != nil {
			return nil
		}
		if err != nil {
			l.logger.Warn("leader lock failed", slog.String("error", err.Error()))
		} else if !waiting {
			waiting = true
			l.logger.Info("another process runs the messengers and the jobs, waiting for it to stop")
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(l.retry):
		}
	}
}

// hold keeps the lock until ctx ends. A restart of PostgreSQL drops the lock;
// it is taken again without stopping the work, as no other process is expected
// outside of an upgrade.
func (l *leader) hold(ctx context.Context, lock *store.SessionLock) {
	defer func() {
		if lock != nil {
			lock.Release()
		}
	}()
	ticker := time.NewTicker(l.check)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
		if err := lock.Check(ctx); err == nil || ctx.Err() != nil {
			continue
		}
		l.logger.Warn("leader lock lost, taking it again")
		lock.Release()
		if lock = l.acquire(ctx); lock == nil {
			return
		}
	}
}

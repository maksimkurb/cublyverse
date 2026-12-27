package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// SessionLock is an advisory lock held for as long as the process works. It has
// a connection of its own, so it takes nothing from the pool; PostgreSQL drops
// the lock when that connection ends, also after a crash.
type SessionLock struct{ conn *pgx.Conn }

// TrySessionLock tries to take the lock (class, key) without waiting. The lock
// is nil when another process holds it.
func (s *Store) TrySessionLock(ctx context.Context, class, key int32) (*SessionLock, error) {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(ctx, s.pool.Config().ConnConfig)
	if err != nil {
		return nil, fmt.Errorf("connect for session lock: %w", err)
	}
	lock := &SessionLock{conn: conn}
	var got bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, $2)", class, key).Scan(&got); err != nil {
		lock.Release()
		return nil, fmt.Errorf("try session lock: %w", err)
	}
	if !got {
		lock.Release()
		return nil, nil
	}
	return lock, nil
}

// Check reports an error when the connection, and the lock with it, is gone.
func (l *SessionLock) Check(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err := l.conn.Ping(ctx); err != nil {
		return fmt.Errorf("check session lock: %w", err)
	}
	return nil
}

// Release ends the connection and the lock with it.
func (l *SessionLock) Release() {
	ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
	defer cancel()
	_ = l.conn.Close(ctx)
}

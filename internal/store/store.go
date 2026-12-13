// Package store owns the PostgreSQL connection pool and the generated SQL
// queries.
package store

import (
	"context"
	"fmt"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/maksimkurb/cublyverse/internal/store/db"
)

// pingTimeout bounds the connectivity check performed by Open and Ping.
const pingTimeout = 5 * time.Second

// Store is the PostgreSQL data store.
type Store struct {
	pool    *pgxpool.Pool
	queries *db.Queries
}

// Open creates a connection pool and verifies that the database is reachable.
// A successful Open means the service can talk to PostgreSQL right now.
func Open(ctx context.Context, databaseURL string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(databaseURL)
	if err != nil {
		return nil, fmt.Errorf("parse database url: %w", err)
	}

	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("create connection pool: %w", err)
	}

	s := &Store{pool: pool, queries: db.New(pool)}
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err := pool.Ping(pingCtx); err != nil {
		pool.Close()
		return nil, fmt.Errorf("ping database: %w", err)
	}
	return s, nil
}

// Queries returns the generated query set. Every call is safe for concurrent
// use.
func (s *Store) Queries() *db.Queries { return s.queries }

// Pool exposes the underlying pool for code that needs transactions.
func (s *Store) Pool() *pgxpool.Pool { return s.pool }

// InTx runs fn inside a single database transaction. It commits when fn
// returns nil and rolls back otherwise, so a multi-statement state change is
// all-or-nothing.
func (s *Store) InTx(ctx context.Context, fn func(*db.Queries) error) error {
	return s.InTxOptions(ctx, pgx.TxOptions{}, fn)
}

// InTxOptions is InTx with explicit transaction options (for example a
// REPEATABLE READ snapshot shared by the food stream). The food hub reads its
// snapshot through it (DESIGN §6).
func (s *Store) InTxOptions(ctx context.Context, opts pgx.TxOptions, fn func(*db.Queries) error) error {
	tx, err := s.pool.BeginTx(ctx, opts)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// Rollback after a successful commit reports ErrTxClosed, which is
	// expected and therefore ignored.
	defer func() { _ = tx.Rollback(ctx) }()

	if err := fn(db.New(tx)); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}

// Ping verifies that the database still answers. It backs the readiness probe.
func (s *Store) Ping(ctx context.Context) error {
	pingCtx, cancel := context.WithTimeout(ctx, pingTimeout)
	defer cancel()
	if err := s.pool.Ping(pingCtx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}
	return nil
}

// Close releases all pooled connections.
func (s *Store) Close() {
	if s.pool != nil {
		s.pool.Close()
	}
}

// TryAdvisoryLock tries to take the session-level advisory lock (class, key)
// without waiting. The lock lives on a pool connection held until release is
// called, so a job that holds it keeps other replicas out. ok is false when
// another session holds the lock; release is then nil. Release is idempotent.
func (s *Store) TryAdvisoryLock(ctx context.Context, class, key int32) (release func(), ok bool, err error) {
	conn, err := s.pool.Acquire(ctx)
	if err != nil {
		return nil, false, fmt.Errorf("acquire connection for advisory lock: %w", err)
	}
	var got bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock($1, $2)", class, key).Scan(&got); err != nil {
		conn.Release()
		return nil, false, fmt.Errorf("try advisory lock: %w", err)
	}
	if !got {
		conn.Release()
		return nil, false, nil
	}
	var once sync.Once
	release = func() {
		once.Do(func() {
			ctx, cancel := context.WithTimeout(context.Background(), pingTimeout)
			defer cancel()
			var unlocked bool
			err := conn.QueryRow(ctx, "SELECT pg_advisory_unlock($1, $2)", class, key).Scan(&unlocked)
			if err != nil || !unlocked {
				// The lock state is unknown: closing the session drops it.
				_ = conn.Hijack().Close(ctx)
				return
			}
			conn.Release()
		})
	}
	return release, true, nil
}

// Package testdb provides throwaway PostgreSQL databases for integration
// tests.
//
// Tests that need a real database call Start (empty database) or
// StartMigrated (database with every migration applied) and are skipped when
// Docker is not available, so `go test ./...` stays green on machines without
// it.
//
// One PostgreSQL container is started lazily per test binary (that is, per
// package) and shared by all its tests. Every test gets its own database,
// cloned from a template, so tests stay independent and may use t.Parallel.
// The container is removed by the testcontainers reaper when the test process
// exits.
package testdb

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/testcontainers/testcontainers-go"
	tcpostgres "github.com/testcontainers/testcontainers-go/modules/postgres"

	"github.com/maksimkurb/cublyverse/internal/store"
)

// Image is the PostgreSQL image used by integration tests.
const Image = "postgres:17"

// Database, Username and Password are the credentials of the throwaway
// server. Database is the maintenance database of the shared container.
const (
	Database = "cublyverse"
	Username = "cublyverse"
	Password = "cublyverse"
)

const (
	emptyTemplate    = "tmpl_empty"
	migratedTemplate = "tmpl_migrated"
)

var (
	serverOnce sync.Once
	serverURL  string // connection URL of the maintenance database
	serverErr  error

	// createMu serialises CREATE DATABASE ... TEMPLATE: PostgreSQL refuses to
	// copy a template that another session is copying at the same moment.
	createMu sync.Mutex

	migratedOnce sync.Once
	migratedErr  error

	dbCounter atomic.Int64
)

func startServer() (string, error) {
	serverOnce.Do(func() {
		ctx := context.Background()
		container, err := tcpostgres.Run(ctx, Image,
			tcpostgres.WithDatabase(Database),
			tcpostgres.WithUsername(Username),
			tcpostgres.WithPassword(Password),
			tcpostgres.BasicWaitStrategies(),
		)
		if err != nil {
			serverErr = fmt.Errorf("start %s container: %w", Image, err)
			return
		}
		// No explicit terminate: the testcontainers reaper removes the
		// container when the test process exits.
		serverURL, serverErr = container.ConnectionString(ctx, "sslmode=disable")
		if serverErr != nil {
			return
		}
		serverErr = adminExec(ctx, serverURL,
			"CREATE DATABASE "+emptyTemplate+" IS_TEMPLATE true")
	})
	return serverURL, serverErr
}

func withDatabase(raw, name string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Path = "/" + name
	return u.String()
}

func adminExec(ctx context.Context, adminURL, sql string) error {
	conn, err := pgx.Connect(ctx, adminURL)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	_, err = conn.Exec(ctx, sql)
	return err
}

func prepare(t testing.TB) string {
	t.Helper()
	if testing.Short() {
		t.Skip("testdb: integration test disabled by -short")
	}
	// The provider health check both skips the test on Docker-less machines and
	// reports a usable Docker endpoint. Benchmarks (*testing.B) skip the
	// check: without Docker the server start below fails loudly.
	if tt, ok := t.(*testing.T); ok {
		testcontainers.SkipIfProviderIsNotHealthy(tt)
	}

	admin, err := startServer()
	if err != nil {
		t.Fatalf("testdb: %v", err)
	}
	return admin
}

// clone creates a fresh database from the template and drops it (closing any
// connection a test leaked) when the test ends.
func clone(t testing.TB, admin, template string) string {
	t.Helper()
	ctx := context.Background()
	name := fmt.Sprintf("t%d", dbCounter.Add(1))

	createMu.Lock()
	err := adminExec(ctx, admin, fmt.Sprintf("CREATE DATABASE %s TEMPLATE %s", name, template))
	createMu.Unlock()
	if err != nil {
		t.Fatalf("testdb: create database from %s: %v", template, err)
	}
	t.Cleanup(func() {
		dctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := adminExec(dctx, admin, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
			t.Logf("testdb: drop database %s: %v", name, err)
		}
	})
	return withDatabase(admin, name)
}

// Start returns the connection URL of a new, empty database on the shared
// container. The test is skipped when Docker is unavailable or when tests run
// in short mode.
func Start(t testing.TB) string {
	t.Helper()
	admin := prepare(t)
	return clone(t, admin, emptyTemplate)
}

// StartMigrated returns the connection URL of a new database with every
// migration applied. Migrations run once per test binary; each test gets a copy.
func StartMigrated(t testing.TB) string {
	t.Helper()
	admin := prepare(t)

	migratedOnce.Do(func() {
		ctx := context.Background()
		if err := adminExec(ctx, admin, "CREATE DATABASE "+migratedTemplate); err != nil {
			migratedErr = err
			return
		}
		logger := slog.New(slog.NewTextHandler(io.Discard, nil))
		if err := store.Migrate(ctx, withDatabase(admin, migratedTemplate), logger); err != nil {
			migratedErr = err
			return
		}
		// Make it a template only after migrating; the migration connection is
		// closed by now.
		migratedErr = adminExec(ctx, admin, "ALTER DATABASE "+migratedTemplate+" IS_TEMPLATE true")
	})
	if migratedErr != nil {
		t.Fatalf("testdb: prepare migrated template: %v", migratedErr)
	}
	return clone(t, admin, migratedTemplate)
}

package store_test

import (
	"context"
	"database/sql"
	"os"
	"testing"

	"github.com/pressly/goose/v3"

	"github.com/maksimkurb/cublyverse/internal/store/testdb"
)

// TestUserMascotMigration checks 00061: whoever is here already gets the cat,
// later users have nothing chosen yet, and unknown shapes are refused.
func TestUserMascotMigration(t *testing.T) {
	ctx := context.Background()
	sqlDB, err := sql.Open("pgx", testdb.Start(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, os.DirFS("migrations"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 60); err != nil {
		t.Fatalf("migrate to 60: %v", err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO users (oidc_issuer, oidc_subject) VALUES ('https://idp', 'old')`); err != nil {
		t.Fatal(err)
	}
	if _, err := provider.UpTo(ctx, 61); err != nil {
		t.Fatalf("migrate to 61: %v", err)
	}
	if _, err := sqlDB.Exec(`INSERT INTO users (oidc_issuer, oidc_subject) VALUES ('https://idp', 'new')`); err != nil {
		t.Fatal(err)
	}
	for subject, want := range map[string]sql.NullString{"old": {String: "cat", Valid: true}, "new": {}} {
		var got sql.NullString
		if err := sqlDB.QueryRow(`SELECT mascot FROM users WHERE oidc_subject = $1`, subject).Scan(&got); err != nil {
			t.Fatal(err)
		}
		if got != want {
			t.Errorf("mascot of the %s user = %+v, want %+v", subject, got, want)
		}
	}
	if _, err := sqlDB.Exec(`UPDATE users SET mascot = 'dragon'`); err == nil {
		t.Error("an unknown shape was stored")
	}
}

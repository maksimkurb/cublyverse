package food_test

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"testing"

	"github.com/maksimkurb/cublyverse/internal/features/food"
	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
	"github.com/maksimkurb/cublyverse/internal/workspace"
)

type env struct {
	st         *store.Store
	workspaces *workspace.Service
	food       *food.Service
}

func newEnv(t *testing.T) *env {
	t.Helper()
	ctx := context.Background()
	url := testdb.StartMigrated(t)
	if err := store.Migrate(ctx, url, slog.New(slog.NewTextHandler(io.Discard, nil))); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	st, err := store.Open(ctx, url)
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	ws := workspace.New(st)
	return &env{st: st, workspaces: ws, food: food.New(st, ws)}
}

func (e *env) user(t *testing.T, subject string) string {
	t.Helper()
	email := subject + "@example.com"
	u, err := e.st.Queries().CreateUser(context.Background(), db.CreateUserParams{
		OidcIssuer: "https://idp", OidcSubject: subject, Email: &email, DisplayName: &subject,
	})
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	return workspace.FormatID(u.ID)
}

func TestSpaceChecksApp(t *testing.T) {
	e := newEnv(t)
	ctx := context.Background()
	owner := e.user(t, "owner")
	stranger := e.user(t, "stranger")

	foodSpace, err := e.workspaces.Create(ctx, owner, workspace.AppFood, "Семья")
	if err != nil {
		t.Fatalf("create food space: %v", err)
	}
	stock, err := e.workspaces.Create(ctx, owner, workspace.AppWarehouse, "Склад")
	if err != nil {
		t.Fatalf("create warehouse: %v", err)
	}

	if _, err := e.food.Space(ctx, owner, foodSpace.ID); err != nil {
		t.Fatalf("Space(food) = %v, want nil", err)
	}
	// The id of a warehouse is not a food space, even for its owner.
	if _, err := e.food.Space(ctx, owner, stock.ID); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("Space(warehouse) = %v, want ErrNotFound", err)
	}
	// A foreign space looks unknown.
	if _, err := e.food.Space(ctx, stranger, foodSpace.ID); !errors.Is(err, workspace.ErrNotFound) {
		t.Fatalf("Space(foreign) = %v, want ErrNotFound", err)
	}

	// A member added later sees the space.
	if err := e.workspaces.AddMember(ctx, owner, foodSpace.ID, stranger); err != nil {
		t.Fatalf("add member: %v", err)
	}
	if _, err := e.food.Space(ctx, stranger, foodSpace.ID); err != nil {
		t.Fatalf("Space(member) = %v, want nil", err)
	}
}

package instagram

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	"github.com/maksimkurb/cublyverse/internal/store/testdb"
)

func TestInstagramVideoQueries(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, testdb.StartMigrated(t))
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	t.Cleanup(st.Close)
	q := st.Queries()

	key := db.GetInstagramVideoParams{Shortcode: "AAAAAAA", Slide: 2}
	if _, err := q.GetInstagramVideo(ctx, key); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("empty cache: %v", err)
	}
	for _, file := range []string{"f1", "f2"} {
		err := q.UpsertInstagramVideo(ctx, db.UpsertInstagramVideoParams{
			Shortcode: "AAAAAAA", Slide: 2, FileID: file, FileKind: "video", Caption: "c",
		})
		if err != nil {
			t.Fatalf("upsert %s: %v", file, err)
		}
	}
	row, err := q.GetInstagramVideo(ctx, key)
	if err != nil || row.FileID != "f2" || row.FileKind != "video" || row.Caption != "c" {
		t.Fatalf("row = %+v, %v", row, err)
	}
	if err := q.DeleteInstagramVideo(ctx, db.DeleteInstagramVideoParams(key)); err != nil {
		t.Fatalf("delete: %v", err)
	}
	if _, err := q.GetInstagramVideo(ctx, key); !errors.Is(err, pgx.ErrNoRows) {
		t.Fatalf("after delete: %v", err)
	}
}

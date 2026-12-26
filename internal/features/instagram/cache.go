package instagram

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/maksimkurb/cublyverse/internal/store"
	"github.com/maksimkurb/cublyverse/internal/store/db"
	unibot "github.com/maksimkurb/cublyverse/unibot"
)

// CachedVideo is an uploaded video with its ready HTML caption.
type CachedVideo struct {
	File    unibot.VideoFile
	Caption string
}

// Cache remembers uploaded videos. It is shared by all users: it holds public
// posts only and nothing about who asked for them.
type Cache interface {
	Get(ctx context.Context, link Link) (CachedVideo, bool, error)
	Put(ctx context.Context, link Link, video CachedVideo) error
	Delete(ctx context.Context, link Link) error
}

type storeCache struct{ st *store.Store }

// NewStoreCache keeps the cache in PostgreSQL.
func NewStoreCache(st *store.Store) Cache { return storeCache{st} }

func (c storeCache) Get(ctx context.Context, link Link) (CachedVideo, bool, error) {
	row, err := c.st.Queries().GetInstagramVideo(ctx, db.GetInstagramVideoParams{Shortcode: link.Code, Slide: int32(link.Slide)})
	if errors.Is(err, pgx.ErrNoRows) {
		return CachedVideo{}, false, nil
	}
	if err != nil {
		return CachedVideo{}, false, fmt.Errorf("get instagram video: %w", err)
	}
	return CachedVideo{
		File:    unibot.VideoFile{ID: row.FileID, Kind: unibot.VideoKind(row.FileKind)},
		Caption: row.Caption,
	}, true, nil
}

func (c storeCache) Put(ctx context.Context, link Link, video CachedVideo) error {
	err := c.st.Queries().UpsertInstagramVideo(ctx, db.UpsertInstagramVideoParams{
		Shortcode: link.Code, Slide: int32(link.Slide),
		FileID: video.File.ID, FileKind: string(video.File.Kind), Caption: video.Caption,
	})
	if err != nil {
		return fmt.Errorf("save instagram video: %w", err)
	}
	return nil
}

func (c storeCache) Delete(ctx context.Context, link Link) error {
	err := c.st.Queries().DeleteInstagramVideo(ctx, db.DeleteInstagramVideoParams{Shortcode: link.Code, Slide: int32(link.Slide)})
	if err != nil {
		return fmt.Errorf("delete instagram video: %w", err)
	}
	return nil
}

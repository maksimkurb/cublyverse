-- name: GetInstagramVideo :one
SELECT * FROM instagram_videos
WHERE shortcode = $1 AND slide = $2;

-- name: UpsertInstagramVideo :exec
INSERT INTO instagram_videos (shortcode, slide, file_id, file_kind, caption)
VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (shortcode, slide) DO UPDATE
SET file_id = excluded.file_id, file_kind = excluded.file_kind,
    caption = excluded.caption, created_at = now();

-- name: DeleteInstagramVideo :exec
DELETE FROM instagram_videos
WHERE shortcode = $1 AND slide = $2;

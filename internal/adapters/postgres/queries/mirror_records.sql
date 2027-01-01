-- name: InsertMirrorRecord :one
INSERT INTO mirror_records (
    user_id, attempted_at, media_source_url, media_source_kind, item_id, show_tvdb_id, show_title, season, episode_number, last_episode_number,
    episode_title, episode_tvdb_id, episode_tmdb_id, episode_imdb_id, real_played_at, outcome, failure, media_source_identity, written_by
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19)
RETURNING id;

-- name: FinishMirrorRecord :exec
UPDATE mirror_records SET outcome = $2, failure = $3, shown_played_at = $4 WHERE id = $1;

-- name: ListMirrorRecords :many
SELECT id, attempted_at, media_source_url, media_source_kind, show_title, season, episode_number, last_episode_number, episode_title, outcome, failure, written_by
FROM mirror_records
WHERE user_id = $1
ORDER BY id DESC;

-- name: ListFalsePlays :many
SELECT media_source_identity, item_id, attempted_at, show_tvdb_id, season, episode_number, last_episode_number, episode_tvdb_id, episode_tmdb_id, episode_imdb_id,
    shown_played_at, real_played_at
FROM mirror_records
WHERE user_id = $1 AND outcome <> 'failed' AND (shown_played_at IS NULL OR shown_played_at IS DISTINCT FROM real_played_at)
ORDER BY id;

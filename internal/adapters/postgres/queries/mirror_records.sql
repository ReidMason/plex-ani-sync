-- name: InsertMirrorRecord :one
INSERT INTO mirror_records (
    user_id, attempted_at, media_source_url, media_source_kind, item_id, show_tvdb_id, show_title, season, episode_number, last_episode_number,
    episode_title, episode_tvdb_id, episode_tmdb_id, episode_imdb_id, real_played_at, outcome, failure, media_source_identity, written_by, marked_as, trigger
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18, $19, $20, $21)
RETURNING id;

-- name: FinishMirrorRecord :exec
UPDATE mirror_records SET outcome = $2, failure = $3, shown_played_at = $4 WHERE id = $1;

-- name: ListMirrorRecords :many
SELECT id, attempted_at, media_source_url, media_source_kind, show_title, season, episode_number, last_episode_number, episode_title, outcome, failure, written_by, marked_as, trigger
FROM mirror_records
WHERE user_id = $1
ORDER BY id DESC;

-- name: ListFalsePlays :many
SELECT p.media_source_identity, p.item_id, p.attempted_at, p.show_tvdb_id, p.season, p.episode_number, p.last_episode_number, p.episode_title, p.episode_tvdb_id,
    p.episode_tmdb_id, p.episode_imdb_id, p.shown_played_at, p.real_played_at, unwatched.at::timestamptz AS unwatched_at
FROM mirror_records p
LEFT JOIN LATERAL (
    SELECT min(u.attempted_at) AS at
    FROM mirror_records u
    WHERE u.user_id = p.user_id AND u.marked_as = 'unwatched' AND u.outcome = 'succeeded' AND u.media_source_identity = p.media_source_identity
        AND u.item_id = p.item_id AND u.id > p.id
) unwatched ON true
WHERE p.user_id = $1 AND p.marked_as = 'watched' AND p.outcome <> 'failed' AND (p.shown_played_at IS NULL OR p.shown_played_at IS DISTINCT FROM p.real_played_at)
ORDER BY p.id;

-- name: ListRestoredPlays :many
SELECT p.media_source_identity, p.item_id, p.attempted_at, p.show_tvdb_id, p.season, p.episode_number, p.last_episode_number, p.episode_tvdb_id, p.episode_tmdb_id, p.episode_imdb_id
FROM mirror_records p
WHERE p.user_id = $1 AND p.written_by = 'restore' AND p.marked_as = 'watched' AND p.outcome <> 'failed'
    AND NOT EXISTS (
        SELECT 1 FROM mirror_records u
        WHERE u.user_id = p.user_id AND u.marked_as = 'unwatched' AND u.outcome = 'succeeded' AND u.media_source_identity = p.media_source_identity
            AND u.item_id = p.item_id AND u.id > p.id
    )
ORDER BY p.id;

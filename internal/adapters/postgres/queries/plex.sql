-- name: InsertSettingIfMissing :exec
INSERT INTO app_settings (key, value) VALUES ($1, $2)
ON CONFLICT (key) DO NOTHING;

-- name: GetSetting :one
SELECT value FROM app_settings WHERE key = $1;

-- name: UpsertPlexAccount :exec
INSERT INTO plex_accounts (user_id, token_encrypted)
VALUES ($1, $2)
ON CONFLICT (user_id) DO UPDATE
SET token_encrypted = EXCLUDED.token_encrypted, updated_at = now();

-- name: GetPlexAccount :one
SELECT token_encrypted FROM plex_accounts WHERE user_id = $1;

-- name: InsertMediaSource :one
INSERT INTO media_sources (user_id, url, kind) VALUES ($1, $2, $3)
ON CONFLICT (user_id, url) DO NOTHING
RETURNING id, url, kind, included_in_mirror;

-- name: ListMediaSources :many
SELECT id, url, kind, included_in_mirror FROM media_sources WHERE user_id = $1 ORDER BY id;

-- name: SetIncludedInMirror :execrows
UPDATE media_sources SET included_in_mirror = $3 WHERE id = $1 AND user_id = $2;

-- name: DeleteMediaSource :execrows
DELETE FROM media_sources WHERE id = $1 AND user_id = $2;

-- name: GetMediaSource :one
SELECT id, url, kind, included_in_mirror FROM media_sources WHERE id = $1 AND user_id = $2;

-- name: LockMediaSource :one
SELECT id, url, kind, included_in_mirror FROM media_sources WHERE id = $1 AND user_id = $2 FOR NO KEY UPDATE;

-- name: ListSelectedLibraries :many
SELECT library_key, title FROM anime_libraries WHERE media_source_id = $1 ORDER BY title, library_key;

-- name: ClearAnimeLibrariesExcept :exec
DELETE FROM anime_libraries WHERE media_source_id = sqlc.arg(media_source_id) AND library_key <> ALL (sqlc.arg(library_keys)::text[]);

-- name: AddAnimeLibraries :exec
INSERT INTO anime_libraries (media_source_id, library_key, title)
SELECT sqlc.arg(media_source_id), unnest(sqlc.arg(library_keys)::text[]), unnest(sqlc.arg(titles)::text[])
ON CONFLICT (media_source_id, library_key) DO UPDATE SET title = EXCLUDED.title;

-- name: ListAnimeLibrariesForUser :many
SELECT ms.id AS media_source_id, ms.url, ms.kind, al.library_key
FROM anime_libraries al
JOIN media_sources ms ON ms.id = al.media_source_id
WHERE ms.user_id = $1
ORDER BY ms.id, al.library_key;

-- name: ListMirrorLibraries :many
SELECT library_key, title FROM mirror_libraries WHERE media_source_id = $1 ORDER BY title, library_key;

-- name: ClearMirrorLibrariesExcept :exec
DELETE FROM mirror_libraries WHERE media_source_id = sqlc.arg(media_source_id) AND library_key <> ALL (sqlc.arg(library_keys)::text[]);

-- name: AddMirrorLibraries :exec
INSERT INTO mirror_libraries (media_source_id, library_key, title)
SELECT sqlc.arg(media_source_id), unnest(sqlc.arg(library_keys)::text[]), unnest(sqlc.arg(titles)::text[])
ON CONFLICT (media_source_id, library_key) DO UPDATE SET title = EXCLUDED.title;

-- name: ListMirrorLibraryKeysForUser :many
SELECT ml.media_source_id, ml.library_key
FROM mirror_libraries ml
JOIN media_sources ms ON ms.id = ml.media_source_id
WHERE ms.user_id = $1
ORDER BY ml.media_source_id, ml.library_key;

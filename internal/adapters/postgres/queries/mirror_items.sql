-- name: ListMirrorItems :many
SELECT mi.media_source_id, mi.library_key, mi.item_id, mi.server_identity, mi.account_id, mi.watched, mi.copied_from, mi.added_at, mi.read_at, mi.unwatched_since, mi.waiting_episodes, mi.outstanding_since, mi.show_tvdb_id, mi.episodes, mi.shown_played_at, mi.play_noticed_at
FROM mirror_items mi
JOIN media_sources ms ON ms.id = mi.media_source_id
WHERE ms.user_id = $1;

-- name: LockSourcesInMirror :many
SELECT id FROM media_sources
WHERE id = ANY(sqlc.arg(media_source_ids)::bigint[]) AND mirror_direction <> 'off'
ORDER BY id
FOR SHARE;

-- name: LockMirrorLibraries :exec
SELECT 1 FROM mirror_libraries WHERE media_source_id = ANY(sqlc.arg(media_source_ids)::bigint[]) ORDER BY media_source_id, library_key FOR SHARE;

-- name: UpsertMirrorItems :exec
INSERT INTO mirror_items (media_source_id, library_key, item_id, server_identity, account_id, watched, copied_from, added_at, read_at, unwatched_since, waiting_episodes, outstanding_since, show_tvdb_id, episodes, shown_played_at, play_noticed_at)
SELECT ml.media_source_id, ml.library_key, items.item_id, sqlc.arg(server_identity), sqlc.arg(account_id), items.watched, items.copied_from AND can_copy_from, items.added_at, items.read_at,
    CASE WHEN can_copy_from THEN items.unwatched_since END, CASE WHEN can_copy_from OR items.outstanding_since IS NOT NULL THEN items.waiting_episodes END, items.outstanding_since, items.show_tvdb_id, items.episodes, items.shown_played_at, items.play_noticed_at
FROM (
    SELECT unnest(sqlc.arg(library_keys)::text[]) AS library_key, unnest(sqlc.arg(item_ids)::text[]) AS item_id, unnest(sqlc.arg(watched)::boolean[]) AS watched, unnest(sqlc.arg(copied_from)::boolean[]) AS copied_from,
        unnest(sqlc.arg(added_at)::timestamptz[]) AS added_at, unnest(sqlc.arg(read_at)::timestamptz[]) AS read_at,
        unnest(sqlc.arg(unwatched_since)::timestamptz[]) AS unwatched_since, unnest(sqlc.arg(waiting_episodes)::jsonb[]) AS waiting_episodes,
        unnest(sqlc.arg(outstanding_since)::timestamptz[]) AS outstanding_since, unnest(sqlc.arg(show_tvdb_ids)::bigint[]) AS show_tvdb_id, unnest(sqlc.arg(episodes)::jsonb[]) AS episodes,
        unnest(sqlc.arg(shown_played_at)::timestamptz[]) AS shown_played_at, unnest(sqlc.arg(play_noticed_at)::timestamptz[]) AS play_noticed_at
) items
JOIN mirror_libraries ml ON ml.library_key = items.library_key AND ml.media_source_id = ANY(sqlc.arg(media_source_ids)::bigint[])
JOIN media_sources ms ON ms.id = ml.media_source_id
CROSS JOIN LATERAL (SELECT ms.mirror_direction IN ('both_ways', 'copy_from') AS can_copy_from) direction
ON CONFLICT (media_source_id, library_key, item_id) DO UPDATE
SET server_identity = EXCLUDED.server_identity, account_id = EXCLUDED.account_id, watched = EXCLUDED.watched, copied_from = EXCLUDED.copied_from, added_at = EXCLUDED.added_at, read_at = EXCLUDED.read_at,
    unwatched_since = EXCLUDED.unwatched_since, waiting_episodes = EXCLUDED.waiting_episodes, outstanding_since = EXCLUDED.outstanding_since, show_tvdb_id = EXCLUDED.show_tvdb_id, episodes = EXCLUDED.episodes,
    shown_played_at = EXCLUDED.shown_played_at, play_noticed_at = EXCLUDED.play_noticed_at;

-- name: DeleteMirrorItems :exec
DELETE FROM mirror_items mi
USING (
    SELECT unnest(sqlc.arg(media_source_ids)::bigint[]) AS media_source_id, unnest(sqlc.arg(library_keys)::text[]) AS library_key, unnest(sqlc.arg(item_ids)::text[]) AS item_id
) gone
WHERE mi.media_source_id = gone.media_source_id AND mi.library_key = gone.library_key AND mi.item_id = gone.item_id;

-- name: StopCopyingFromMediaSource :exec
UPDATE mirror_items
SET copied_from = false, unwatched_since = NULL, waiting_episodes = CASE WHEN outstanding_since IS NOT NULL THEN waiting_episodes END
WHERE media_source_id = $1;

-- name: DeleteMirrorItemsOfMediaSource :exec
DELETE FROM mirror_items WHERE media_source_id = $1;

-- name: ListMirrorMarksSinceRead :many
SELECT DISTINCT r.id, r.media_source_identity, r.item_id, r.marked_as, r.attempted_at, r.shown_played_at, r.real_played_at
FROM mirror_items mi
JOIN media_sources ms ON ms.id = mi.media_source_id
JOIN mirror_records r ON r.user_id = ms.user_id AND r.media_source_identity = mi.server_identity AND r.item_id = mi.item_id AND r.attempted_at >= mi.read_at
WHERE ms.user_id = $1 AND (r.marked_as = 'watched' OR r.written_by = 'mirror') AND r.outcome <> 'failed'
ORDER BY r.id;

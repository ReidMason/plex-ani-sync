-- name: GetScheduledSync :one
SELECT enabled, mode FROM scheduled_syncs WHERE user_id = $1;

-- name: UpsertScheduledSync :exec
INSERT INTO scheduled_syncs (user_id, enabled, mode, enabled_at)
VALUES (@user_id, @enabled::boolean, @mode, CASE WHEN @enabled::boolean THEN @now::timestamptz END)
ON CONFLICT (user_id) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    mode = EXCLUDED.mode,
    enabled_at = CASE
        WHEN NOT EXCLUDED.enabled THEN NULL
        WHEN scheduled_syncs.enabled THEN scheduled_syncs.enabled_at
        ELSE EXCLUDED.enabled_at
    END;

-- name: ListUsersWithDailyWork :many
SELECT u.id FROM users u
WHERE u.daily_backups
    OR EXISTS (SELECT 1 FROM scheduled_syncs s WHERE s.user_id = u.id AND s.enabled)
    OR EXISTS (SELECT 1 FROM scheduled_mirrors m WHERE m.user_id = u.id AND m.enabled)
    OR EXISTS (SELECT 1 FROM webhook_mirrors w WHERE w.user_id = u.id AND w.needs_starting_point)
ORDER BY u.id;

-- name: GetEnabledScheduledSync :one
SELECT s.user_id, t.username, s.mode, s.enabled_at, s.last_succeeded_at
FROM scheduled_syncs s
JOIN trackers t ON t.user_id = s.user_id AND t.kind = 'anilist'
WHERE s.enabled AND s.user_id = $1;

-- name: MarkScheduledSyncSucceeded :exec
UPDATE scheduled_syncs SET last_succeeded_at = $2 WHERE user_id = $1;

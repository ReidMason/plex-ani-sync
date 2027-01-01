-- name: InsertBackup :one
INSERT INTO backups (user_id, made_at, trigger, origin_kind, origin_address, origin_identity, origin_account_id, items, incomplete, contents_encrypted)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING id;

-- name: ListBackups :many
SELECT id, made_at, trigger, origin_kind, origin_address, origin_identity, items, incomplete
FROM backups
WHERE user_id = $1
ORDER BY made_at DESC, id DESC;

-- name: DeleteBackup :execrows
DELETE FROM backups WHERE id = $1 AND user_id = $2;

-- name: GetBackupContents :one
SELECT made_at, origin_kind, contents_encrypted
FROM backups
WHERE id = $1 AND user_id = $2;

-- name: GetDailyBackups :one
SELECT daily_backups FROM users WHERE id = $1;

-- name: SetDailyBackups :exec
UPDATE users SET daily_backups = $2 WHERE id = $1;

-- name: ListMediaSourceBackupAttempts :many
SELECT id, backed_up_at, backup_failure, backup_failed_at FROM media_sources WHERE user_id = $1;

-- name: RecordMediaSourceBackedUp :exec
UPDATE media_sources SET backed_up_at = $2, backup_failure = '', backup_failed_at = NULL WHERE id = $1;

-- name: RecordMediaSourceBackupFailed :exec
UPDATE media_sources SET backup_failure = $2, backup_failed_at = $3 WHERE id = $1;

-- name: GetTrackerBackupAttempts :one
SELECT backed_up_at, backup_failure, backup_failed_at FROM trackers WHERE user_id = $1 AND kind = $2;

-- name: RecordTrackerBackedUp :exec
UPDATE trackers SET backed_up_at = $4, backup_failure = '', backup_failed_at = NULL
WHERE user_id = $1 AND kind = $2 AND username = $3;

-- name: RecordTrackerBackupFailed :exec
UPDATE trackers SET backup_failure = $4, backup_failed_at = $5
WHERE user_id = $1 AND kind = $2 AND username = $3;

-- name: DeleteExpiredBackups :many
-- Keeps the newest and the newest whole one of each origin. An upload never counts as either, as it can be another person's,
-- and nor does one dated in the future, as the clock was wrong when it was made. An empty one only replaces others that are.
DELETE FROM backups b
WHERE b.trigger IN ('daily', 'before_restore', 'before_mirror')
    AND b.made_at < @made_before
    AND EXISTS (
        SELECT 1 FROM backups newer
        WHERE newer.user_id = b.user_id
            AND newer.origin_kind = b.origin_kind
            AND newer.origin_identity = b.origin_identity
            AND newer.origin_account_id = b.origin_account_id
            AND newer.trigger <> 'uploaded'
            AND newer.made_at <= @now
            AND (newer.made_at, newer.id) > (b.made_at, b.id)
            AND (newer.incomplete = '' OR b.incomplete <> '')
            AND (newer.items > 0 OR b.items = 0)
    )
RETURNING b.id, b.user_id;

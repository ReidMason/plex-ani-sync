-- name: InsertBackup :one
INSERT INTO backups (user_id, made_at, trigger, origin_kind, origin_address, origin_identity, items, incomplete, contents_encrypted)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9)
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

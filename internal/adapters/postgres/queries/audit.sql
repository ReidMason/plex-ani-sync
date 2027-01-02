-- name: InsertAuditRecord :one
INSERT INTO audit_records (user_id, created_at, trigger, anilist_id, before_status, before_progress, after_status, after_progress, outcome, details_encrypted)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING id;

-- name: FinishAuditRecord :exec
UPDATE audit_records
SET after_status = $2, after_progress = $3, outcome = $4, details_encrypted = $5
WHERE id = $1;

-- name: ListAuditRecords :many
SELECT id, created_at, trigger, anilist_id, before_status, before_progress, after_status, after_progress, outcome, details_encrypted
FROM audit_records
WHERE user_id = $1
ORDER BY id DESC;

-- name: InsertAuditRecord :exec
INSERT INTO audit_records (user_id, created_at, trigger, anilist_id, before_status, before_progress, after_status, after_progress, outcome)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9);

-- name: ListAuditRecords :many
SELECT id, created_at, trigger, anilist_id, before_status, before_progress, after_status, after_progress, outcome
FROM audit_records
WHERE user_id = $1
ORDER BY id DESC;

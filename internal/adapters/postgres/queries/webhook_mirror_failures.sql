-- name: UpsertWebhookFailure :exec
INSERT INTO webhook_mirror_failures (user_id, failure, failed_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET failure = EXCLUDED.failure, failed_at = EXCLUDED.failed_at;

-- name: GetWebhookFailure :one
SELECT failure, failed_at FROM webhook_mirror_failures WHERE user_id = $1;

-- name: DeleteWebhookFailure :exec
DELETE FROM webhook_mirror_failures WHERE user_id = $1;

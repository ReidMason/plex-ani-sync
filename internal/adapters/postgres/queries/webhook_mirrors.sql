-- name: GetWebhookMirror :one
SELECT enabled, enabled_at, needs_starting_point FROM webhook_mirrors WHERE user_id = $1;

-- name: UpsertWebhookMirror :one
INSERT INTO webhook_mirrors (user_id, enabled, enabled_at, needs_starting_point)
VALUES (@user_id, @enabled::boolean, CASE WHEN @enabled::boolean THEN @now::timestamptz END, @enabled::boolean)
ON CONFLICT (user_id) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    enabled_at = CASE
        WHEN NOT EXCLUDED.enabled THEN NULL
        WHEN webhook_mirrors.enabled THEN webhook_mirrors.enabled_at
        ELSE EXCLUDED.enabled_at
    END,
    needs_starting_point = EXCLUDED.enabled AND (webhook_mirrors.needs_starting_point OR NOT webhook_mirrors.enabled)
RETURNING needs_starting_point;

-- name: FinishWebhookStartingPoint :exec
-- Changes nothing once the User has turned it off and on again, which asks for another.
UPDATE webhook_mirrors SET needs_starting_point = false WHERE user_id = $1 AND enabled_at = $2;

-- name: GetScheduledMirror :one
SELECT enabled, enabled_at, last_succeeded_at, needs_starting_point FROM scheduled_mirrors WHERE user_id = $1;

-- name: UpsertScheduledMirror :one
INSERT INTO scheduled_mirrors (user_id, enabled, enabled_at, needs_starting_point)
VALUES (@user_id, @enabled::boolean, CASE WHEN @enabled::boolean THEN @now::timestamptz END, @enabled::boolean)
ON CONFLICT (user_id) DO UPDATE SET
    enabled = EXCLUDED.enabled,
    enabled_at = CASE
        WHEN NOT EXCLUDED.enabled THEN NULL
        WHEN scheduled_mirrors.enabled THEN scheduled_mirrors.enabled_at
        ELSE EXCLUDED.enabled_at
    END,
    needs_starting_point = EXCLUDED.enabled AND (scheduled_mirrors.needs_starting_point OR NOT scheduled_mirrors.enabled)
RETURNING needs_starting_point;

-- name: FinishStartingPoint :exec
-- Changes nothing once the User has turned it off and on again, which asks for another.
UPDATE scheduled_mirrors SET needs_starting_point = false WHERE user_id = $1 AND enabled_at = $2;

-- name: MarkScheduledMirrorSucceeded :exec
UPDATE scheduled_mirrors SET last_succeeded_at = $2, needs_starting_point = false WHERE user_id = $1;

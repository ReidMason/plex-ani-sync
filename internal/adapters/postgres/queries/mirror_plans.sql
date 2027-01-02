-- name: UpsertMirrorPlan :exec
INSERT INTO mirror_plans (user_id, plan, made_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET plan = EXCLUDED.plan, made_at = EXCLUDED.made_at;

-- name: DeleteMirrorPlan :exec
DELETE FROM mirror_plans WHERE user_id = $1;

-- name: GetMirrorPlan :one
SELECT plan, made_at FROM mirror_plans WHERE user_id = $1;

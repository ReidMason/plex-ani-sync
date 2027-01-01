-- name: UpsertRestorePlan :exec
INSERT INTO restore_plans (user_id, plan_encrypted, made_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET plan_encrypted = EXCLUDED.plan_encrypted, made_at = EXCLUDED.made_at;

-- name: GetRestorePlan :one
SELECT plan_encrypted, made_at FROM restore_plans WHERE user_id = $1;

-- name: UpsertSyncPlan :exec
INSERT INTO sync_plans (user_id, plan, computed_at, trigger, outcome) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id) DO UPDATE SET
    plan = EXCLUDED.plan,
    computed_at = EXCLUDED.computed_at,
    trigger = EXCLUDED.trigger,
    outcome = EXCLUDED.outcome;

-- name: GetSyncPlan :one
SELECT plan, computed_at, trigger, outcome FROM sync_plans WHERE user_id = $1;

-- name: RecordFailedSyncPlan :exec
INSERT INTO sync_plans (user_id, plan, computed_at, trigger, outcome) VALUES ($1, '{"changes":[],"skipped":[]}', $2, $3, 'failed')
ON CONFLICT (user_id) DO UPDATE SET
    computed_at = EXCLUDED.computed_at,
    trigger = EXCLUDED.trigger,
    outcome = 'failed';

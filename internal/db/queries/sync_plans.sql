-- name: UpsertSyncPlan :exec
INSERT INTO sync_plans (user_id, plan, computed_at, trigger, outcome) VALUES ($1, $2, $3, $4, $5)
ON CONFLICT (user_id) DO UPDATE SET
    plan = EXCLUDED.plan,
    computed_at = EXCLUDED.computed_at,
    trigger = EXCLUDED.trigger,
    outcome = EXCLUDED.outcome,
    mode = 'dry_run',
    written = 0,
    failed = '[]',
    notice = NULL;

-- name: GetSyncPlan :one
SELECT plan, computed_at, trigger, outcome, mode, written, failed, notice FROM sync_plans WHERE user_id = $1;

-- name: RecordFailedSyncPlan :exec
INSERT INTO sync_plans (user_id, plan, computed_at, trigger, outcome) VALUES ($1, '{"changes":[],"skipped":[]}', $2, $3, 'failed')
ON CONFLICT (user_id) DO UPDATE SET
    computed_at = EXCLUDED.computed_at,
    trigger = EXCLUDED.trigger,
    outcome = 'failed',
    mode = 'dry_run',
    written = 0,
    failed = '[]',
    notice = NULL;

-- name: RecordSyncPlanApplied :exec
UPDATE sync_plans SET mode = $2, written = $3, failed = $4, notice = $5, outcome = $6 WHERE user_id = $1;

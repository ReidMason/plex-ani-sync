-- name: UpsertSyncPlan :exec
INSERT INTO sync_plans (user_id, plan, computed_at, trigger, outcome, mode) VALUES ($1, $2, $3, $4, $5, $6)
ON CONFLICT (user_id) DO UPDATE SET
    plan = EXCLUDED.plan,
    computed_at = EXCLUDED.computed_at,
    trigger = EXCLUDED.trigger,
    outcome = EXCLUDED.outcome,
    mode = EXCLUDED.mode,
    written = 0,
    failed = '[]',
    notice = NULL;

-- name: GetSyncPlan :one
SELECT plan, computed_at, trigger, outcome, mode, written, failed, notice FROM sync_plans WHERE user_id = $1;

-- name: RecordFailedSyncPlan :exec
INSERT INTO sync_plans (user_id, plan, computed_at, trigger, outcome) VALUES ($1, '{"changes":[],"skipped":[]}', $2, $3, 'failed')
ON CONFLICT (user_id) DO UPDATE SET outcome = 'failed';

-- name: RecordSyncPlanApplied :exec
UPDATE sync_plans SET mode = $2, written = $3, failed = $4, notice = $5, outcome = $6, plan = $7 WHERE user_id = $1;

-- name: RecordManualApply :exec
UPDATE sync_plans SET plan = $2, written = written + $3, failed = $4 WHERE user_id = $1;

-- name: DeleteSyncPlan :exec
DELETE FROM sync_plans WHERE user_id = $1;

-- name: UpsertMirrorRun :exec
INSERT INTO mirror_runs (user_id, run, ran_at) VALUES ($1, $2, $3)
ON CONFLICT (user_id) DO UPDATE SET run = EXCLUDED.run, ran_at = EXCLUDED.ran_at;

-- name: GetMirrorRun :one
SELECT run, ran_at FROM mirror_runs WHERE user_id = $1;

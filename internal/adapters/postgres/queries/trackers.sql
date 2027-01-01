-- name: UpsertTracker :exec
INSERT INTO trackers (user_id, kind, username) VALUES ($1, $2, $3)
ON CONFLICT (user_id, kind) DO UPDATE SET
    username = EXCLUDED.username,
    -- a token authorises one AniList account, so changing the username invalidates it
    token_encrypted = CASE WHEN trackers.username = EXCLUDED.username THEN trackers.token_encrypted END,
    backed_up_at = CASE WHEN trackers.username = EXCLUDED.username THEN trackers.backed_up_at END,
    backup_failure = CASE WHEN trackers.username = EXCLUDED.username THEN trackers.backup_failure ELSE '' END,
    backup_failed_at = CASE WHEN trackers.username = EXCLUDED.username THEN trackers.backup_failed_at END;

-- name: UpsertAuthorisedTracker :exec
INSERT INTO trackers (user_id, kind, username, token_encrypted) VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, kind) DO UPDATE SET
    username = EXCLUDED.username,
    token_encrypted = EXCLUDED.token_encrypted,
    backed_up_at = CASE WHEN trackers.username = EXCLUDED.username THEN trackers.backed_up_at END,
    backup_failure = CASE WHEN trackers.username = EXCLUDED.username THEN trackers.backup_failure ELSE '' END,
    backup_failed_at = CASE WHEN trackers.username = EXCLUDED.username THEN trackers.backup_failed_at END;

-- name: GetTrackerUsername :one
SELECT username FROM trackers WHERE user_id = $1 AND kind = $2;

-- name: GetTrackerStatus :one
SELECT username, (token_encrypted IS NOT NULL)::boolean AS authorised FROM trackers WHERE user_id = $1 AND kind = $2;

-- name: DeleteTracker :exec
DELETE FROM trackers WHERE user_id = $1 AND kind = $2;

-- name: GetTrackerToken :one
SELECT token_encrypted FROM trackers WHERE user_id = $1 AND kind = $2 AND token_encrypted IS NOT NULL;

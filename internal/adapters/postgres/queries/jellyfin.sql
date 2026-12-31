-- name: InsertJellyfinSignIn :exec
INSERT INTO jellyfin_sign_ins (media_source_id, token_encrypted, device_id, jellyfin_user_id)
VALUES ($1, $2, $3, $4);

-- name: GetJellyfinSignIn :one
SELECT token_encrypted, device_id, jellyfin_user_id FROM jellyfin_sign_ins WHERE media_source_id = $1;

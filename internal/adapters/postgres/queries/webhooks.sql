-- name: InsertWebhookAddressIfMissing :exec
INSERT INTO webhook_addresses (media_source_id, address_hash, address_encrypted)
SELECT ms.id, sqlc.arg(address_hash), sqlc.arg(address_encrypted)
FROM media_sources ms
WHERE ms.id = sqlc.arg(media_source_id) AND ms.user_id = sqlc.arg(user_id)
ON CONFLICT (media_source_id) DO NOTHING;

-- name: ReplaceWebhookAddress :execrows
INSERT INTO webhook_addresses (media_source_id, address_hash, address_encrypted)
SELECT ms.id, sqlc.arg(address_hash), sqlc.arg(address_encrypted)
FROM media_sources ms
WHERE ms.id = sqlc.arg(media_source_id) AND ms.user_id = sqlc.arg(user_id)
ON CONFLICT (media_source_id) DO UPDATE
SET address_hash = EXCLUDED.address_hash, address_encrypted = EXCLUDED.address_encrypted, last_message_at = NULL;

-- name: GetWebhookAddress :one
SELECT wa.address_encrypted, wa.last_message_at
FROM webhook_addresses wa
JOIN media_sources ms ON ms.id = wa.media_source_id
WHERE ms.id = sqlc.arg(media_source_id) AND ms.user_id = sqlc.arg(user_id);

-- name: FindWebhookSource :one
SELECT ms.id, ms.user_id, ms.url, ms.kind, ms.mirror_direction
FROM webhook_addresses wa
JOIN media_sources ms ON ms.id = wa.media_source_id
WHERE wa.address_hash = $1;

-- name: RecordWebhookMessage :execrows
UPDATE webhook_addresses SET last_message_at = sqlc.arg(arrived_at)
WHERE address_hash = sqlc.arg(address_hash);

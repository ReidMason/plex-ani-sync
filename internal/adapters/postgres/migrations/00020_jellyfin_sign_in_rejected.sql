-- +goose Up
ALTER TABLE jellyfin_sign_ins ADD COLUMN rejected boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE jellyfin_sign_ins DROP COLUMN rejected;

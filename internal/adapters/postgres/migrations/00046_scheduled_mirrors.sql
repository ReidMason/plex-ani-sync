-- +goose Up
CREATE TABLE scheduled_mirrors (
    user_id              bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    enabled              boolean NOT NULL,
    enabled_at           timestamptz,
    last_succeeded_at    timestamptz,
    needs_starting_point boolean NOT NULL DEFAULT false
);

ALTER TABLE mirror_records ADD COLUMN trigger text NOT NULL DEFAULT 'manual' CHECK (trigger IN ('manual', 'scheduled'));

-- +goose Down
ALTER TABLE mirror_records DROP COLUMN trigger;
DROP TABLE scheduled_mirrors;

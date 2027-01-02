-- +goose Up
CREATE TABLE webhook_mirrors (
    user_id              bigint PRIMARY KEY REFERENCES users (id) ON DELETE CASCADE,
    enabled              boolean NOT NULL,
    enabled_at           timestamptz,
    needs_starting_point boolean NOT NULL DEFAULT false
);

-- Not known for items remembered before this.
ALTER TABLE mirror_items ADD COLUMN show_tvdb_id bigint;

ALTER TABLE mirror_records DROP CONSTRAINT mirror_records_trigger_check;
ALTER TABLE mirror_records ADD CONSTRAINT mirror_records_trigger_check CHECK (trigger IN ('manual', 'scheduled', 'webhook'));

-- +goose Down
UPDATE mirror_records SET trigger = 'scheduled' WHERE trigger = 'webhook';
ALTER TABLE mirror_records DROP CONSTRAINT mirror_records_trigger_check;
ALTER TABLE mirror_records ADD CONSTRAINT mirror_records_trigger_check CHECK (trigger IN ('manual', 'scheduled'));
ALTER TABLE mirror_items DROP COLUMN show_tvdb_id;
DROP TABLE webhook_mirrors;

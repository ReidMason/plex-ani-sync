-- +goose Up
-- An Entry a Restore deleted has nothing after. The details can hold private notes, so they are sealed.
ALTER TABLE audit_records
    DROP CONSTRAINT audit_records_trigger_check,
    DROP CONSTRAINT audit_records_outcome_check,
    ADD CONSTRAINT audit_records_trigger_check CHECK (trigger IN ('manual', 'scheduled', 'restore')),
    ADD CONSTRAINT audit_records_outcome_check CHECK (outcome IN ('succeeded', 'failed', 'not_attempted', 'unconfirmed')),
    ALTER COLUMN after_status DROP NOT NULL,
    ALTER COLUMN after_progress DROP NOT NULL,
    ADD CONSTRAINT audit_records_after_check CHECK ((after_status IS NULL) = (after_progress IS NULL)),
    ADD COLUMN details_encrypted bytea;

-- +goose Down
DELETE FROM audit_records WHERE trigger = 'restore';
ALTER TABLE audit_records
    DROP COLUMN details_encrypted,
    DROP CONSTRAINT audit_records_after_check,
    ALTER COLUMN after_progress SET NOT NULL,
    ALTER COLUMN after_status SET NOT NULL,
    DROP CONSTRAINT audit_records_outcome_check,
    DROP CONSTRAINT audit_records_trigger_check,
    ADD CONSTRAINT audit_records_outcome_check CHECK (outcome IN ('succeeded', 'failed', 'not_attempted')),
    ADD CONSTRAINT audit_records_trigger_check CHECK (trigger IN ('manual', 'scheduled'));

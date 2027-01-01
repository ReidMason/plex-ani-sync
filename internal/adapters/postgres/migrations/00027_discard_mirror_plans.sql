-- +goose Up
-- Plans made before now lack what applying them needs.
DELETE FROM mirror_plans;

-- +goose Down
SELECT 1;

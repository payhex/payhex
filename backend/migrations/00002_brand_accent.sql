-- +goose Up
ALTER TABLE applications ADD COLUMN brand_accent TEXT NOT NULL DEFAULT 'graphite'
    CHECK (brand_accent IN ('graphite', 'blue', 'indigo'));
PRAGMA user_version = 2;

-- +goose Down
ALTER TABLE applications DROP COLUMN brand_accent;
PRAGMA user_version = 1;

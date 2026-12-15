-- Marks which layouts the nightly job learned from trips, so it can withdraw them (restore
-- the seed, or delete) without touching seeded or hand-made rows.

-- +goose Up
ALTER TABLE layout ADD COLUMN source text NOT NULL DEFAULT 'seed' CHECK (source IN ('seed', 'learned'));

-- +goose Down
ALTER TABLE layout DROP COLUMN source;

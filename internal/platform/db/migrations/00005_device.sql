-- Anonymous devices (Phase 2). Only sha256(token) is stored; the token itself never is.
-- Tokens expire after 90 days; the nightly job deletes expired rows.

-- +goose Up
CREATE TABLE device (
    token_hash  bytea       PRIMARY KEY CHECK (length(token_hash) = 32),
    created_at  timestamptz NOT NULL,
    expires_at  timestamptz NOT NULL
);
CREATE INDEX device_expires_at_idx ON device (expires_at);

-- +goose Down
DROP TABLE device;

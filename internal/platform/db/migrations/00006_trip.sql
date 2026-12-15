-- Trips (Phase 2): the order categories were ticked in at one store, and when. No item
-- names, no location, no client timestamps. Deleted 90 days after upload by the nightly job.
-- No foreign key to device: a trip outlives its token (it is deleted by age), and
-- DELETE /v1/devices/me deletes a device's trips explicitly.

-- +goose Up
CREATE TABLE trip (
    id              uuid        PRIMARY KEY DEFAULT gen_random_uuid(),
    store_id        text        NOT NULL REFERENCES store(id),
    device_hash     bytea       NOT NULL CHECK (length(device_hash) = 32),
    created_at      timestamptz NOT NULL,
    day             date        NOT NULL,              -- upload date in Europe/London
    client_version  text        NOT NULL CHECK (length(client_version) BETWEEN 1 AND 40),
    UNIQUE (device_hash, store_id, day)
);
CREATE INDEX trip_store_created_idx ON trip (store_id, created_at);
CREATE INDEX trip_created_idx ON trip (created_at);
CREATE INDEX trip_device_day_idx ON trip (device_hash, day);

CREATE TABLE trip_step (
    trip_id      uuid NOT NULL REFERENCES trip(id) ON DELETE CASCADE,
    position     int  NOT NULL CHECK (position >= 0),
    category_id  text NOT NULL REFERENCES category(id),
    seconds      int  NOT NULL CHECK (seconds BETWEEN 0 AND 7200),
    PRIMARY KEY (trip_id, position)
);

-- +goose Down
DROP TABLE trip_step;
DROP TABLE trip;

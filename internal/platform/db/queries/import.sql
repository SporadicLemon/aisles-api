-- name: LockImport :exec
-- Only one import runs at a time; the lock is released when the transaction ends.
SELECT pg_advisory_xact_lock(7340117);

-- name: CountActiveStores :one
SELECT count(*) FROM store WHERE active;

-- name: UpsertStore :batchexec
INSERT INTO store (id, chain_id, format, name, locality, postcode, location, osm_ref, active, seen_at, updated_at)
VALUES (@id, @chain_id, @format, @name, @locality, @postcode,
        ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography,
        @osm_ref, true, @now, @now)
ON CONFLICT (osm_ref) DO UPDATE SET
    chain_id   = EXCLUDED.chain_id,
    format     = EXCLUDED.format,
    name       = EXCLUDED.name,
    locality   = EXCLUDED.locality,
    postcode   = EXCLUDED.postcode,
    location   = EXCLUDED.location,
    active     = true,
    seen_at    = EXCLUDED.seen_at,
    updated_at = EXCLUDED.updated_at;

-- name: DeactivateUnseen :execrows
UPDATE store SET active = false, updated_at = @now
WHERE active AND seen_at < @now;

-- name: TryLockLearn :one
-- Session lock: held across the job's transactions on one connection. The importer uses 7340117.
SELECT pg_try_advisory_lock(7340118);

-- name: UnlockLearn :one
SELECT pg_advisory_unlock(7340118);

-- name: DeleteExpiredDevices :execrows
DELETE FROM device WHERE expires_at < @now;

-- name: DeleteTripsBefore :execrows
DELETE FROM trip WHERE created_at < @cutoff;

-- name: TripStepsSince :many
-- Every step of every trip since cutoff, with its store's chain and format, in trip order.
SELECT t.id AS trip_id, t.store_id, s.chain_id, s.format, t.device_hash, t.created_at,
       ts.category_id, ts.seconds
FROM trip t
JOIN store s ON s.id = t.store_id
JOIN trip_step ts ON ts.trip_id = t.id
WHERE t.created_at >= @cutoff
ORDER BY t.id, ts.position;

-- name: AllLayouts :many
SELECT scope, scope_id, ordering, source FROM layout;

-- name: AllSeeds :many
SELECT scope, scope_id, ordering FROM layout_seed;

-- name: UpsertLearnedLayout :execrows
-- The version moves only when the ordering does, so phones' cached copies stay valid.
-- Only the job's own rows and seeded rows (restorable from layout_seed) are replaced; a
-- hand-made row is left alone, and no row back means the job didn't publish.
INSERT INTO layout (scope, scope_id, ordering, confidence, sample_size, version, computed_at, source)
VALUES (@scope, @scope_id, @ordering::text[], @confidence, @sample_size, 1, @now, 'learned')
ON CONFLICT (scope, scope_id) DO UPDATE SET
    ordering    = EXCLUDED.ordering,
    confidence  = EXCLUDED.confidence,
    sample_size = EXCLUDED.sample_size,
    computed_at = EXCLUDED.computed_at,
    source      = 'learned',
    version     = layout.version + CASE WHEN layout.ordering = EXCLUDED.ordering THEN 0 ELSE 1 END
WHERE layout.source = 'learned'
   OR EXISTS (SELECT 1 FROM layout_seed s WHERE s.scope = layout.scope AND s.scope_id = layout.scope_id);

-- name: RestoreSeedLayout :exec
UPDATE layout
SET ordering = @ordering::text[], source = 'seed', confidence = NULL, sample_size = 0,
    version = version + 1, computed_at = @now
WHERE scope = @scope AND scope_id = @scope_id AND source = 'learned';

-- name: DeleteLearnedLayout :exec
DELETE FROM layout WHERE scope = @scope AND scope_id = @scope_id AND source = 'learned';

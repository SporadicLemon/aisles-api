-- name: StoreIsActive :one
SELECT EXISTS (SELECT 1 FROM store WHERE id = @store_id AND active);

-- name: CountDeviceTripsOnDay :one
SELECT count(*) FROM trip WHERE device_hash = @device_hash AND day = @day;

-- name: InsertTrip :one
-- No row back means this device already sent a trip for this store today.
INSERT INTO trip (store_id, device_hash, created_at, day, client_version)
VALUES (@store_id, @device_hash, @created_at, @day, @client_version)
ON CONFLICT (device_hash, store_id, day) DO NOTHING
RETURNING id;

-- name: InsertTripSteps :copyfrom
INSERT INTO trip_step (trip_id, position, category_id, seconds) VALUES (@trip_id, @position, @category_id, @seconds);

-- name: DeleteDeviceTrips :exec
DELETE FROM trip WHERE device_hash = @device_hash;

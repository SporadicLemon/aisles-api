-- name: InsertDevice :exec
INSERT INTO device (token_hash, created_at, expires_at) VALUES (@token_hash, @created_at, @expires_at);

-- name: DeviceActive :one
SELECT EXISTS (SELECT 1 FROM device WHERE token_hash = @token_hash AND expires_at > @now);

-- name: DeleteDevice :exec
DELETE FROM device WHERE token_hash = @token_hash;

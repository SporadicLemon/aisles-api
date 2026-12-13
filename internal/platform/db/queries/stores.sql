-- name: StoresInBox :many
-- Active stores inside the box, nearest to (lat, lng) first.
SELECT s.id, s.chain_id, c.name AS chain_name, s.format, s.name, s.locality, s.postcode,
       ST_Y(s.location::geometry)::float8 AS lat,
       ST_X(s.location::geometry)::float8 AS lng
FROM store s
JOIN chain c ON c.id = s.chain_id
WHERE s.active
  AND s.location && ST_MakeEnvelope(@min_lng::float8, @min_lat::float8, @max_lng::float8, @max_lat::float8, 4326)::geography
ORDER BY s.location <-> ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography, s.id
LIMIT 200;

-- name: StoreByID :one
SELECT s.id, s.chain_id, c.name AS chain_name, s.format, s.name, s.locality, s.postcode,
       ST_Y(s.location::geometry)::float8 AS lat,
       ST_X(s.location::geometry)::float8 AS lng
FROM store s
JOIN chain c ON c.id = s.chain_id
WHERE s.id = @id AND s.active;

-- name: StoresNear :many
-- Active stores within 10 km of (lat, lng), nearest first.
SELECT s.id, s.chain_id, c.name AS chain_name, s.format, s.name, s.locality, s.postcode,
       ST_Y(s.location::geometry)::float8 AS lat,
       ST_X(s.location::geometry)::float8 AS lng
FROM store s
JOIN chain c ON c.id = s.chain_id
WHERE s.active
  AND ST_DWithin(s.location, ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography, 10000)
ORDER BY s.location <-> ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography, s.id
LIMIT 20;

-- name: StoresSearch :many
-- Active stores whose name, town or postcode contains words like q (pg_trgm word
-- similarity, default threshold 0.6), best match first.
SELECT s.id, s.chain_id, c.name AS chain_name, s.format, s.name, s.locality, s.postcode,
       ST_Y(s.location::geometry)::float8 AS lat,
       ST_X(s.location::geometry)::float8 AS lng
FROM store s
JOIN chain c ON c.id = s.chain_id
WHERE s.active
  AND lower(@q::text) <% s.search_text
ORDER BY word_similarity(lower(@q::text), s.search_text) DESC, s.id
LIMIT 20;

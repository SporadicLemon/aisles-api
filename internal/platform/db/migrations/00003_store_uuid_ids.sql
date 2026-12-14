-- Store ids change from 'st_' + 12 base32 characters to the UUIDv5 of the store's
-- OpenStreetMap ref (importer.StoreID). Store-scoped layouts follow their store.

-- +goose Up
CREATE EXTENSION IF NOT EXISTS "uuid-ossp";

UPDATE layout l
SET scope_id = uuid_generate_v5('40571a9d-8775-4c93-9190-a6653cee2800', s.osm_ref)::text
FROM store s
WHERE l.scope = 'store' AND l.scope_id = s.id;

UPDATE store
SET id = uuid_generate_v5('40571a9d-8775-4c93-9190-a6653cee2800', osm_ref)::text;

-- Only needed for the rewrite above.
DROP EXTENSION "uuid-ossp";

-- +goose Down
-- The old ids cannot be computed in SQL (base32 of SHA-256), so going down keeps the UUIDs.
-- Running an older build afterwards needs a fresh import (make import).
SELECT 1;

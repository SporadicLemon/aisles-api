-- +goose Up
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE category (
    id           text PRIMARY KEY,
    name         text NOT NULL,
    default_rank integer NOT NULL UNIQUE
);

CREATE TABLE chain (
    id   text PRIMARY KEY,
    name text NOT NULL
);

CREATE TABLE store (
    id          text PRIMARY KEY,
    chain_id    text NOT NULL REFERENCES chain (id),
    format      text NOT NULL,
    name        text NOT NULL,
    locality    text,
    postcode    text,
    search_text text GENERATED ALWAYS AS (
        lower(name || ' ' || coalesce(locality, '') || ' ' || coalesce(postcode, ''))
    ) STORED,
    location    geography(Point, 4326) NOT NULL,
    osm_ref     text NOT NULL UNIQUE,
    active      boolean NOT NULL DEFAULT true,
    seen_at     timestamptz NOT NULL,
    updated_at  timestamptz NOT NULL DEFAULT now()
);

CREATE INDEX store_location_idx ON store USING gist (location);
CREATE INDEX store_search_trgm_idx ON store USING gin (search_text gin_trgm_ops);
CREATE INDEX store_chain_format_idx ON store (chain_id, format);

CREATE TABLE layout (
    scope       text NOT NULL CHECK (scope IN ('store', 'chain_format', 'chain', 'national')),
    scope_id    text NOT NULL,
    ordering    text[] NOT NULL,
    confidence  real,
    sample_size integer NOT NULL DEFAULT 0 CHECK (sample_size >= 0),
    version     integer NOT NULL DEFAULT 1 CHECK (version >= 1),
    computed_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (scope, scope_id)
);

-- +goose Down
DROP TABLE layout;
DROP TABLE store;
DROP TABLE chain;
DROP TABLE category;

# Aisles — design

Status: approved direction, Phase 1 planned. Date: 2026-12-13. UK only.

This is the Go version of the store-layouts design first written in the Tick Happens
(formerly Sortie) app repo (`docs/superpowers/specs/2026-12-13-store-layouts-design.md`, PR SporadicLemon/sortie-mobile#40).
Where the two differ, **this document wins**. What changed: the server is Go (`net/http`), not
Ktor; there is no shared Kotlin contract module and no API description file; store data comes
from one Overpass query using 18 verified Wikidata brand IDs.

## 1. Intent

Shopping lists should come out in the order you walk the shop. Aisles is a **separate
product**: a public HTTP API that knows UK supermarkets and the walking order of their
sections. Tick Happens is its first client, not its owner; another list app or a web page could use
it later.

Store layouts come from shoppers: mostly passively (the order they tick things off), plus
optional "it's in aisle 7" tips.

## 2. Market position (UK)

Tesco, Sainsbury's and Morrisons already guide shoppers around *their own* shops in their own
apps, from their own planograms. Aisles does not compete there. It serves:

- households that shop at several chains with one list;
- chains without that feature (Aldi, Lidl, Co-op, Iceland, independents);
- shared lists, which the supermarket apps don't do.

## 3. Goals, non-goals, failure

**Goals**

- Find the shop someone is in from a coarse area, or by name or postcode.
- Serve a walking order of ~18 section categories for any UK chain store.
- Learn each store's order from shoppers' tick sequences (Phase 2).
- Optional item-level aisle tips (Phase 3).
- Close to £0 a month until there are real users.

**Not doing**

- Real planograms, shelf positions, indoor maps, stock or prices.
- Retailer-supplied data.
- Accounts. Clients are anonymous devices.

**Would count as failure**

- A client's exact location, list contents or shopping habits reaching the server without
  clear opt-in.
- A handful of bad contributions scrambling a store's order.
- The API going down taking the app's lists down with it (the app must work offline without it).
- An OpenStreetMap licence breach.

## 4. Key ideas

1. **Order of sections, not planograms.** About 18 categories per store, which change rarely.
2. **One category list.** Both sides use the same category ids: `produce`, `bakery`,
   `meat_fish`, `deli`, `chilled_dairy`, `ready_meals`, `free_from`, `cupboard`, `world_foods`,
   `breakfast`, `snacks`, `drinks`, `alcohol`, `frozen`, `household`, `health_beauty`, `baby`,
   `pet`. These are the same ids, in the same default order, as the app's `ShopCategory`.
3. **Ticking is the data** (Phase 2). The order categories get ticked in is a noisy sample of
   the layout. Pairwise "A before B" counts, combined with a Copeland ranking, give the order.
4. **Fall back by level.** Store → chain + format (e.g. Tesco Express) → chain → national
   default.

## 5. Stack

| Concern | Choice | Why |
| :--- | :--- | :--- |
| Language | Go 1.26 | Your choice. |
| HTTP | standard library `net/http` (method and path patterns) | No third-party router; fewest dependencies; patched with Go. |
| Database | Postgres 17 + PostGIS + `pg_trgm` on **Neon** (London) | Relational data, geo queries, free tier, standard Postgres. |
| DB driver | `jackc/pgx/v5` (`pgxpool`) | The standard for Postgres in Go. |
| Queries | `sqlc` (pgx/v5 output), run with `go tool sqlc` | Typed Go generated from plain SQL; no ORM. |
| Migrations | `pressly/goose/v3`, embedded SQL files | Go-native; runs from our own binary. |
| Geohash | `mmcloughlin/geohash` | Small, well tested. |
| Rate limiting | `golang.org/x/time/rate` | Token bucket, maintained by the Go team. |
| Tests | standard `testing`, `testcontainers-go` with `postgis/postgis` | Real PostGIS in tests; no database mocks. |
| Hosting | Cloud Run service + Cloud Run job, `europe-west2` | Free tier; UK region. |

## 6. Architecture

```
 App (KMP) ───── HTTPS/JSON /v1 ──► aisles-api (Cloud Run service, net/http)
                                        │
                                        ▼
                                 Neon Postgres + PostGIS (London)
                                        ▲
 aisles-admin ──────────────────────────┘   migrate (run by the deploy workflow)
                                            · import-stores (weekly Cloud Run job, Overpass)
                                            · learn-layouts (nightly job, Phase 2)
```

**Code layout: grouped by feature, small interfaces defined where they're used.**

```
cmd/
  aisles-api/        HTTP server (exists)
  aisles-admin/      migrate | import-stores  (one binary, run as a Cloud Run job)
internal/
  server/            router, JSON helpers, error format (exists)
  platform/
    config/          environment variables → Config
    db/              pgxpool setup; migrations/ (embedded goose SQL), queries/ (sqlc SQL), dbgen/ (sqlc output)
    dbtest/          testcontainers PostGIS for tests
    middleware/      request id, logging, recover, security headers, body limit, rate limit, client IP
  catalog/           categories and chains: ids, default order, Wikidata → chain + format
  stores/            nearby (by geohash cell), search, get; handlers + service
  postcodes/         postcodes.io client (postcode → lat/lng)
  layouts/           best layout for a store, with fallback; ETag
  importer/          Overpass fetch → parse → upsert → deactivate missing
```

Interfaces exist only where there's a real seam: the postcode lookup (an external service),
the Overpass fetch (an external service), and the clock. The database is never mocked;
tests run against PostGIS in Docker.

**No API description file** (your choice). The JSON shapes are fixed by **golden files** in
`testdata/` that the handler tests compare byte for byte. The app copies those files into its
own parser tests, so a change on either side breaks a test.

## 7. Data model (Postgres)

Phase 1 tables (Phase 2's are below; `tip` and `tip_vote` arrive with Phase 3):

```sql
CREATE EXTENSION IF NOT EXISTS postgis;
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE category (id text PRIMARY KEY, name text NOT NULL, default_rank int NOT NULL UNIQUE);
CREATE TABLE chain    (id text PRIMARY KEY, name text NOT NULL);

CREATE TABLE store (
  id          text PRIMARY KEY,                 -- UUIDv5 of osm_ref (importer.StoreNamespace)
  chain_id    text NOT NULL REFERENCES chain(id),
  format      text NOT NULL,                    -- 'extra', 'express', 'local', 'supermarket', …
  name        text NOT NULL,
  locality    text,                             -- addr:city, else addr:town / suburb / place
  postcode    text,
  search_text text GENERATED ALWAYS AS
                (lower(name || ' ' || coalesce(locality, '') || ' ' || coalesce(postcode, ''))) STORED,
  location    geography(Point, 4326) NOT NULL,
  osm_ref     text NOT NULL UNIQUE,             -- 'node/123', 'way/456', 'relation/789'
  active      boolean NOT NULL DEFAULT true,
  seen_at     timestamptz NOT NULL,             -- last import that contained it
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX store_location_idx ON store USING gist (location);
CREATE INDEX store_search_trgm_idx ON store USING gin (search_text gin_trgm_ops);

CREATE TABLE layout (
  scope        text NOT NULL CHECK (scope IN ('store','chain_format','chain','national')),
  scope_id     text NOT NULL,
  ordering     text[] NOT NULL,
  confidence   real,
  sample_size  int  NOT NULL DEFAULT 0,
  version      int  NOT NULL DEFAULT 1,
  computed_at  timestamptz NOT NULL DEFAULT now(),
  source       text NOT NULL DEFAULT 'seed' CHECK (source IN ('seed','learned')),  -- Phase 2
  PRIMARY KEY (scope, scope_id)
);
```

Seeded by migration: the 18 categories, the 10 chains, and the national layout (categories in
`default_rank` order).

```sql
-- Hand-written orders (Phase 2): the starting point for learning, and what `layout` falls
-- back to when learned data is withdrawn. National, plus Aldi and Lidl chain orders.
CREATE TABLE layout_seed (
  scope     text   NOT NULL CHECK (scope IN ('chain_format','chain','national')),
  scope_id  text   NOT NULL,
  ordering  text[] NOT NULL,
  PRIMARY KEY (scope, scope_id)
);

-- Phase 2: anonymous devices and their trips. Only sha256(token) is stored.
CREATE TABLE device (
  token_hash  bytea PRIMARY KEY CHECK (length(token_hash) = 32),
  created_at  timestamptz NOT NULL,
  expires_at  timestamptz NOT NULL                -- 90 days after created_at
);
CREATE TABLE trip (
  id              uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  store_id        text NOT NULL REFERENCES store(id),
  device_hash     bytea NOT NULL,                 -- no FK: trips are deleted by age
  created_at      timestamptz NOT NULL,           -- server time; the phone sends none
  day             date NOT NULL,                  -- upload date in Europe/London
  client_version  text NOT NULL,
  UNIQUE (device_hash, store_id, day)
);
CREATE TABLE trip_step (
  trip_id      uuid NOT NULL REFERENCES trip(id) ON DELETE CASCADE,
  position     int  NOT NULL,
  category_id  text NOT NULL REFERENCES category(id),
  seconds      int  NOT NULL CHECK (seconds BETWEEN 0 AND 7200),
  PRIMARY KEY (trip_id, position)
);
```

**Learning (Phase 2).** `aisles-admin learn-layouts` runs nightly. It deletes expired devices
and trips over 90 days old, then learns chains, chain formats and stores in that order, each
starting from its parent's current order (`internal/learn`: pairwise votes weighted by age
with a 60-day half-life, at most 3 trips' weight per device, a half-trip vote for the parent
order, Copeland ranking; a refit is assumed when the last 14 days' trips, weighted the same
way, mostly disagree, and then only they count). An order is published (`source 'learned'`)
with at least 15 trips from 5 devices for a store, or 40 trips from 10 devices for a chain or
format, and confidence 0.6 or more; its `version` moves only when the order changes. A
learned row that falls below is withdrawn: the seed is restored, or the row deleted. National
is never learned.

## 8. Store data (OpenStreetMap)

One Overpass query, run weekly:

```
[out:json][timeout:180];
area["ISO3166-1"="GB"][admin_level=2]->.gb;
nwr["shop"~"^(supermarket|convenience|frozen_food)$"]["brand:wikidata"~"^(<18 ids>)$"](area.gb);
out tags center;
```

Checked on 2026-12-13: about 13,500 elements across all 18 brand ids (the first 10 alone
came to 7,900 elements and 5 MB). Of those 7,900, 85% had `addr:postcode` and 79% had a town or
city. OSM names are usually just the brand ("Tesco"), so search covers name, town and postcode. Wikidata id → chain and format:

| Wikidata | Chain | Format |
| :--- | :--- | :--- |
| Q487494 | tesco | superstore |
| Q25172225 | tesco | extra |
| Q98456772 | tesco | express |
| Q152096 | sainsburys | supermarket |
| Q13218434 | sainsburys | local |
| Q297410 | asda | supermarket |
| Q114826023 | asda | express |
| Q105221621 | asda | on_the_move |
| Q922344 | morrisons | supermarket |
| Q99752411 | morrisons | daily |
| Q41171672 | aldi | supermarket |
| Q151954 | lidl | supermarket |
| Q3277439 | co_op | `shop` tag (supermarket / convenience) |
| Q107589681 | co_op | daily |
| Q771734 | waitrose | `little` if brand is "Little Waitrose" or `shop=convenience`, else supermarket |
| Q714491 | m_and_s | `simply_food` if brand contains "Simply Food" or `shop=convenience`, else `foodhall` |
| Q721810 | iceland | frozen |
| Q87263899 | iceland | food_warehouse |

Chain ids are the same as the app's `UkChain` ids. Stores of other brands are skipped.

**ODbL:** every response that contains store data carries
`"attribution": "© OpenStreetMap contributors, ODbL 1.0"`, and so does the README. The store
table is a derived database: if it's ever published or given out, it goes under ODbL. Learned
layouts are kept in separate tables and are not derived from OSM.

**Safety:** an import that returns under 80% of the currently active stores is treated as a
bad response. It is logged and nothing is deactivated.

## 9. API v1

All responses are JSON. Errors look like `{"error": {"code": "invalid_cell", "message": "…"}}`.

| Endpoint | Purpose |
| :--- | :--- |
| `GET /healthz` | Liveness check (exists). |
| `GET /readyz` | Readiness: the database answers. |
| `GET /v1/stores?cell=gcpvj` | Active stores in a 5-character geohash cell and its 8 neighbours, at most 200. The phone sends the cell, never its position, and picks the nearest store itself. |
| `GET /v1/stores/search?q=…` | Up to 20 matches. A UK postcode is turned into a location with postcodes.io and gives the nearest stores; anything else is a trigram search over name, town and postcode. |
| `GET /v1/stores/{id}` | One store. |
| `GET /v1/layouts/{storeId}` | The best layout for the store, after fallback, with an `ETag`. `If-None-Match` gives `304`. |
| `POST /v1/devices` | Phase 2. Registers an anonymous device: a random token, of which only the SHA-256 is stored; it expires after 90 days. 3 per IP, then one every 20 minutes (per server instance). |
| `DELETE /v1/devices/me` | Phase 2. Deletes the device and every trip it uploaded. |
| `POST /v1/trips` | Phase 2. One shop's categories in tick order with seconds since the first tick. One per device, store and London day; 20 per device per day. |
| Tips endpoints | Phase 3. |

**Auth:** Phase 1 endpoints serve public, read-only data, so they have no auth and are
rate-limited per client IP. `POST /v1/trips` and `DELETE /v1/devices/me` need
`Authorization: Bearer <token>` from `POST /v1/devices`. Tokens are not yet backed by Play
Integrity or App Attest (that needs the app-store setup); until then abuse is limited by the
per-IP registration limit, one trip per shop per day, the per-device cap and the 5-device
threshold.

## 10. Environments

| | Staging | Production |
| :--- | :--- | :--- |
| Neon | branch `staging` (child of production) | branch `production` (the default branch) |
| Cloud Run service | `aisles-api-staging` | `aisles-api` |
| Cloud Run job (weekly import) | `aisles-import-staging` | `aisles-import` |
| Secret Manager | `aisles-database-url-staging` | `aisles-database-url-production` |
| GitHub environment | `staging`: deploys on every push to `main` | `production`: deploys the same image once staging succeeds |

- **One secret key, the same name in both GitHub environments:** `DATABASE_URL`, each set to that
  environment's Neon **direct** connection string. Direct rather than pooled because `pgxpool`
  already pools in the app, migrations need session-level features, and at this scale
  (≤ 3 instances × 10 connections) Neon's limits are not a concern.
- **GitHub is where the value is kept; Cloud Run reads it from Secret Manager.** Each deploy
  writes the environment's `DATABASE_URL` into its Secret Manager secret, but only when it has
  changed. The service and job reference that secret, so the value never appears in Cloud Run's
  plain configuration.
- **Migrations run from the GitHub runner** (`go run ./cmd/aisles-admin migrate`) against the
  environment's database, before the new revision is deployed. No migration job is needed.
- Neon copies roles and passwords when a branch is created or reset, so the staging role's
  password is reset afterwards and staging credentials can never open production.

## 11. Security baseline

- `http.Server` timeouts (already set), plus `MaxHeaderBytes`; request bodies capped at 64 KB.
- Strict input checks: geohash alphabet and length exactly 5; search `q` 2–60 characters;
  store ids are lower-case UUIDv5s: `^[0-9a-f]{8}-[0-9a-f]{4}-5[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`.
- Per-IP token bucket (10 requests a second, burst 30), configurable. Client IP comes from
  `X-Forwarded-For`, counting `TRUSTED_PROXY_HOPS` from the right (Cloud Run: confirm the
  value on first deploy from the logs).
- Security headers: `X-Content-Type-Options: nosniff`,
  `Content-Security-Policy: default-src 'none'`, `Referrer-Policy: no-referrer`,
  `Cache-Control` set per route.
- Logs never include query strings for `/v1/stores` (a cell is coarse, but location is still
  personal data) or request bodies.
- All SQL goes through sqlc parameters; no string-built SQL.
- Distroless non-root image (exists); `govulncheck` and `gosec` in CI (exist).
- The database URL lives in GitHub environment secrets and Secret Manager, never in the repo (the repo is public).

## 12. Privacy (UK GDPR)

- No exact location reaches the server; only a ~5 km cell or a typed postcode. The postcode
  is passed to postcodes.io without any client identifier and is not stored or logged.
- Query strings are never logged by the app, and Cloud Run's own request log (which records
  full URLs and caller IPs) is excluded from Cloud Logging for the project. Responses whose
  URL holds a location (`/v1/stores?cell=`, `/v1/stores/search`) are `Cache-Control: private`.
- No accounts and no client identifiers in Phase 1.
- Trips (Phase 2): opt-in in the app; a store id, category ids and seconds, with server time
  only. No item names, no location, no client timestamp. The device id is a random token
  stored only as its SHA-256; it expires after 90 days, so it rotates. Trips are deleted 90
  days after upload, leaving only the published aggregate orders, each from at least 5
  devices. `DELETE /v1/devices/me` deletes a device and its trips at once; trips sent under an
  earlier, expired token can't be tied back to the phone and age out. See `docs/dpia.md`.
- Request bodies and tokens are never logged or sent to Sentry.

## 13. Phases

1. **Store directory + default layouts** (this plan): schema, store import, `/v1/stores*`,
   `/v1/layouts`, security middleware, deploy.
2. **Crowd layouts:** device tokens, `POST /v1/trips`, the nightly `learn-layouts` job,
   confidence and fallback. Server side done (`docs/plans/2026-12-15-phase2-crowd-layouts.md`);
   attestation, deployment and the app side (upload trips, fetch layouts) to come.
3. **Aisle tips.**
4. **Product:** public docs, API keys for other apps.

## 14. Running costs

Phases 1–3 at a few thousand users: about £0 (Neon free tier with 0.5 GB, plus Cloud Run,
Jobs and Scheduler free tiers). Stores take about 13,500 rows, a few MB.

## 15. Open decisions

1. Product name ("Aisles" is a working name).
2. ~~Per-chain default layouts~~: decided, Aldi and Lidl chain orders are seeded (2026-12-15).
3. When the app starts calling the API: after Phase 1 is deployed, as a separate app plan.

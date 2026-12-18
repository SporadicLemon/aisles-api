# Phase 1 — Store Directory and Default Layouts Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** A deployed Go API that finds UK supermarket stores (by coarse area, name, town or postcode) and serves each store's default walking order of section categories.

**Architecture:** `net/http` server grouped by feature (`stores`, `layouts`, `postcodes`, `importer`, `catalog`) over Postgres + PostGIS. SQL lives in files and becomes typed Go through `sqlc`; migrations are embedded goose files. A second binary, `aisles-admin`, runs migrations and the weekly OpenStreetMap import. JSON shapes are pinned by golden files.

**Tech Stack:** Go 1.26, `net/http`, `jackc/pgx/v5`, `sqlc` (as a `go tool`), `pressly/goose/v3`, `mmcloughlin/geohash`, `golang.org/x/time/rate`, `testcontainers-go` with `postgis/postgis:17-3.5`, Neon, Cloud Run.

**Spec:** `docs/design.md`

## Global Constraints

- Module `github.com/SporadicLemon/aisles-api`. Build on the existing scaffold (`cmd/aisles-api/main.go`, `internal/server`, Makefile, CI, golangci config); don't replace it.
- Standard library router only: `http.ServeMux` patterns such as `"GET /v1/stores/{id}"`. No Gin, chi or Echo.
- No ORM and no string-built SQL: every query is in `internal/platform/db/queries/*.sql` and goes through sqlc.
- No database mocks. Database tests use `dbtest.New(t)` (real PostGIS). Interfaces only for external services (postcodes.io, Overpass) and the clock, each declared in the package that uses it.
- Category ids, in order: `produce, bakery, meat_fish, deli, chilled_dairy, ready_meals, free_from, cupboard, world_foods, breakfast, snacks, drinks, alcohol, frozen, household, health_beauty, baby, pet`. Chain ids: `tesco, sainsburys, asda, morrisons, aldi, lidl, co_op, waitrose, m_and_s, iceland`. These must match Sortie's `ShopCategory` and `UkChain`.
- Every response containing stores has `"attribution": "© OpenStreetMap contributors, ODbL 1.0"`.
- Errors: `{"error":{"code":"<snake_case>","message":"<UK English sentence>"}}`.
- Never log `/v1/stores` query strings, request bodies or postcodes.
- No secrets in the repo (it is public). `DATABASE_URL` comes from the environment or Secret Manager.
- `make check` (tidy, lint, test, vuln) passes at the end of every task. UK spelling in comments and messages (`misspell` uses the UK locale).
- Branch `feat/phase1-store-directory`. Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`.
- Branch from `main` at or after `c156a02` (the committed project tooling).

## Review Focus

- **Cells at the edges of the UK and the antimeridian:** a valid geohash over the sea or abroad returns `200` with an empty list, not an error (Task 4).
- **Overpass returns a partial or empty result** (timeouts happen): nothing is deactivated when the active count would fall below 80% (Task 7).
- **The same store appears as both a node and a way, or a store moves:** upsert by `osm_ref`; a moved store keeps its id; a store missing from an import is marked inactive and not deleted (Task 7).
- **Spoofed `X-Forwarded-For`:** a client can't pick its own rate-limit bucket by prepending addresses (Task 3).
- **Postcode lookups that fail** (postcodes.io down, or an unknown postcode): `503 lookup_unavailable` or `404 postcode_not_found` within 3 s, never a hang (Task 5).

---

### Task 1: Catalog (categories, chains, brands)

**Files:**
- Create: `internal/catalog/catalog.go`
- Test: `internal/catalog/catalog_test.go`

**Interfaces (Produces):**

```go
package catalog

type Category struct{ ID, Name string; DefaultRank int }
type Chain struct{ ID, Name string }

var Categories []Category // 18, in DefaultRank order 0..17
var Chains []Chain        // 10, in the order listed in Global Constraints

func ChainName(id string) (string, bool)
// WikidataIDs returns the 18 brand ids from design §8, sorted.
func WikidataIDs() []string
// ClassifyBrand maps OSM tags to a chain and format per design §8; ok=false for unknown brands.
func ClassifyBrand(wikidata, brand, shop string) (chainID, format string, ok bool)
```

Category names (UK English): Fruit & veg, Bakery, Meat & fish, Deli, Milk, cheese & yoghurt, Ready meals, Free from, Food cupboard, World foods, Breakfast, Snacks & sweets, Soft drinks, Beer, wine & spirits, Frozen, Household, Health & beauty, Baby, Pet. Chain names: Tesco, Sainsbury's, Asda, Morrisons, Aldi, Lidl, Co-op, Waitrose, M&S, Iceland.

- [ ] **Step 1: Write the failing tests:**
  - `TestCategoriesAreTheSharedList`: ids equal the Global Constraints list exactly, `DefaultRank == index`.
  - `TestChainsAreTheSharedList`: ids equal the list; `ChainName("m_and_s") == "M&S"`; `ChainName("walmart")` returns `ok == false`.
  - `TestClassifyBrand`: a table test with one row per line of the design §8 table, plus these rows:
    - `("Q3277439","Co-op Food","convenience") → co_op/convenience`;
    - `("Q771734","Little Waitrose","supermarket") → waitrose/little`;
    - `("Q714491","M&S Simply Food","supermarket") → m_and_s/simply_food`;
    - `("Q714491","Marks & Spencer","supermarket") → m_and_s/foodhall`;
    - `("Q999","Spar","convenience") → ok=false`.
  - `TestWikidataIDs`: 18 ids, sorted, no duplicates, all start with `Q`.
- [ ] **Step 2: Run** `go test ./internal/catalog/`. Expected: FAIL (undefined: `Categories`).
- [ ] **Step 3: Implement** with a private table of `{wikidata, chain, format}`; an empty format means "work it out from the rule in §8".
- [ ] **Step 4: Run** `go test ./internal/catalog/`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(catalog): shared categories, UK chains and OSM brand mapping`.

---

### Task 2: Config, database, migrations and test database

**Files:**
- Create: `internal/platform/config/config.go` (+ `config_test.go`)
- Create: `internal/platform/db/db.go`, `internal/platform/db/migrations/00001_init.sql`, `internal/platform/db/migrations/00002_seed_catalog.sql`
- Create: `internal/platform/dbtest/dbtest.go`, `internal/platform/db/db_test.go`
- Create: `sqlc.yaml`, `compose.yaml`, `.env.example`
- Modify: `go.mod` (add `tool github.com/sqlc-dev/sqlc/cmd/sqlc`), `Makefile` (`generate`, `db-up`, `db-down`, `migrate`)

**Interfaces (Produces):**

```go
package config
type Config struct {
    Port             string        // PORT, default "8080"
    DatabaseURL      string        // DATABASE_URL, required by the api and admin
    TrustedProxyHops int           // TRUSTED_PROXY_HOPS, default 1, range 0..5
    RateLimitRPS     float64       // RATE_LIMIT_RPS, default 10
    RateLimitBurst   int           // RATE_LIMIT_BURST, default 30
    PostcodesBaseURL string        // POSTCODES_BASE_URL, default "https://api.postcodes.io"
    OverpassURL      string        // OVERPASS_URL, default "https://overpass-api.de/api/interpreter"
    LogLevel         slog.Level    // LOG_LEVEL, default info
}
func Load(getenv func(string) string) (Config, error) // error names the bad variable

package db
func Open(ctx context.Context, url string) (*pgxpool.Pool, error) // pings before returning
func Migrate(ctx context.Context, url string) error               // goose up from embedded FS, using pgx's stdlib driver

package dbtest
// New returns a pool on a fresh, fully migrated database. One postgis/postgis:17-3.5-alpine
// container is started per test binary; a migrated template database is cloned per call
// (CREATE DATABASE … TEMPLATE). Skips when testing.Short().
func New(t testing.TB) *pgxpool.Pool
```

`00001_init.sql` is the schema from design §7 (with `locality` and `search_text`), under goose `-- +goose Up` / `Down`. `00002_seed_catalog.sql` inserts the 18 categories, the 10 chains, and `layout('national','gb', <18 ids in rank order>, NULL, 0, 1)`.

`sqlc.yaml`: engine `postgresql`; schema `internal/platform/db/migrations`; queries `internal/platform/db/queries`; Go package `dbgen`, out `internal/platform/db/dbgen`; `sql_package: pgx/v5`; `emit_json_tags: false`. `compose.yaml` runs `postgis/postgis:17-3.5-alpine` on port 5433, user/password `aisles`/`aisles` (local only, marked as such in `.env.example`).

- [ ] **Step 1: Write the failing tests:**
  - `config_test.go`, `TestLoadDefaultsAndValidation`:
    - all defaults apply when only `DATABASE_URL` is set;
    - missing `DATABASE_URL` gives an error mentioning `DATABASE_URL`;
    - `TRUSTED_PROXY_HOPS=9` gives an error;
    - `RATE_LIMIT_RPS=abc` gives an error.
  - `db_test.go`, `TestMigrationsSeedTheCatalog` (uses `dbtest.New`):
    - `SELECT id FROM category ORDER BY default_rank` equals the `catalog.Categories` ids;
    - the chain ids equal `catalog.Chains`;
    - the national layout's `ordering` equals the category ids;
    - the extensions `postgis` and `pg_trgm` exist.
  - `db_test.go`, `TestMigrateIsIdempotent`: running `Migrate` twice on the same database succeeds.
- [ ] **Step 2: Run** `go test ./internal/platform/...`. Expected: FAIL (undefined: `Load`, `dbtest.New`).
- [ ] **Step 3: Implement.** Run `go get -tool github.com/sqlc-dev/sqlc/cmd/sqlc` and add the Makefile targets. `generate` runs `go tool sqlc generate`. `migrate` runs `go run ./cmd/aisles-admin migrate`; that binary arrives in Task 7, so until then the target prints a notice.
- [ ] **Step 4: Run** `go test ./internal/platform/...` with Docker running. Expected: PASS.
- [ ] **Step 5: Commit** `feat(db): config, Postgres/PostGIS schema, catalog seed and test database`.

---

### Task 3: HTTP foundations (errors, middleware, client IP, rate limit)

**Files:**
- Create: `internal/platform/httpjson/httpjson.go` (the JSON helpers, moved out of `router.go`)
- Modify: `internal/server/router.go` (use `httpjson`)

> **Ruling (during Task 3):** the helpers live in `httpjson`, not `server`. `server` imports the middleware and the feature packages in Task 8, and both of those write errors, so helpers in `server` would make an import cycle.
- Create: `internal/platform/middleware/{chain,requestid,logging,recover,headers,bodylimit,clientip,ratelimit}.go` and tests

**Interfaces (Produces):**

```go
package httpjson
func Write(w http.ResponseWriter, status int, v any)
func Error(w http.ResponseWriter, status int, code, message string)

package middleware
type Middleware func(http.Handler) http.Handler
func Chain(h http.Handler, mws ...Middleware) http.Handler  // first listed = outermost
func RequestID() Middleware                                // honours a valid inbound X-Request-Id (≤64 [A-Za-z0-9-]), else a random one; echoes it
func Logging(l *slog.Logger) Middleware                    // method, path, status, duration, request id; query string only when path doesn't start with /v1/stores
func Recover(l *slog.Logger) Middleware                    // 500 internal_error, logs the stack
func SecurityHeaders() Middleware                          // nosniff, CSP default-src 'none', Referrer-Policy no-referrer
func LimitBody(max int64) Middleware                       // http.MaxBytesReader
func ClientIP(r *http.Request, trustedHops int) string     // see below
type IPLimiter struct{ /* … */ }
func NewIPLimiter(rps float64, burst int, now func() time.Time) *IPLimiter
func (l *IPLimiter) Allow(ip string) bool                  // evicts buckets idle > 10 min
func RateLimit(l *IPLimiter, trustedHops int) Middleware   // 429 rate_limited with Retry-After: 1
```

`ClientIP`: split `X-Forwarded-For` on commas and trim. With `trustedHops = n`, take the entry n from the right (n=1 is the last entry). If the header has fewer entries, or `n == 0`, use `RemoteAddr`'s host. Parse with `net/netip`. An unparseable value falls back to `RemoteAddr`.

- [ ] **Step 1: Write the failing tests:**
  - `TestClientIPCountsFromTheRight`, a table:
    - `"1.1.1.1, 2.2.2.2"` with hops 1 → `2.2.2.2`;
    - the same with hops 2 → `1.1.1.1`;
    - spoofed `"6.6.6.6, 1.1.1.1, 2.2.2.2"` with hops 1 → `2.2.2.2`;
    - no header → the `RemoteAddr` host;
    - garbage `"nope"` → `RemoteAddr`;
    - hops 0 → `RemoteAddr`.
  - `TestIPLimiterAllowsBurstThenRefuses`: rps 1, burst 2, fake clock. Allowed, allowed, refused; after advancing 1 s, allowed. Another IP is unaffected.
  - `TestRateLimitResponds429`: status 429, `Retry-After: 1`, error body code `rate_limited`.
  - `TestLoggingOmitsStoreQueries`: log a request to `/v1/stores?cell=gcpvj` into a buffer → the output has no `gcpvj`.
  - `TestRecoverTurnsPanicsInto500`, `TestSecurityHeadersSet`, `TestLimitBodyRejectsLargeBodies` (65 KB with max 64 KB → reading the body errors).
  - `TestRequestIDEchoesValidAndReplacesInvalid`.
  - `httpjson_test.go`, `TestErrorShape`: the body is exactly `{"error":{"code":"x","message":"Y."}}\n`.
- [ ] **Step 2: Run** `go test ./internal/server/ ./internal/platform/middleware/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS. The existing `TestHealthz` still passes.
- [ ] **Step 5: Commit** `feat(server): error format and security middleware`.

---

### Task 4: Stores — by area and by id

**Files:**
- Create: `internal/platform/db/queries/stores.sql`, regenerate `internal/platform/db/dbgen/`
- Create: `internal/stores/{store.go,service.go,handler.go}`, `internal/stores/testdata/*.golden.json`
- Test: `internal/stores/service_test.go`, `internal/stores/handler_test.go`, `internal/stores/fixtures_test.go` (an `insertStore` helper)

**Interfaces:**
- Consumes: `dbtest.New`, `httpjson.Write/Error`, `catalog.ChainName`.
- Produces:

```go
package stores
const Attribution = "© OpenStreetMap contributors, ODbL 1.0"
var (ErrInvalidCell, ErrInvalidID, ErrInvalidQuery, ErrNotFound = errors.New(…)…)
type Store struct {
    ID, ChainID, ChainName, Format, Name string
    Locality, Postcode *string
    Lat, Lng float64
}
type Service struct{ /* queries, postcodes */ }
func NewService(pool *pgxpool.Pool, pc PostcodeLookup) *Service   // pc may be nil until Task 5
func (s *Service) InCell(ctx context.Context, cell string) ([]Store, error)
func (s *Service) Get(ctx context.Context, id string) (Store, error)
func Register(mux *http.ServeMux, s *Service, l *slog.Logger)   // GET /v1/stores, GET /v1/stores/{id}; logs unexpected errors
// Ruling (Task 4 review): Register takes a logger, so 500s record their cause.
// PostcodeLookup is declared here (consumer side); implemented in Task 5.
type PostcodeLookup interface {
    Lookup(ctx context.Context, postcode string) (lat, lng float64, err error)
}
```

SQL (`stores.sql`):
- `StoresInBox`: active stores joined to `chain`, with `location && ST_MakeEnvelope(@min_lng::float8, @min_lat::float8, @max_lng::float8, @max_lat::float8, 4326)::geography`, ordered by `location <-> ST_SetSRID(ST_MakePoint(@lng::float8, @lat::float8), 4326)::geography`, then `id`, `LIMIT 200`. Selects `ST_Y(location::geometry)` as lat and `ST_X(location::geometry)` as lng.
- `StoreByID`.

`InCell`:
- Validate the cell: exactly 5 characters, all from `0123456789bcdefghjkmnpqrstuvwxyz`.
- The box is the union of `geohash.BoundingBox` for the cell and its 8 `geohash.Neighbors`; the centre is the cell's centre.
- Neighbours that wrap past ±180° longitude stay inside the box. A GB-only service can clamp the box to ±180; there's a test for it.

JSON (field order fixed by struct order):

```json
{"stores":[{"id":"st_…","chain":"aldi","chain_name":"Aldi","format":"supermarket","name":"Aldi","locality":"Cambridge","postcode":"CB1 2AB","lat":52.2,"lng":0.13}],"attribution":"© OpenStreetMap contributors, ODbL 1.0"}
```

`GET /v1/stores/{id}` → `{"store":{…},"attribution":"…"}`.

Status codes:

| Case | Status | Code |
| :--- | :--- | :--- |
| Bad cell | 400 | `invalid_cell` |
| Bad id (`^st_[a-z2-7]{12}$`) | 400 | `invalid_id` |
| Unknown store | 404 | `store_not_found` |

`Cache-Control: public, max-age=3600` on success.

- [ ] **Step 1: Write the failing tests** (`dbtest.New`; `insertStore(t, pool, Store{…})` builds the location with `ST_MakePoint`):
  - `TestInCellReturnsNearestFirstAndOnlyActive`: three stores in and around cell `u120f` (Cambridge), one inactive, one 100 km away. Result: the two nearby active stores, nearest to the cell centre first.
  - `TestInCellIncludesNeighbourCells`: a store just over the cell's east edge is included.
  - `TestInCellOverTheSeaIsEmpty`: cell `g9jrf` (Atlantic, west of Ireland) → an empty slice and no error.
  - `TestInCellRejectsBadCells`: `""`, `"gcpv"`, `"gcpvjj"`, `"gcpva"` (the letter `a` isn't in the alphabet), `"GCPVJ"` → `ErrInvalidCell`.
  - `TestInCellCapsAt200`: 205 stores in one cell → 200.
  - `TestGetUnknownIsNotFound`.
  - `handler_test.go`:
    - `TestStoresInCellJSON` compares the response body byte for byte with `testdata/stores_in_cell.golden.json` (pass `-update` to rewrite);
    - `TestStoreByIDJSON` compares with `store_by_id.golden.json`;
    - `TestStoresErrors` covers the 400 and 404 cases and their codes.
- [ ] **Step 2: Run** `go test ./internal/stores/`. Expected: FAIL.
- [ ] **Step 3: Implement.** Run `make generate` after writing the SQL.
- [ ] **Step 4: Run** `go test ./internal/stores/`. Expected: PASS. `go tool sqlc diff` is clean.
- [ ] **Step 5: Commit** `feat(stores): stores by geohash cell and by id`.

---

### Task 5: Postcodes and search

**Files:**
- Create: `internal/postcodes/client.go` (+ `client_test.go`)
- Modify: `internal/platform/db/queries/stores.sql` (`StoresNear`, `StoresSearch`), `internal/stores/service.go`, `internal/stores/handler.go`
- Test: `internal/stores/search_test.go`, `internal/stores/testdata/search.golden.json`

**Interfaces:**
- Consumes: `stores.PostcodeLookup` (Task 4).
- Produces:

```go
package postcodes
var (ErrNotFound, ErrUnavailable = errors.New(…)…)
type Client struct{ /* base URL, *http.Client with 3 s timeout */ }
func New(baseURL string, hc *http.Client) *Client       // hc nil → its own client with a 3 s timeout
func (c *Client) Lookup(ctx context.Context, postcode string) (lat, lng float64, err error)
func Normalise(s string) (string, bool)                  // "cb12ab" → "CB1 2AB"; ok=false if not a UK postcode shape

package stores
func (s *Service) Search(ctx context.Context, q string) ([]Store, error)
// GET /v1/stores/search?q=  → same JSON shape as InCell
```

- `Lookup` calls `GET {base}/postcodes/{url.PathEscape(postcode)}`:
  - 200 → `result.latitude` and `result.longitude`;
  - 404 → `ErrNotFound`;
  - anything else, a timeout or a transport error → `ErrUnavailable`.

  It sends no other data.
- `Normalise` uses the UK postcode shape `^[A-Z]{1,2}[0-9][A-Z0-9]? ?[0-9][A-Z]{2}$` after upper-casing and trimming.
- `Search`:
  - Trim `q`; it must be 2–60 runes, or `ErrInvalidQuery`.
  - If `Normalise` says it's a postcode, look it up and run `StoresNear` (active, within 10 km, nearest first, `LIMIT 20`).
  - Otherwise run `StoresSearch`: `WHERE active AND lower(@q) <% search_text` (**Ruling, Task 5:** the word-similarity operator, not `%`; `%` compares whole strings at 0.3, so "aldi" never matched "aldi cambridge cb1 2ab") ordered by `word_similarity(lower(@q), search_text) DESC, id`, `LIMIT 20`, with `SET pg_trgm.word_similarity_threshold` left at the default.
  - A partial postcode ("CB1") falls through to the text search.

Search status codes:

| Case | Status | Code |
| :--- | :--- | :--- |
| Bad `q` | 400 | `invalid_query` |
| Unknown postcode | 404 | `postcode_not_found` |
| postcodes.io unavailable | 503 | `lookup_unavailable` |

- [ ] **Step 1: Write the failing tests:**
  - `client_test.go`, against an `httptest.Server`:
    - `TestLookupFound`;
    - `TestLookupNotFound`;
    - `TestLookupServerErrorIsUnavailable`;
    - `TestLookupTimesOut`: the server sleeps 4 s, and the call returns `ErrUnavailable` in under 3.5 s;
    - `TestNormalise`: `"cb12ab"→"CB1 2AB"`, `" SW1A 1AA "→"SW1A 1AA"`, `"tesco"→false`, `"CB1"→false`.
  - `search_test.go`, using a fake `PostcodeLookup` (a struct in the test file):
    - `TestSearchByPostcodeReturnsNearest`;
    - `TestSearchByTownFindsBrandAndTown`: `"aldi cambridge"` ranks Aldi Cambridge above Aldi Bedford and Lidl Cambridge;
    - `TestSearchRejectsShortAndLongQueries`;
    - `TestSearchPostcodeErrorsMapToStatus` covers the 404 and 503 cases;
    - `TestSearchJSON` (golden file).
- [ ] **Step 2: Run** `go test ./internal/postcodes/ ./internal/stores/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(stores): search by postcode, name and town`.

---

### Task 6: Layouts

**Files:**
- Create: `internal/platform/db/queries/layouts.sql`, `internal/layouts/{service.go,handler.go}`, `internal/layouts/testdata/layout.golden.json`
- Test: `internal/layouts/service_test.go`, `internal/layouts/handler_test.go`

**Interfaces:**
- Consumes: `dbtest.New`, `httpjson.Error`, `stores.ErrNotFound` (via a small consumer-side `storeGetter` interface: `Get(ctx, id) (stores.Store, error)`).
- Produces:

```go
package layouts
type Layout struct {
    StoreID, Scope, ScopeID string
    Ordering []string
    Confidence *float32
    SampleSize, Version int
}
func NewService(pool *pgxpool.Pool, stores storeGetter) *Service
func (s *Service) ForStore(ctx context.Context, storeID string) (Layout, error)
func (l Layout) ETag() string           // `"` + scope + ":" + scopeID + ":" + version + ":" + 12 hex of a content hash + `"` — strong, quoted
// Ruling (Task 6 review): the content hash means a recompute that forgets to bump version still changes the ETag.
func Register(mux *http.ServeMux, s *Service, l *slog.Logger)  // GET /v1/layouts/{storeId}; logger as in Task 4
```

- `ForStore`: look the store up (unknown → `stores.ErrNotFound`), then return the first layout row found in this order:
  1. `('store', id)`;
  2. `('chain_format', chain + "/" + format)`;
  3. `('chain', chain)`;
  4. `('national', 'gb')`.

  One query: `WHERE (scope, scope_id) IN (…)`, ordered by a `CASE` over the scope.
- JSON: `{"store_id":"st_…","scope":"national","scope_id":"gb","ordering":[…18…],"confidence":null,"sample_size":0,"version":1}`.
- Headers: `ETag` and `Cache-Control: public, max-age=86400`. A matching `If-None-Match` gives `304` with no body.

- [ ] **Step 1: Write the failing tests:**
  - `TestFallsBackToNational`: a fresh database and one store → scope `national`, ordering equals the category ids.
  - `TestMostSpecificLayoutWins`: insert `chain` and `chain_format` rows → `chain_format` wins; then add a `store` row → `store` wins.
  - `TestUnknownStoreIs404`.
  - `TestLayoutJSON` (golden file).
  - `TestETagAnd304`: the first response has an ETag; repeating with `If-None-Match` gives 304 and an empty body; a different ETag gives 200.
- [ ] **Step 2: Run** `go test ./internal/layouts/`. Expected: FAIL.
- [ ] **Step 3: Implement.**
- [ ] **Step 4: Run** the same command. Expected: PASS.
- [ ] **Step 5: Commit** `feat(layouts): default walking order per store with ETag caching`.

---

### Task 7: Store importer and admin command

**Files:**
- Create: `internal/importer/{overpass.go,parse.go,importer.go}`, `internal/importer/testdata/overpass_sample.json` (about 10 elements cut from a real response, covering a node, a way, a relation, Co-op convenience, Little Waitrose, M&S Simply Food, a missing postcode and an unknown brand)
- Create: `internal/platform/db/queries/import.sql`
- Create: `cmd/aisles-admin/main.go`
- Test: `internal/importer/parse_test.go`, `internal/importer/importer_test.go`
- Modify: `Dockerfile` (build both binaries into the image), `Makefile` (`import` target)

**Interfaces:**
- Consumes: `catalog.WikidataIDs`, `catalog.ClassifyBrand`, `catalog.ChainName`, `postcodes.Normalise` (Task 5), `db.Open`, `db.Migrate`, `config.Load`.
- Produces:

```go
package importer
type Element struct{ Ref string; Lat, Lng float64; Tags map[string]string }  // Ref "node/1"
type Candidate struct{ Ref, ChainID, Format, Name string; Locality, Postcode *string; Lat, Lng float64 }
type Result struct{ Fetched, Kept, Upserted, Deactivated int; Skipped bool }
func Query(wikidataIDs []string) string                     // the Overpass QL from design §8
func Parse(r io.Reader) ([]Element, error)                  // nodes use lat/lon, ways and relations use center
func Classify(els []Element) []Candidate                    // drops unknown brands and elements with no coordinates
func StoreID(ref string) string                             // "st_" + lowercase base32 (no padding) of sha256(ref), first 12 chars
type fetcher interface{ Fetch(ctx context.Context, query string) (io.ReadCloser, error) }
func NewOverpass(url string, hc *http.Client) *Overpass     // POST data=<query>, 180 s timeout, User-Agent "aisles-api (+https://github.com/SporadicLemon/aisles-api)"
func Run(ctx context.Context, pool *pgxpool.Pool, f fetcher, now func() time.Time) (Result, error)
```

- `Classify`:
  - **Ruling (Task 7):** classify on `brand + " " + name`, not `brand` alone; real data has `brand=Marks & Spencer, shop=supermarket, name=M&S Simply Food`.
  - **Ruling (Task 7):** `Parse` rejects a response whose `remark` reports an error (Overpass answers 200 with partial results on timeout).
  - name = `name`, falling back to `brand`, then the chain name;
  - locality = the first of `addr:city`, `addr:town`, `addr:suburb`, `addr:place`;
  - postcode = `postcodes.Normalise(addr:postcode)` when valid, otherwise nil.
- `Run`, in one transaction:
  1. Upsert every candidate by `osm_ref` (insert, or update chain, format, name, locality, postcode, location, `active = true`, `seen_at = now`, `updated_at`).
  2. Then, only if `kept >= 0.8 × (active count before the import)`, set `active = false` where `seen_at < now`.
  3. Otherwise set `Skipped = true`, deactivate nothing and log a warning.

  An empty table always passes the check (the first import).

`aisles-admin` subcommands:
- `migrate`: `db.Migrate`.
- `import-stores`: `Run`, then logs the Result as JSON.

Exit code 1 on error; usage text when the subcommand is unknown. Both read `config.Load`.

- [ ] **Step 1: Write the failing tests:**
  - `TestQueryHasAllBrands`: the query contains every `WikidataIDs` value and `out tags center`.
  - `TestParseNodesWaysRelations`: the sample → refs `node/…`, `way/…`, `relation/…`, with coordinates from `lat`/`lon` or `center`.
  - `TestClassifySample`: an expected `[]Candidate` for the sample. The unknown brand is dropped; postcode `"cb1 2ab"` becomes `"CB1 2AB"`; a bad postcode becomes nil.
  - `TestStoreIDIsStableAndValid`: the same ref gives the same id, matching `^st_[a-z2-7]{12}$`.
  - `TestRunUpsertsAndDeactivatesMissing` (`dbtest.New`, fake fetcher, fake clock):
    1. Import A, B, C, D, E → 5 active.
    2. Import A, B (2 of 5 = 40%) → `Skipped`, still 5 active.
    3. Import A, B, C, D (4 of 5 = 80%) → E is inactive and still in the table.
    4. Import A, B, C, D, E → E is active again.
  - `TestRunMovesStoreKeepingID`: same ref, new coordinates → same id, new location.
  - `TestRunFetchErrorChangesNothing`.
- [ ] **Step 2: Run** `go test ./internal/importer/`. Expected: FAIL.
- [ ] **Step 3: Implement**, then the admin command. In the Dockerfile, build `./cmd/aisles-admin` to `/aisles-admin` next to `/aisles-api`. The `ENTRYPOINT` stays the API; the Cloud Run job overrides the command.
- [ ] **Step 4: Run** `go test ./internal/importer/`. Expected: PASS. Then, with `make db-up` running:
  - `make migrate && make import`;
  - expect `Fetched` of about 13,500 and `Kept` of about 13,400;
  - `psql` → `SELECT chain_id, count(*) FROM store GROUP BY 1` gives every chain a count in the hundreds or more.
- [ ] **Step 5: Commit** `feat(importer): weekly OpenStreetMap store import and admin command`.

---

### Task 8: Wiring, readiness, docs and CI

**Files:**
- Modify: `cmd/aisles-api/main.go`, `internal/server/router.go`, `README.md`, `.github/workflows/ci.yml`, `Makefile`
- Test: `internal/server/router_test.go`, `cmd/aisles-api/main_test.go`

**Interfaces:**
- Consumes: everything above.
- Produces:

```go
package server
type Deps struct {
    Version string
    Logger  *slog.Logger
    Pool    *pgxpool.Pool // nil → /readyz reports 503
    Stores  *stores.Service
    Layouts *layouts.Service
    Limiter *middleware.IPLimiter
    TrustedProxyHops int
}
func NewRouter(d Deps) http.Handler
```

- `NewRouter` wraps the mux in this order: `RequestID`, `Logging`, `Recover`, `SecurityHeaders`, `LimitBody(64<<10)`, `RateLimit`. `/healthz` and `/readyz` are exempt from rate limiting.
- **Ruling (Task 8 review):** `/readyz` is rate limited too; only `/healthz` is exempt, because `/readyz` pings the database and an unlimited loop could keep Neon awake and starve the pool.
- `/readyz` pings the pool with a 2 s timeout: 200 `{"status":"ok"}` or 503 `{"error":{"code":"not_ready",…}}`.
- Unknown routes return the JSON 404 `not_found`; the wrong method returns the JSON 405 `method_not_allowed`. Wrap the mux to rewrite the standard library's plain-text responses.
- `main.go`:
  - `config.Load(os.Getenv)`;
  - `db.Open`;
  - build the services with `postcodes.New(cfg.PostcodesBaseURL, nil)`;
  - add `MaxHeaderBytes: 16 << 10` to the existing `http.Server`;
  - JSON log level from the config.

  It does **not** run migrations; that's the admin job.

- [ ] **Step 1: Write the failing tests:**
  - `TestHealthz` (update it to use `Deps`).
  - `TestReadyzWithoutPoolIs503`.
  - `TestReadyzWithDBIs200` (`dbtest.New`).
  - `TestUnknownRouteIsJSON404`.
  - `TestWrongMethodIsJSON405`.
  - `TestEndToEnd` (`dbtest.New`): insert a store, then via `httptest.NewServer(NewRouter(…))` the cell, id, search (fake postcodes) and layout calls all return 200 with the expected `chain`.
  - `TestRateLimitAppliesToV1NotHealth`.
- [ ] **Step 2: Run** `go test ./...`. Expected: FAIL.
- [ ] **Step 3: Implement.**
  - README: environment variables, `make db-up/migrate/import/run`, the endpoint list, and an **OpenStreetMap attribution and ODbL section**.
  - CI `test` job: Docker is already on `ubuntu-latest`, so testcontainers works. Add the step `go tool sqlc diff` (fails if the generated code is stale).
  - `Makefile check` also runs `go tool sqlc diff`.
- [ ] **Step 4: Run** `make check`. Expected: PASS. Then `make db-up migrate import run` and:

```bash
curl -s 'localhost:8080/v1/stores?cell=u120f' | head -c 400
```

The response lists Cambridge stores with the attribution.
- [ ] **Step 5: Commit** `feat(server): wire stores and layouts, readiness, JSON 404/405`.

---

### Task 8a: Sentry error monitoring, tracing and import cron

> **Ruling (during Task 8a):** the cron monitor is `store-import-<environment>`, not `store-import`, because staging (03:00) and production (04:00) run on different schedules and one monitor holds one schedule. Its crontab comes from `IMPORT_SCHEDULE`, set by `deploy-environment.yml`; unset, no check-ins are sent. The SDK binds a DSN-less client by default, so "Sentry is on" means a client **with a DSN**. `/healthz` and `/readyz` transactions are dropped.

Added at your request after Task 8, so it ships with the first deploy (Task 9). The Sentry project already exists: org `the-cheapest-pint`, project `aisles-api` (platform `go-http`, team `backend`). Its DSN is **not** committed, because the repo is public. Read it with `sentry dsn list the-cheapest-pint/aisles-api` (the Sentry CLI is installed and logged in on this machine).

**Files:**
- Create: `internal/platform/observability/sentry.go`, `internal/platform/observability/sentry_test.go`
- Modify: `internal/platform/config/config.go` (+ its test), `cmd/aisles-api/main.go`, `cmd/aisles-admin/main.go`, `internal/server/router.go`, `internal/stores/handler.go`, `internal/layouts/handler.go`, `.github/workflows/deploy-environment.yml`, `README.md`

**Dependencies:** `go get github.com/getsentry/sentry-go@v0.50.1 github.com/getsentry/sentry-go/http@v0.50.1 github.com/getsentry/sentry-go/slog@v0.50.1` (latest on 2026-12-13; check `proxy.golang.org` for newer).

**Config** (`config.Load`):

| Variable | Default | Notes |
| :--- | :--- | :--- |
| `SENTRY_DSN` | empty | Empty disables Sentry entirely (tests, CI, local by default). |
| `SENTRY_ENVIRONMENT` | `development` | `staging` / `production` on Cloud Run. |
| `SENTRY_TRACES_SAMPLE_RATE` | `1.0` when the environment is `development`, otherwise `0.1` | Must be 0–1; error names the variable, like the others. |

**Interfaces:**

```go
package observability
// Init starts the SDK when cfg.SentryDSN is set. Release is "aisles-api@<version>".
// The returned func flushes (2 s); call it on shutdown. With no DSN it is a no-op.
func Init(cfg config.Config, version string) (flush func(), err error)
// Middleware is sentryhttp.New(Options{Repanic: true}).Handle. Identity when Sentry is off.
func Middleware() middleware.Middleware
// CaptureError reports err on the request's hub (falling back to the current hub).
func CaptureError(ctx context.Context, err error)
// LogHandler returns a slog.Handler that sends Warn and Error records to Sentry Logs,
// or nil when Sentry is off. main.go joins it to the JSON handler with slog.NewMultiHandler.
func LogHandler(ctx context.Context) slog.Handler
```

- `sentry.ClientOptions`:
  - `SendDefaultPII: false`;
  - `EnableTracing: true` and `TracesSampleRate` from the config;
  - `AttachStacktrace: true`;
  - `EnableLogs: true`.
- **Privacy (Global Constraints):** `BeforeSend` **and** `BeforeSendTransaction` both run one scrub:
  - remove `Request.QueryString`, `Request.Data` and `Request.Cookies`;
  - remove every header except `User-Agent` and `X-Request-Id`;
  - for `/v1/stores` paths, also strip the query from `Request.URL`.
  
  `BeforeSend` also drops events whose exception is `http.ErrAbortHandler`.
- **Middleware order** in `NewRouter`: `RequestID`, `Logging`, `Recover`, **`observability.Middleware()`**, `SecurityHeaders`, `LimitBody`, `RateLimit`. The Sentry handler sits inside `Recover`: it records the panic and re-panics, then `Recover` writes the JSON 500. Set the scope tag `request_id` from `RequestIDFrom`.
- **500s:** in `stores` and `layouts`, next to the existing `ErrorContext` call, call `observability.CaptureError(r.Context(), err)`. A log line alone is not an issue in Sentry.
- **Import cron (`aisles-admin import-stores`):**
  - Init with the same config.
  - Wrap `Run` in a Sentry Crons check-in with slug `store-import` (`in_progress`, then `ok` or `error`), schedule `0 3 * * 0` Europe/London, `CheckInMargin` 60 min, `MaxRuntime` 30 min.
  - Report `Run` errors with `CaptureError`.
  - Flush before exit.
- **Deploy:**
  - Add the GitHub **variable** `SENTRY_DSN` to both environments. It is the same DSN for both, and the Sentry `environment` separates them.
  - Extend `--set-env-vars` in `deploy-environment.yml` with `SENTRY_DSN=${{ vars.SENTRY_DSN }},SENTRY_ENVIRONMENT=${{ inputs.environment }}`, for both the service and the import job.
  - Add `SENTRY_DSN` to the "Check the environment is configured" step.

- [x] **Step 1: Write the failing tests:**
  - `TestLoadSentryDefaults` / `TestLoadSentryRejectsBadRate`.
  - `TestScrubRemovesQueryHeadersAndBody`: an event for `/v1/stores?postcode=CB1+2AB` keeps no postcode anywhere.
  - `TestInitWithoutDSNIsNoop`.
  - `TestPanicIsCapturedAndStillJSON500`: use `sentry.Init` with a fake `Transport`, a panicking route and the real chain → one event, and the client still gets the JSON 500.
  - `TestHandlerErrorIsCaptured`: a 500 from `stores` → one event.
- [x] **Step 2: Run** `go test ./...`. Expected: FAIL.
- [x] **Step 3: Implement.**
- [x] **Step 4: Verify against real Sentry.**
  1. Run `make check`. Expected: PASS.
  2. Run the API with `SENTRY_DSN=$(sentry dsn list the-cheapest-pint/aisles-api --json | jq -r '.data[0].dsn')`.
  3. Add a **temporary** route `GET /sentry-test-error` that returns `errors.New("Sentry test error <unix time>")` through `CaptureError` and a 500. Call it, then call `/healthz` so a trace is sent.
  4. Check it arrived:

  ```bash
  sentry issue list the-cheapest-pint/aisles-api --query "Sentry test error" --period 1h
  ```

  ```bash
  sentry issue view <SHORT-ID> --json --fields shortId,title,permalink
  ```

  Show the user the title, message and link. Confirm the stack trace shows source lines, and that the event has no query string and no headers beyond the two allowed.
  5. Resolve the test issue, then **remove the temporary route**.
- [x] **Step 5: Commit** `feat(observability): Sentry errors, tracing, logs and import cron`.

---

### Task 9: Deploy to staging and production (Neon + Cloud Run)

Design §10. Steps marked **(you)** need your accounts; Claude cannot create accounts, enter
secret values or grant cloud permissions for you.

**Already done:**
- the Neon project with `production` and `staging` branches (you);
- the GitHub environments `staging` and `production` with their non-secret variables;
- `.github/workflows/deploy.yml` (written early, at your request; it is inert until the
  variables below exist).

**Files:**
- Create: `docs/deploy.md`
- Modify: `.github/workflows/deploy.yml` only if the checks below need it

GitHub configuration:

| Name | Kind | Where | Value |
| :--- | :--- | :--- | :--- |
| `DATABASE_URL` | secret | both environments, same key | that branch's Neon **direct** connection string |
| `CLOUD_RUN_SERVICE` | variable | both environments | `aisles-api-staging` / `aisles-api` |
| `CLOUD_RUN_IMPORT_JOB` | variable | both environments | `aisles-import-staging` / `aisles-import` |
| `CLOUD_RUN_LEARN_JOB` | variable | both environments | `aisles-learn-staging` / `aisles-learn` (Phase 2) |
| `DB_SECRET_NAME` | variable | both environments | `aisles-database-url-staging` / `aisles-database-url-production` |
| `SENTRY_DSN` | variable | both environments | from `sentry dsn list the-cheapest-pint/aisles-api` (Task 8a) |
| `GCP_PROJECT_ID` | variable | repository | your project id |
| `DOCKERHUB_USERNAME`, `DOCKERHUB_TOKEN` | secrets | repository | optional: a Docker Hub account and read-only access token; CI and the image build sign in so anonymous pull limits on shared runners don't fail them |
| `GCP_WIF_PROVIDER` | variable | repository | `projects/<number>/locations/global/workloadIdentityPools/github/providers/aisles-api` |
| `GCP_DEPLOY_SA` | variable | repository | `aisles-deployer@<project>.iam.gserviceaccount.com` |
| `GCP_RUNTIME_SA` | variable | repository | `aisles-runtime@<project>.iam.gserviceaccount.com` |

- [ ] **Step 1 (you): Neon.**
  - Reset the app role's password on the `staging` branch (Neon copied production's).
  - Copy each branch's **direct** connection string.
- [ ] **Step 2 (you): set the secret in each environment.** `gh` prompts for the value, so it never appears in your shell history:

```bash
gh secret set DATABASE_URL --env staging -R SporadicLemon/aisles-api
```

```bash
gh secret set DATABASE_URL --env production -R SporadicLemon/aisles-api
```

- [ ] **Step 3: Write `docs/deploy.md`** with the exact one-time `gcloud` commands, each on its own line:
  - enable the APIs: Run, Artifact Registry, Secret Manager, Cloud Scheduler, IAM Credentials;
  - the Artifact Registry repo `aisles` in `europe-west2`;
  - the two empty secrets;
  - the runtime service account, with `secretAccessor` on both secrets;
  - the deploy service account, with:
    - `run.admin`,
    - `artifactregistry.writer`,
    - `iam.serviceAccountUser` on the runtime account,
    - `secretmanager.secretVersionAdder` and `secretAccessor` on the two secrets only;
  - the Workload Identity pool `github` and provider `aisles-api`, with the attribute condition `assertion.repository == 'SporadicLemon/aisles-api'`;
  - the `principalSet` binding that lets the provider act as the deploy account;
  - the Cloud Scheduler triggers for both import jobs, every Sunday at 03:00 (staging) and 04:00 (production) Europe/London.
  - (Phase 2) the Cloud Scheduler triggers for both learn jobs, every night at 02:30 (staging) and 03:30 (production) Europe/London. Without them trips are never deleted at 90 days, which the privacy assessment (`docs/dpia.md`) relies on. After the first deploy has created the jobs:

    ```bash
    for env in staging production; do
      job=aisles-learn; at="30 3 * * *"
      if [ "$env" = staging ]; then job=aisles-learn-staging; at="30 2 * * *"; fi
      gcloud scheduler jobs create http "$job-nightly" --project "$PROJECT" --location europe-west2 \
        --schedule "$at" --time-zone Europe/London \
        --uri "https://run.googleapis.com/v2/projects/$PROJECT/locations/europe-west2/jobs/$job:run" \
        --http-method POST --oauth-service-account-email "$SCHEDULER_SA"
    done
    ```

    `$SCHEDULER_SA` is a service account with `roles/run.invoker` on the jobs (the import triggers can use the same one).
  - **the Cloud Run request-log exclusion (required before the first deploy; final review, Critical).** Cloud Run writes its own request log with the full URL (so every cell and postcode) and the caller's IP, outside the app's control. Exclude all of it from the `_Default` sink; the app's own request log (no query string, no IP) remains:

```bash
gcloud logging sinks update _Default --project "$PROJECT" --add-exclusion=name=no-cloud-run-request-urls,filter='resource.type="cloud_run_revision" AND log_id("run.googleapis.com/requests")'
```
- [ ] **Step 4 (you):** Run the `docs/deploy.md` commands, then set the four repository variables:

```bash
gh variable set GCP_PROJECT_ID -R SporadicLemon/aisles-api
```

(and the same for `GCP_WIF_PROVIDER`, `GCP_DEPLOY_SA` and `GCP_RUNTIME_SA`).
- [ ] **Step 5:** Merge to `main`. Expected: the `deploy` workflow builds once, deploys **staging**, then **production**.
- [ ] **Step 6: Fill each environment's stores.**

```bash
gcloud run jobs execute aisles-import-staging --region europe-west2 --wait
```

Expected: the log shows `Kept` of about 13,400. Then do the same for `aisles-import`.
- [ ] **Step 7: Verify each URL:**
  - `/readyz` → 200;
  - `/v1/stores?cell=gcpvj` → London stores, with the attribution.
  - after a minute, Logs Explorer for the service shows **no** entry containing `gcpvj` (the exclusion works) and the app's `"msg":"request"` line has no query string.
- [ ] **Step 8: Confirm `TRUSTED_PROXY_HOPS`.** Deploy staging once with `LOG_LEVEL=debug`, call `/v1/stores?cell=gcpvj` with the header `X-Forwarded-For: 203.0.113.9`, and read the `"rate limit key"` debug line: `key` must be your real IP (IPv6: your /64), never `203.0.113.9` and never a Google address. Adjust `TRUSTED_PROXY_HOPS` in `deploy-environment.yml` if it isn't, record the result in `docs/deploy.md`, and set `LOG_LEVEL` back to `info` (the key is an IP, so it is only ever logged at debug).
- [ ] **Step 9: Commit** `docs(deploy): one-time Google Cloud setup for staging and production`.

---

## Open items (not blocking Phase 1)

- Per-chain default layouts (Aldi and Lidl): add `layout('chain', …)` rows by migration once you know the usual orders. No code change is needed; Task 6 already falls back through them.
- The Sortie integration plan (store picker from `/v1/stores`, layouts cache) follows once Phase 1 is deployed.
- Phase 2 (device tokens, trips, nightly learning) gets its own plan.

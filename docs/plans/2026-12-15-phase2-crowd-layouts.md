# Aisles Phase 2: Crowd-Learned Layouts Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** Learn each shop's walking order from anonymous shoppers' tick sequences, pooled across shoppers and robust to bad data and shop refits, and serve it through the existing `/v1/layouts/{storeId}`, with hand-seeded Aldi and Lidl orders as the fallback.

**Architecture:** Phones register for an anonymous, expiring device token (`POST /v1/devices`) and upload one trip per shop per day (`POST /v1/trips`): category ids and seconds since the first tick, nothing else. A nightly `aisles-admin learn-layouts` job deletes expired data, then for each scope (chain → chain format → store) turns trips into pairwise "A before B" weights, ranks them (Copeland, with the parent layout as a weak prior), measures agreement as confidence, detects refits, and publishes into the existing `layout` table only above thresholds; otherwise the seeded or parent layout stays. The learning algorithm is a pure Go package tested with synthetic trips; the job and handlers are tested against real PostGIS.

**Tech Stack:** Go 1.26, `net/http`, pgx/v5 + sqlc, goose, testcontainers PostGIS, `crypto/rand` + `crypto/sha256`, `golang.org/x/time/rate`, Sentry Crons (existing `observability` package).

**Spec:** `docs/design.md` (§3 goals and failure, §4 key ideas, §7 data model, §9 API, §11 security, §12 privacy, §13 Phase 2), and the original Sortie spec it came from (`Sortie/docs/superpowers/specs/2026-12-13-store-layouts-design.md` §9 "Learning the order"). Market context: `reports/UK shopping list aisle sorting market.md` recommendation 3 (pooled learning, refit detection, visible confidence, aggregates only, DPIA before launch). Phase 1 plan and its rulings: `docs/plans/2026-12-13-phase1-store-directory.md`.

## Global Constraints

- Branch `feat/phase2-crowd-layouts` from `main`. Commits end with `Co-Authored-By: Claude Opus 5.5 <noreply@anthropic.com>`. Code review after each task, then a final whole-branch review (your standing instruction).
- **No deployment and nothing on Google Cloud** in this plan. Workflow files may change; nothing runs them until you've set up the project and said so.
- **Privacy:** a trip holds a store id, category ids and whole seconds since the first tick. No item names, no section names, no location, no client timestamps, no IP. Devices are stored only as `sha256(token)`. Tokens expire 90 days after issue; trips are deleted 90 days after upload; `DELETE /v1/devices/me` deletes the device and all its trips at once. Request bodies, tokens and the `Authorization` header are never logged or sent to Sentry.
- **The public `GET /v1/layouts/{storeId}` contract does not change** (same JSON, golden file untouched); `confidence` and `sample_size` simply become non-null/non-zero for learned layouts.
- Category ids are exactly `catalog`'s 18; store ids are the UUIDv5 ids (`stores.idPattern`). Reuse both; never re-declare them.
- Errors use the existing `httpjson.Error` shape; every new error code goes into `api/openapi.yaml` (the `TestErrorCodesAreDocumented` test enforces it), and every new route into the spec (`TestEveryDocumentedPathIsARoute`).
- All SQL through sqlc; `go tool sqlc diff` clean; `make check` passes before each commit.
- UK English in docs and messages.

## Review Focus

- **A few devices lying** (3 devices sending reversed orders among 20 honest ones): the published order matches the honest one (Task 4, `TestFewBadDevicesCannotScramble`).
- **One device flooding** (a device sending 50 trips to one shop by rotating days): it counts as at most 3 trips' worth (Task 4).
- **A shop refit** (the last 14 days' trips consistently disagree with the old order): the order switches within days, not the 60-day half-life (Task 4, `TestRefitTakesOverQuickly`).
- **Learned data aging out or falling below threshold**: the store falls back to chain format, chain (seeded for Aldi and Lidl) or national; a stale learned row is removed rather than served forever (Task 5).
- **Malformed or hostile trips** (duplicate categories, unknown category, decreasing seconds, 19 steps, 10 MB body, inactive store, expired or made-up token): a precise 4xx, nothing stored (Tasks 2, 3).

---

### Task 1: Seed chain orders for Aldi and Lidl

**Files:**
- Create: `internal/platform/db/migrations/00004_layout_seed.sql`
- Modify: `internal/platform/db/queries/layouts.sql` (only if a seed query is needed), `docs/design.md` §7 and §15
- Test: `internal/platform/db/db_test.go`, `internal/layouts/service_test.go`

**Interfaces (Produces):** table `layout_seed (scope text, scope_id text, ordering text[] NOT NULL, PRIMARY KEY (scope, scope_id), CHECK (scope IN ('chain_format','chain','national')))`. The learning job (Task 5) reads seeds as priors and restores a seed into `layout` when learned data is withdrawn. Seeds are also copied into `layout` (version 1, `confidence NULL`, `sample_size 0`) by this migration so they are served at once.

- [ ] **Step 1 (you): confirm the two orders.** Draft below is from general knowledge of UK Aldi and Lidl stores, not verified. Walk your local branches or correct from memory; categories not usually stocked go where they'd most likely be.
  - Aldi (draft): `produce, bakery, meat_fish, chilled_dairy, deli, ready_meals, free_from, cupboard, world_foods, breakfast, snacks, drinks, household, health_beauty, baby, pet, frozen, alcohol`
  - Lidl (draft): `bakery, produce, meat_fish, chilled_dairy, deli, ready_meals, free_from, cupboard, world_foods, breakfast, snacks, drinks, alcohol, household, health_beauty, baby, pet, frozen`
- [ ] **Step 2: Write the failing tests:** `TestSeedOrdersAreCompletePermutations` (every `layout_seed` row's ordering is exactly the 18 catalog ids, each once); `TestAldiStoreGetsChainSeed` (an Aldi store with no store or format layout → `scope "chain"`, `scope_id "aldi"`, ordering equals the Aldi seed); `TestTescoStillGetsNational`.
- [ ] **Step 3: Run to verify they fail.** `go test ./internal/platform/db/ ./internal/layouts/ -run 'Seed|National'`. Expected: FAIL, table missing.
- [ ] **Step 4: Implement** the migration: create `layout_seed`, insert the national row (catalog default order) and the confirmed Aldi and Lidl rows, insert the Aldi and Lidl rows into `layout`. Down migration drops the two `layout` rows and the table. Update design §7 and close §15 item 2.
- [ ] **Step 5: Run** `make check`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(layouts): seeded walking orders for Aldi and Lidl`.

### Task 2: Anonymous device tokens

**Files:**
- Create: `internal/platform/db/migrations/00005_device.sql`, `internal/platform/db/queries/devices.sql`, `internal/devices/{service.go,handler.go,auth.go}` + tests, golden `internal/devices/testdata/device.golden.json`
- Modify: `internal/server/router.go`, `cmd/aisles-api/main.go`, `api/openapi.yaml`, `api/api.http`
- Test: `internal/devices/*_test.go`, `internal/server/router_test.go`

**Interfaces (Produces):**
- Table `device (token_hash bytea PRIMARY KEY CHECK (length(token_hash) = 32), created_at timestamptz NOT NULL DEFAULT now(), expires_at timestamptz NOT NULL)`; index on `expires_at`.
- `devices.Service`: `Issue(ctx) (token string, expiresAt time.Time, err error)`, `Lookup(ctx, token string) (hash []byte, err error)` (`ErrInvalidToken` for malformed, unknown or expired), `Delete(ctx, hash []byte) error` (deletes the device row; Task 3 extends it to delete trips in the same transaction).
- Token: 32 bytes from `crypto/rand`, base64url without padding (43 chars, validated by `^[A-Za-z0-9_-]{43}$`). Stored hash: `sha256(token)`. Lifetime: 90 days (constant `TokenLifetime`).
- `devices.Authenticate(s *Service) func(http.Handler) http.Handler`: reads `Authorization: Bearer <token>`; on failure writes 401 `invalid_token`; on success puts the hash in the context. `devices.HashFrom(ctx) ([]byte, bool)`.
- Routes: `POST /v1/devices` → 201 `{"token":"…","expires_at":"2027-03-15T00:00:00Z"}` with `Cache-Control: no-store`; `DELETE /v1/devices/me` (authenticated) → 204. Issuing has its own per-IP limiter (same `limitKey`, IPv6 by /64): burst 3, one more every 20 minutes; over it → 429 `rate_limited` with `Retry-After`.

- [ ] **Step 1: Write the failing tests:** `TestIssueReturnsTokenAndStoresOnlyHash` (DB row's `token_hash` = sha256 of the token; the token appears nowhere in the table); `TestLookupRejectsMalformedUnknownAndExpired` (with an injected clock 91 days on); `TestAuthenticateMissingOrBadHeader` (no header, `Basic x`, `Bearer short` → 401 `invalid_token`); `TestDeleteMeRemovesDevice`; `TestIssueIsRateLimitedPerIP` (4th request from one IP → 429; another IP → 201); `TestDeviceResponseMatchesGolden` (token and time replaced by fixed fakes via an injectable token source and clock); `TestTokensNeverLogged` (log buffer after issue + authenticated delete contains neither the token nor "Bearer").
- [ ] **Step 2: Run to verify they fail.** `go test ./internal/devices/...`. Expected: compilation failure.
- [ ] **Step 3: Implement**, wire routes and the issuing limiter in `router.go` (the issuing limiter sits inside the route, after the global `RateLimit`), add both routes, `invalid_token`, schemas and security scheme `bearerAuth` to `openapi.yaml`, and a register/delete pair to `api/api.http` that saves `{{deviceToken}}`.
- [ ] **Step 4: Run** `make check`. Expected: PASS, including the OpenAPI tests.
- [ ] **Step 5: Commit** `feat(devices): anonymous expiring device tokens, stored only as hashes`.

### Task 3: Uploading trips

**Files:**
- Create: `internal/platform/db/migrations/00006_trip.sql`, `internal/platform/db/queries/trips.sql`, `internal/trips/{service.go,handler.go}` + tests, `internal/trips/testdata/trip_request.json`
- Modify: `internal/devices/service.go` (`Delete` also deletes trips), `internal/server/router.go`, `api/openapi.yaml`, `api/api.http`

**Interfaces (Produces):**
- Tables: `trip (id uuid PRIMARY KEY DEFAULT gen_random_uuid(), store_id text NOT NULL REFERENCES store(id), device_hash bytea NOT NULL, created_at timestamptz NOT NULL DEFAULT now(), day date NOT NULL, client_version text NOT NULL CHECK (length(client_version) <= 40), UNIQUE (device_hash, store_id, day))`, indexes on `(store_id, created_at)` and `(created_at)`; `trip_step (trip_id uuid REFERENCES trip(id) ON DELETE CASCADE, position int, category_id text NOT NULL REFERENCES category(id), seconds int NOT NULL CHECK (seconds BETWEEN 0 AND 7200), PRIMARY KEY (trip_id, position))`. `day` is the upload date in Europe/London, set by the server. No FK from trip to device (a trip outlives its token; it's deleted by age, Task 5).
- Request `POST /v1/trips` (authenticated): `{"store_id":"<uuid>","client_version":"sortie-android/2.3.0","steps":[{"category":"produce","seconds":0},{"category":"bakery","seconds":95},…]}`.
- Validation (all → 400 `invalid_trip`, with a message naming the rule): store id matches `stores.idPattern`; 2–18 steps; categories known and distinct; first `seconds` is 0; seconds non-decreasing; last ≤ 7200; `client_version` 1–40 printable ASCII; unknown JSON fields rejected (`DisallowUnknownFields`); body over 64 KB is already 413 from `LimitBody`.
- Other outcomes: unknown or inactive store → 404 `store_not_found`; second trip for the same device, store and London day → 409 `trip_already_recorded`; more than 20 trips by one device in a London day → 429 `rate_limited`; success → 202 `{"status":"accepted"}` with `Cache-Control: no-store`.
- `trips.Service.Record(ctx, deviceHash []byte, t Trip) error` inserts trip and steps in one transaction.

- [ ] **Step 1: Write the failing tests:** one table-driven `TestTripValidation` covering every rule above (each case: body → status, code); `TestTripStoredWithServerTimeOnly` (stored `created_at` within 5 s of now; the body's extra `"at"` field is rejected); `TestOneTripPerShopPerDay` (second → 409; next London day via injected clock → 202); `TestDailyCapPerDevice` (21st store in a day → 429); `TestInactiveStoreIsNotFound`; `TestDeleteMeDeletesTrips` (device with 2 trips → `DELETE /v1/devices/me` → 0 trips, 0 steps); `TestTripBodyNeverLogged` (log contains no category id from the request).
- [ ] **Step 2: Run to verify they fail.** `go test ./internal/trips/... ./internal/devices/...`. Expected: compilation failure.
- [ ] **Step 3: Implement**, wire the route behind `devices.Authenticate`, add `invalid_trip`, `trip_already_recorded` and the schemas to `openapi.yaml`, and a trip request to `api/api.http` using `{{deviceToken}}` and `{{storeId}}`.
- [ ] **Step 4: Run** `make check`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(trips): upload a shop's tick order, one per shop per day`.

### Task 4: The learning algorithm (pure)

**Files:**
- Create: `internal/learn/learn.go`, `internal/learn/learn_test.go`, `internal/learn/learntest/synth.go` (synthetic trips and Kendall distance, imported only by tests)

**Interfaces (Produces):**

```go
package learn

type Step struct { Category string; Seconds int }
type Trip struct { Device string; At time.Time; Steps []Step }

type Params struct {
    HalfLife       time.Duration // 60 days: older trips count less
    PriorWeight    float64       // 0.5: the parent order counts as half a trip for each pair
    MaxPerDevice   float64       // 3: one device's trips at one scope count as at most 3 trips
    MinCategories  int           // 4: shorter trips are dropped
    MinSeconds     int           // 60: trips finished faster were ticked at home
    RecentWindow   time.Duration // 14 days: the window checked for a refit
    MinRecentTrips int           // 5, from at least MinRecentDevices = 3 devices
    MinRecentDevices int
    RefitAgreement float64       // 0.5: recent trips agreeing less than this with the full order mean a refit
}
var Defaults = Params{ /* the values above */ }

type Result struct {
    Ordering   []string // always a full permutation of prior
    Confidence float64  // share of observed pair weight the ordering agrees with, 0..1; 0 with no data
    Trips      int      // trips used after filtering
    Devices    int      // distinct devices among them
    Refit      bool     // true when only the recent window was used
}

// Order ranks prior's categories using trips. prior is the parent layout's full ordering.
func Order(trips []Trip, prior []string, now time.Time, p Params) Result
```

Algorithm (decided; the tests pin it):
1. Drop trips with fewer than `MinCategories` steps or whose last `Seconds` is under `MinSeconds`. Drop steps whose category isn't in `prior`.
2. Trip weight = `0.5^(age/HalfLife)`. Per device, if its weights sum above `MaxPerDevice`, scale all of that device's weights so they sum to `MaxPerDevice`.
3. For every trip and every pair of its categories in tick order, add the trip's weight to `W[a][b]`. Add `PriorWeight` to `W[a][b]` for every pair where `a` precedes `b` in `prior`.
4. Copeland: score(a) = number of `b` with `W[a][b] > W[b][a]`. Order by score descending, ties by position in `prior`.
5. Confidence = Σ observed weight on pairs the ordering agrees with ÷ Σ observed weight on all pairs (prior weight excluded).
6. Refit: if the last `RecentWindow` has at least `MinRecentTrips` trips from `MinRecentDevices` devices, and their agreement with the step-4 ordering is below `RefitAgreement`, rerun steps 2–5 with only the recent trips and set `Refit`.

- [ ] **Step 1: Write the test helpers** in `learntest`: `Synth(trueOrder []string, n, devices int, swapProb float64, rng *rand.Rand, now time.Time, spread time.Duration) []learn.Trip` and `Kendall(a, b []string) int` (number of discordant pairs). `Synth`: each trip visits a random 6–12-category subset in true order, applies random adjacent swaps with probability `swapProb`, seconds increasing by 20–120, spread across devices and the time window. Seeded `rand` for determinism.
- [ ] **Step 2: Write the failing tests:**

```go
TestNoTripsReturnsPrior                // Ordering == prior, Confidence 0, Trips 0
TestConvergesToTrueOrder               // 40 trips, 10 devices, swapProb 0.15 -> Kendall distance to true order <= 2; Confidence >= 0.8
TestShortAndHomeTicksDropped           // 3-category trip and a 30-second trip -> Trips == 0
TestUnknownCategoryStepsIgnored        // step "made_up" dropped, rest used
TestFewBadDevicesCannotScramble        // 20 honest devices (2 trips each) + 3 devices sending the reverse order (5 trips each) -> distance to true <= 2
TestOneDeviceIsCapped                  // 1 device, 50 reversed trips + 10 honest devices x 1 trip -> honest order wins
TestOldTripsFade                       // 30 trips of order A aged 200 days + 10 trips of order B today -> B
TestRefitTakesOverQuickly              // 40 trips of A over 60 days + 8 trips of B in the last 10 days from 4 devices -> Refit true, ordering B
TestNoRefitOnNoise                     // 40 trips of A + 8 noisy-but-A trips recently -> Refit false
TestUnseenCategoriesKeepPriorOrder     // trips only cover produce..frozen; household, health_beauty, baby, pet stay in prior's relative order
TestOrderingIsAlwaysAPermutation       // property: for 200 random seeds, sorted(Ordering) == sorted(prior)
```

- [ ] **Step 3: Run to verify they fail.** `go test ./internal/learn/`. Expected: compilation failure.
- [ ] **Step 4: Implement** `Order` with `W` as an 18×18 `[]float64` indexed by prior position. No database, no clock other than `now`.
- [ ] **Step 5: Run** `go test -race ./internal/learn/` and `make lint`. Expected: PASS.
- [ ] **Step 6: Commit** `feat(learn): rank a shop's categories from tick orders, robust to bad data and refits`.

### Task 5: The nightly learn-layouts job

**Files:**
- Create: `internal/platform/db/queries/learn.sql`, `internal/learnjob/{job.go,job_test.go}`
- Modify: `internal/platform/db/migrations/00007_layout_source.sql` (create), `cmd/aisles-admin/main.go` (+ test), `internal/platform/config/config.go` (+ test), `Makefile` (`learn` target)

**Interfaces:**
- Consumes: `learn.Order`, `learn.Defaults` (Task 4); `layout_seed` (Task 1); `trip`, `trip_step`, `device` (Tasks 2–3).
- Produces: migration adds `layout.source text NOT NULL DEFAULT 'seed' CHECK (source IN ('seed','learned'))`; `learnjob.Run(ctx, pool, now time.Time, p learn.Params) (Result, error)` with `Result{DevicesExpired, TripsDeleted, Published map[string]int, Withdrawn map[string]int, Refits int}` (maps keyed by scope); `aisles-admin learn-layouts`; config `LEARN_SCHEDULE` (crontab, optional; with Sentry it reports check-ins as `layout-learn-<environment>`, like the import).

Run order, all under advisory lock 7340118 (the importer uses 7340117), each step in its own transaction:
1. Retention: delete devices with `expires_at < now`, trips with `created_at < now - 90 days` (steps cascade).
2. Chains with any trip in the last 90 days: prior = chain seed, else national. Publish thresholds: `Trips ≥ 40, Devices ≥ 10, Confidence ≥ 0.6`.
3. Chain formats: prior = the chain's current layout (learned or seed), else national. Same thresholds as chains.
4. Stores: prior = best of chain-format/chain/national layout. Thresholds: `Trips ≥ 15, Devices ≥ 5, Confidence ≥ 0.6`.
5. Publishing a scope: upsert `layout` with `source 'learned'`, the ordering, confidence, `sample_size = Trips`; `version` +1 only when the ordering changes. Below threshold: if a learned row exists, replace it with the scope's seed if there is one (`source 'seed'`, version +1), else delete it, and count it in `Withdrawn`. Seeds without learned data are left alone. National is never learned.

- [ ] **Step 1: Write the failing tests** (real PostGIS via `dbtest`, trips inserted through `trips.Service.Record` with an injected clock, using `learntest.Synth` from Task 4):

```go
TestRetentionDeletesOldTripsAndExpiredDevices   // trip aged 91 days gone with its steps; 89 days kept; expired device gone
TestStoreLayoutPublishedAboveThresholds        // 20 trips, 6 devices at one Aldi store -> layout(store, id): source learned, sample_size 20, confidence >= 0.6
TestStoreBelowThresholdFallsBack               // 10 trips -> no store layout; GET /v1/layouts/{id} still returns chain "aldi" seed
TestWithdrawnWhenDataAgesOut                   // publish, then run 91 days later -> store row deleted, Withdrawn["store"] == 1
TestChainLearnedThenWithdrawnRestoresSeed      // learned Lidl chain row, then aged out -> seed ordering back with source seed
TestVersionBumpsOnlyOnChange                   // run twice with same data -> same version; add contrary trips -> version + 1
TestLayoutsEndpointServesLearned               // after a publish, GET /v1/layouts/{id} -> scope "store", ETag changed from before
TestConcurrentRunsDoNotOverlap                 // second Run while lock held -> returns ErrAlreadyRunning without writing
```

- [ ] **Step 2: Run to verify they fail.** `go test ./internal/learnjob/`. Expected: compilation failure.
- [ ] **Step 3: Implement** the queries (trips with steps for a scope since a cutoff, ordered by trip then position; upsert/delete/restore layout), `Run`, the `learn-layouts` subcommand (logs the `Result` as one JSON line, exits non-zero on error, wraps in `observability.WithCheckIn`), `LEARN_SCHEDULE` in config, `make learn`.
- [ ] **Step 4: Run** `make check`. Expected: PASS.
- [ ] **Step 5: Commit** `feat(learnjob): nightly learning of shop, format and chain layouts`.

### Task 6: Docs, privacy assessment and the job's deploy wiring

**Files:**
- Create: `docs/dpia.md`
- Modify: `docs/design.md` (§7 tables, §9 endpoints, §12 privacy, §13 marks Phase 2 server done), `README.md` (endpoints, `make learn`, `LEARN_SCHEDULE`), `.github/workflows/deploy-environment.yml` (a `aisles-learn[-staging]` Cloud Run job, same image, `--args learn-layouts`, `LEARN_SCHEDULE` 02:30 staging / 03:30 production Europe/London, nightly), the Phase 1 plan's Task 9 table (new job variable and the Scheduler trigger)
- Test: `api/openapi_test.go` (already enforces the spec), `go run github.com/rhysd/actionlint/cmd/actionlint@latest` (ask before running; it was blocked once)

- [ ] **Step 1: Write `docs/dpia.md`**, a DPIA-lite: what is collected (store id, category ids, seconds, hashed token, server day), lawful basis (consent: the Sortie opt-in), what isn't (items, location, IP, accounts), retention (90 days, then only aggregates), deletion (`DELETE /v1/devices/me`), recipients (none; Neon and Google as processors in the UK), risks and mitigations (re-identification from a single home store: only aggregates are published and only from ≥ 5 devices; abuse: caps and robust ranking). Mark it **for your review before trips go live**; it is not legal advice.
- [ ] **Step 2: Update** design, README and the deploy workflow as listed. No secrets, no project ids.
- [ ] **Step 3: Run** `make check`. Expected: PASS.
- [ ] **Step 4: Commit** `docs: Phase 2 privacy assessment, endpoints and nightly learning job`.

---

## Not in this plan

- **Play Integrity / App Attest** on `POST /v1/devices` (design §9). It needs your Play Console and Apple setup and Sortie code; until then abuse is limited by the per-IP issue limit, one trip per shop per day, the per-device cap and the ≥ 5-device threshold. **Ruling:** ship tokens without attestation first; cost if wrong: a determined attacker with many IPs could shift a low-traffic shop's order, which the confidence threshold and refit check partly contain.
- **Sortie uploading trips** and showing confidence ("Sorted using typical Lidl layout…"): the Sortie-side plan.
- **Aldi/Lidl old vs new formats:** OpenStreetMap tags both as `supermarket`, so chain-format layouts can't tell them apart yet; the store-level learning and refit detection cover it.
- Deploying (Phase 1 Task 9), aisle tips (Phase 3).

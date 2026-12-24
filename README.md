# aisles-api

The Aisles API: a directory of UK supermarkets and the order to walk their categories in.
It complements the [Tick Happens](https://github.com/SporadicLemon/sortie-mobile) shopping-list app (formerly Sortie),
which uses it to sort a list into the order you'll pass things in the shop.

Design: [`docs/design.md`](docs/design.md).

## Requirements

- Go 1.26+
- [golangci-lint](https://golangci-lint.run/) v2
- Docker (for the local database and the tests, which start PostGIS with testcontainers)

## Getting started

```sh
cp .env.example .env   # local settings, loaded by make; never commit real values
make db-up             # PostGIS on localhost:5433
make migrate           # apply the schema and seed the catalogue
make import            # load UK stores from OpenStreetMap (a few minutes)
make run               # API on :8080
curl 'localhost:8080/v1/stores?cell=u120f'
```

## API

The full description is [`api/openapi.yaml`](api/openapi.yaml); a test checks it against the
real router and the golden response files, so it stays accurate. To try the API:

- **GoLand:** open [`api/api.http`](api/api.http), pick `local` (or `staging` / `production`)
  in the environment selector and run the requests. Or open `api/openapi.yaml` and use the
  Swagger UI preview's "Try it out".
- **Swagger UI in a browser:** start the API with `CORS_ALLOW_ORIGIN=http://localhost:8081 make run`,
  then `make swagger` and open http://localhost:8081.

Every response is JSON. Errors look like `{"error":{"code":"…","message":"…"}}`.

| Endpoint | What it returns |
| :--- | :--- |
| `GET /v1/stores?cell=gcpvj` | Active stores in a 5-character geohash cell and its 8 neighbours, nearest the cell's centre first, at most 200. The phone sends the cell, never its position. |
| `GET /v1/stores/search?q=…` | Up to 20 stores. A full UK postcode gives the nearest stores within 10 km; other text matches store names, towns and postcodes. |
| `GET /v1/stores/{id}` | One store. |
| `GET /v1/layouts/{storeId}` | The store's category walking order: its own, else its chain and format's, else its chain's, else the national default. Supports `ETag` / `If-None-Match`. |
| `POST /v1/devices` | An anonymous device token (`201 {"token","expires_at"}`) for uploading trips. Only its SHA-256 is stored; it expires after 90 days. 3 per IP, then one every 20 minutes. |
| `DELETE /v1/devices/me` | Forgets the device and every trip it sent (`Authorization: Bearer <token>`). |
| `POST /v1/trips` | One shop's categories in tick order, with seconds since the first tick (`Authorization: Bearer <token>`). One per device, store and London day; 20 per device per day. |
| `GET /healthz` | Liveness. |
| `GET /readyz` | Readiness: 200 when the database answers. Rate limited, unlike `/healthz`. |

Requests are rate limited per IP (`429 rate_limited`, `Retry-After: 1`). The app never logs query strings,
because they can hold a location; deployments must also exclude Cloud Run's own request log (see Task 9 of
`docs/plans/2026-12-13-phase1-store-directory.md`). Responses to location URLs are `Cache-Control: private`.

## Configuration

| Variable | Default | Description |
| :--- | :--- | :--- |
| `DATABASE_URL` | (required) | Postgres connection string. |
| `PORT` | `8080` | HTTP listen port. |
| `TRUSTED_PROXY_HOPS` | `1` | Proxies in front of the API that append to `X-Forwarded-For` (Cloud Run: 1). 0 uses the connection's address. |
| `RATE_LIMIT_RPS` | `10` | Requests a second per IP (IPv6 per /64). |
| `RATE_LIMIT_BURST` | `30` | Burst per IP. |
| `POSTCODES_BASE_URL` | `https://api.postcodes.io` | Postcode lookups. |
| `OVERPASS_URL` | `https://overpass-api.de/api/interpreter` | OpenStreetMap store import. |
| `LOG_LEVEL` | `info` | `debug`, `info`, `warn` or `error`. |
| `SENTRY_DSN` | (off) | Sends errors, traces, warning and error logs to Sentry (`the-cheapest-pint/aisles-api`). Get it with `sentry dsn list the-cheapest-pint/aisles-api`. Unset sends nothing. No query strings, bodies, cookies or headers beyond `User-Agent` and `X-Request-Id` are sent. |
| `SENTRY_ENVIRONMENT` | `development` | `staging` or `production` on Cloud Run. |
| `SENTRY_TRACES_SAMPLE_RATE` | `1.0` in development, else `0.1` | Share of requests traced (0–1). `/healthz` and `/readyz` are never traced. |
| `LEARN_SCHEDULE` | (off) | Crontab (Europe/London) of the nightly learning job. With `SENTRY_DSN`, `learn-layouts` reports Sentry Crons check-ins to the monitor `layout-learn-<environment>`. |
| `IMPORT_SCHEDULE` | (off) | Crontab (Europe/London) of the store import. With `SENTRY_DSN`, `import-stores` reports Sentry Crons check-ins to the monitor `store-import-<environment>`. |
| `CORS_ALLOW_ORIGIN` | (off) | One exact origin allowed to call the API from a browser, for local Swagger UI. Leave unset in staging and production. |

## Commands

| Command | What it does |
| :--- | :--- |
| `aisles-api` | The HTTP API. |
| `aisles-admin migrate` | Applies database migrations. Deploys run it before the new revision starts. |
| `aisles-admin learn-layouts` | The nightly job: deletes expired devices and trips over 90 days old, then learns and publishes chain, format and store walking orders from trips (design §7). One run at a time. |
| `aisles-admin import-stores` | Imports UK stores from OpenStreetMap. Deployed as a Cloud Run job, run by hand until a weekly schedule is added. Stores missing from an import are deactivated only when the import holds at least 80% of the active stores; otherwise the job fails and nothing is deactivated. |

## Development

| Command | What it does |
| :--- | :--- |
| `make build` | Build `bin/aisles-api` and `bin/aisles-admin` |
| `make test` | Tests with the race detector (needs Docker) |
| `make cover` | Tests plus a coverage summary |
| `make lint` / `make fmt` | golangci-lint / gofumpt and goimports |
| `make generate` | Regenerate the typed SQL code (`sqlc`) after changing `internal/platform/db/queries` |
| `make db-up` / `make db-down` | Start or stop the local PostGIS |
| `make migrate` / `make import` / `make learn` | Run the admin commands against `DATABASE_URL` |
| `make vuln` | govulncheck |
| `make check` | Everything CI runs |
| `make docker` | Build the container image (both binaries) |

## Layout

```
cmd/aisles-api/        the API
cmd/aisles-admin/      migrations, the store import and the learning job
internal/catalog/      shared category and chain ids (same as the app's)
internal/stores/       store directory: by cell, by id, search
internal/layouts/      walking order per store, with fallback
internal/devices/      anonymous device tokens
internal/trips/        trip uploads
internal/learn/        the learning algorithm (pure)
internal/learnjob/     the nightly learn-layouts job
internal/postcodes/    postcodes.io client
internal/importer/     OpenStreetMap (Overpass) import
internal/platform/     config, database and migrations, HTTP middleware
internal/server/       routing
```

## OpenStreetMap data and the ODbL

Store names and locations come from [OpenStreetMap](https://www.openstreetmap.org/copyright),
© OpenStreetMap contributors, available under the
[Open Database Licence (ODbL) 1.0](https://opendatacommons.org/licenses/odbl/1-0/).
Every API response that contains store data carries
`"attribution": "© OpenStreetMap contributors, ODbL 1.0"`, and apps that show the data must
display it. The store table is a derived database: if it is ever published or shared, it
must be shared under the ODbL too. Walking-order layouts are not derived from OpenStreetMap.

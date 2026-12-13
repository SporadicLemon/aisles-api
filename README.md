# aisles-api

HTTP API for Aisles.

## Requirements

- Go 1.26+
- [golangci-lint](https://golangci-lint.run/) v2
- Docker (optional)

## Getting started

```sh
make run          # starts on :8080 (override with PORT)
curl localhost:8080/healthz
```

## Development

| Command       | What it does                                   |
|---------------|------------------------------------------------|
| `make build`  | Build `bin/aisles-api`                         |
| `make test`   | Run tests with the race detector               |
| `make cover`  | Tests plus coverage summary                    |
| `make lint`   | Run golangci-lint                              |
| `make fmt`    | Format code (gofumpt + goimports)              |
| `make vuln`   | Scan dependencies with govulncheck             |
| `make check`  | Everything CI runs                             |
| `make docker` | Build the container image                      |

## Layout

```
cmd/aisles-api/   entrypoint
internal/         application code (not importable by other modules)
```

## Configuration

| Variable | Default | Description      |
|----------|---------|------------------|
| `PORT`   | `8080`  | HTTP listen port |

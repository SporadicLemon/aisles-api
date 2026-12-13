# syntax=docker/dockerfile:1

FROM golang:1.26-alpine AS build
WORKDIR /src

COPY go.mod go.sum* ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download

COPY . .
ARG VERSION=dev
RUN --mount=type=cache,target=/go/pkg/mod \
    --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" \
    -o /out/aisles-api ./cmd/aisles-api && \
    CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/aisles-admin ./cmd/aisles-admin

FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/aisles-api /aisles-api
# Run as a Cloud Run job with --command /aisles-admin; the image's entrypoint stays the API.
COPY --from=build /out/aisles-admin /aisles-admin
USER nonroot:nonroot
EXPOSE 8080
ENTRYPOINT ["/aisles-api"]

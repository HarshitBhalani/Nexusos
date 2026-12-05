# syntax=docker/dockerfile:1.7
# Multi-stage build producing minimal, non-root images:
#   docker build --target api     -t nexusos-api .
#   docker build --target migrate -t nexusos-migrate .
#   docker build --target worker  -t nexusos-worker .   (also: scheduler)

ARG GO_VERSION=1.27

FROM golang:${GO_VERSION}-alpine AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOOS=linux
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
ARG VERSION=dev
ARG COMMIT=none
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    LDFLAGS="-s -w \
      -X github.com/nexusos/nexusos/server/internal/platform/buildinfo.Version=${VERSION} \
      -X github.com/nexusos/nexusos/server/internal/platform/buildinfo.Commit=${COMMIT}" && \
    go build -trimpath -ldflags "$LDFLAGS" -o /out/api ./cmd/api && \
    go build -trimpath -ldflags "$LDFLAGS" -o /out/migrate ./cmd/migrate && \
    go build -trimpath -ldflags "$LDFLAGS" -o /out/worker ./cmd/worker && \
    go build -trimpath -ldflags "$LDFLAGS" -o /out/scheduler ./cmd/scheduler
# Local file storage (STORAGE_DIR); a named volume mounted here inherits the
# nonroot ownership.
RUN mkdir -p /out/files

FROM gcr.io/distroless/static-debian12:nonroot AS migrate
COPY --from=build /out/migrate /migrate
USER nonroot:nonroot
ENTRYPOINT ["/migrate"]
CMD ["up"]

FROM gcr.io/distroless/static-debian12:nonroot AS api
COPY --from=build /out/api /api
COPY --from=build --chown=65532:65532 /out/files /var/lib/nexusos/files
USER nonroot:nonroot
EXPOSE 8080
HEALTHCHECK --interval=10s --timeout=4s --start-period=10s --retries=3 CMD ["/api", "healthcheck"]
ENTRYPOINT ["/api"]

FROM gcr.io/distroless/static-debian12:nonroot AS worker
COPY --from=build /out/worker /worker
COPY --from=build --chown=65532:65532 /out/files /var/lib/nexusos/files
USER nonroot:nonroot
ENTRYPOINT ["/worker"]

FROM gcr.io/distroless/static-debian12:nonroot AS scheduler
COPY --from=build /out/scheduler /scheduler
USER nonroot:nonroot
ENTRYPOINT ["/scheduler"]

# mooring-api image. Build from the repository root with deploy/build.sh.
#
# Digests were resolved on 2026-11-29 with
#   docker buildx imagetools inspect golang:1.27.2
#   docker buildx imagetools inspect gcr.io/distroless/static-debian12
# and, for the web stage, on 2026-12-03 with
#   docker buildx imagetools inspect node:24.23.0-alpine
# (same index digest as node:24-alpine that day); these are the index digest
# of each tag on that day. The plan's "golang:1.27" is
# pinned as golang:1.27.2 at that digest, not at the moving 1.27 tag's digest.
# Re-resolve and edit here to bump. The context is a tar of tracked files made
# by deploy/context.sh (build with deploy/build.sh); the ctxcheck stage then
# enforces a per-file allow-list on what the build copies.

FROM node:24.23.0-alpine@sha256:da569d43a16b0fb87cfd57abdbf55e8bf7175a19683ebca4328bbddb68061a4c AS web
WORKDIR /web
COPY web/ ./
RUN npm ci --no-audit --no-fund && npm run build

FROM golang:1.27.2@sha256:820153096fda4de6ac1b7194d12e416b7dd8f4e9a33d17e0345b111b945162d8 AS ctxcheck
COPY go.mod go.sum /ctx/
COPY cmd /ctx/cmd
COPY internal /ctx/internal
# Fails the build on any file outside the allow-list.
RUN set -eu; \
    bad="$(find /ctx -type f ! -name '*.go' ! -path /ctx/go.mod ! -path /ctx/go.sum \
      ! -path /ctx/internal/api/openapi.json \
      ! -path /ctx/internal/webui/placeholder.html \
      ! -path /ctx/internal/webui/dist/.gitkeep \
      ! -path /ctx/internal/preserve/restore.txt \
      ! -path '/ctx/internal/store/migrations/*' \
      ! -path '/ctx/internal/conf/expr/testdata/fuzz/*' \
      ! -path '/ctx/internal/leases/testdata/*' \
      ! -path '/ctx/internal/dhcpevent/testdata/*')"; \
    echo "context: $(ls -A /ctx | sort | tr '\n' ' ')"; \
    [ -z "$bad" ] || { echo "unexpected files in build context:" >&2; echo "$bad" >&2; exit 1; }

FROM golang:1.27.2@sha256:820153096fda4de6ac1b7194d12e416b7dd8f4e9a33d17e0345b111b945162d8 AS build
ARG VERSION=dev
WORKDIR /src
COPY --from=ctxcheck /ctx/ ./
COPY --from=web /web/build/ ./internal/webui/dist/
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/mooring-api ./cmd/mooring-api
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/mooring-helper ./cmd/mooring-helper
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w -X main.version=${VERSION}" -o /out/mooring-leases ./cmd/mooring-leases
# /run/mooring owned by 1000:1000: a new named volume copies this ownership,
# so the helper can create its socket there under a read-only root.
# /run/mooring-status likewise: the status-only socket's volume, and
# /run/mooring-leases: the leases service's read-now socket volume.
RUN mkdir -p /out/run/mooring /out/run/mooring-status /out/run/mooring-leases /out/var/lib/mooring-helper && chown -R 1000:1000 /out/run/mooring /out/run/mooring-status /out/run/mooring-leases /out/var

FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2 AS mooring-api
ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="mooring-api" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
COPY --from=build /out/mooring-api /mooring-api
COPY --from=build --chown=1000:1000 /out/run/mooring /run/mooring
USER 1000:1000
EXPOSE 8443
HEALTHCHECK --interval=10s --timeout=3s --start-period=5s --retries=3 CMD ["/mooring-api","healthcheck"]
ENTRYPOINT ["/mooring-api"]
CMD ["serve"]

# mooring-helper image: the only container with the Docker socket. "run"
# supervises the request server and the event publisher; the healthcheck
# fails when either socket stops accepting connections.
FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2 AS helper
ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="mooring-helper" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
COPY --from=build /out/mooring-helper /mooring-helper
COPY --from=build --chown=1000:1000 /out/run/mooring /run/mooring
COPY --from=build --chown=1000:1000 /out/run/mooring-status /run/mooring-status
COPY --from=build --chown=1000:1000 /out/var/lib/mooring-helper /var/lib/mooring-helper
USER 1000:1000
HEALTHCHECK --interval=30s --timeout=5s --start-period=15s --retries=3 CMD ["/mooring-helper","healthcheck"]
ENTRYPOINT ["/mooring-helper"]
CMD ["run"]

# mooring-leases image: watches dhcpd.leases and pushes snapshots to the API.
# No healthcheck: it serves no port; the API reports a silent mirror.
FROM gcr.io/distroless/static-debian12@sha256:d75cdd72874d4790092fcb1b058493ecf6bb5bf2b2b897045b00ff01d91843f2 AS leases
ARG VERSION=dev
ARG REVISION=unknown
LABEL org.opencontainers.image.title="mooring-leases" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"
COPY --from=build /out/mooring-leases /mooring-leases
COPY --from=build --chown=1000:1000 /out/run/mooring-leases /run/mooring-leases
USER 1000:1000
ENTRYPOINT ["/mooring-leases"]

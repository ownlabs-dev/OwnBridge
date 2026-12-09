# syntax=docker/dockerfile:1
#
# OwnBridge as one container: the web interface, its API and the MCP
# endpoints on one plain-HTTP port, for a reverse proxy that serves HTTPS.
#
#   docker build -t ownbridge .
#   docker run -v ownbridge-data:/data -p 127.0.0.1:8080:8080 ownbridge
#
# Build stages run on the build machine and cross-compile, so a multi-arch
# build only emulates the few commands of the last stage.

# Raise together: GO_IMAGE with toolchain in go.mod (CI tests with that
# Go), NODE_IMAGE's major version with node-version in ci.yml.
ARG GO_IMAGE=golang:1.26-alpine@sha256:ecb67f987aa1a57794c91d19ade7ae0209f2f0f5496aaef9e6ae85ddf92d02ab
ARG NODE_IMAGE=node:26-alpine@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5
ARG RUNTIME_IMAGE=alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf

# --- web interface ------------------------------------------------------------
# Vite writes the build to ../internal/webui/dist (web/vite.config.ts).
FROM --platform=$BUILDPLATFORM ${NODE_IMAGE} AS web
WORKDIR /src/web
COPY web/package.json web/package-lock.json ./
RUN --mount=type=cache,target=/root/.npm npm ci --no-audit --no-fund
COPY web/ ./
RUN set -e; mkdir -p ../internal/webui/dist; npm run build; \
    test -f ../internal/webui/dist/index.html || { echo "the web build left no internal/webui/dist/index.html" >&2; exit 1; }

# --- binary -------------------------------------------------------------------
FROM --platform=$BUILDPLATFORM ${GO_IMAGE} AS build
ARG TARGETOS TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN --mount=type=cache,target=/go/pkg/mod go mod download
COPY . .
COPY --from=web /src/internal/webui/dist/ internal/webui/dist/
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    set -e; echo "building ownbridge ${VERSION} for ${TARGETOS}/${TARGETARCH}"; \
    CGO_ENABLED=0 GOOS=$TARGETOS GOARCH=$TARGETARCH \
        go build -trimpath -tags webui -ldflags "-s -w -X main.version=${VERSION}" \
        -o /out/ownbridge ./cmd/ownbridge

# --- runtime ------------------------------------------------------------------
FROM ${RUNTIME_IMAGE}
ARG VERSION=dev
ARG REVISION=
LABEL org.opencontainers.image.title="OwnBridge" \
      org.opencontainers.image.description="Self-hosted bridge that lets AI programs use existing mail, calendar and contact accounts over MCP" \
      org.opencontainers.image.source="https://github.com/ownlabs-dev/ownbridge" \
      org.opencontainers.image.url="https://github.com/ownlabs-dev/ownbridge" \
      org.opencontainers.image.licenses="AGPL-3.0-only" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.revision="${REVISION}"

# ca-certificates: TLS to the mail, calendar and contact servers OwnBridge
# connects to; tzdata: dates in mail and calendars. Alpine rather than
# distroless so the health check below has wget.
COPY --from=build /out/ownbridge /usr/local/bin/ownbridge
RUN set -e; \
    apk add --no-cache ca-certificates tzdata; \
    addgroup -S -g 10001 ownbridge; \
    adduser -S -D -H -u 10001 -G ownbridge -h /data -s /sbin/nologin ownbridge; \
    mkdir -p /data; chown ownbridge:ownbridge /data; chmod 0700 /data

ENV OWNBRIDGE_DATA=/data
VOLUME /data
# Web interface, API and MCP (plain HTTP, for the reverse proxy).
EXPOSE 8080
USER 10001:10001
# Checks the listener and the database (port from OWNBRIDGE_LISTEN, default 8080).
HEALTHCHECK --interval=30s --timeout=5s --start-period=20s --start-interval=5s --retries=3 \
    CMD wget -q -O /dev/null "http://127.0.0.1:$(l=${OWNBRIDGE_LISTEN:-:8080}; echo ${l##*:})/healthz" || exit 1
ENTRYPOINT ["/usr/local/bin/ownbridge"]
CMD ["serve"]

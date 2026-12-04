# syntax=docker/dockerfile:1

# tldr-server image: a static Go binary and the tldr pages on distroless,
# running as a non-root user with no shell. Base images are pinned by
# digest and kept up to date by Renovate.

# --- build the binary (cross-compiled, no emulation needed) ---
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS build
WORKDIR /src
ENV CGO_ENABLED=0 GOFLAGS=-trimpath
# Optional Go module proxy for air-gapped builds (empty: the Go default).
ARG GOPROXY
COPY go.mod go.sum* ./
RUN go mod download && go mod verify
COPY cmd ./cmd
COPY internal ./internal
COPY web ./web
ARG TARGETOS TARGETARCH TARGETVARIANT
ARG VERSION=dev
RUN GOOS="$TARGETOS" GOARCH="$TARGETARCH" GOARM="${TARGETVARIANT#v}" \
    go build -ldflags="-s -w -buildid= -X main.version=${VERSION}" -o /out/tldr-server ./cmd/tldr-server

# --- download, verify and repack the pages (runs once for all platforms) ---
FROM --platform=$BUILDPLATFORM golang:1.27.4-alpine@sha256:70bd7ddea8b6cbe5d6943cde279d6b67feb10cc924fb9100d1d8757c1575b280 AS pages
WORKDIR /src
ENV CGO_ENABLED=0
ARG GOPROXY
COPY go.mod go.sum* ./
COPY cmd/fetch-pages ./cmd/fetch-pages
COPY internal/pages ./internal/pages
COPY internal/updater ./internal/updater
# Release tag to bake in (e.g. v2.3); CI always passes an explicit tag.
ARG TLDR_PAGES_RELEASE=latest
# Optional mirror (base URL holding tldr.zip and tldr.sha256sums).
ARG TLDR_PAGES_SOURCE=
RUN mkdir -p /out/data \
 && go run ./cmd/fetch-pages -release "$TLDR_PAGES_RELEASE" -source "$TLDR_PAGES_SOURCE" -out /out/pages.tar.gz

# --- runtime ---
FROM gcr.io/distroless/static-debian13:nonroot@sha256:8ce6dd87e9823c5b48dcfb2c8604714ccb351ce59607327bcc4957448da279b5
COPY --from=build /out/tldr-server /tldr-server
COPY --from=pages /out/pages.tar.gz /usr/share/tldr-server/pages.tar.gz
COPY --from=pages --chown=65532:65532 /out/data /data
COPY LICENSE LICENSE-PAGES /usr/share/licenses/tldr-server/
USER 65532:65532
# GOMEMLIMIT keeps the garbage collector ahead of the two page sets that
# briefly coexist while an update is swapped in, with room for SSH sessions
# below the 192M limit of compose.yaml.
ENV TLDR_DATA_DIR=/data GOMEMLIMIT=128MiB
EXPOSE 8080 2222
HEALTHCHECK --interval=30s --timeout=5s --start-period=10s --retries=3 CMD ["/tldr-server", "healthcheck"]
ENTRYPOINT ["/tldr-server"]
CMD ["serve"]
LABEL org.opencontainers.image.title="tldr-server" \
      org.opencontainers.image.description="Self-hosted tldr pages over HTTP and SSH: curl, browser, JSON API and ssh" \
      org.opencontainers.image.licenses="MIT AND CC-BY-SA-4.0" \
      org.opencontainers.image.source="https://github.com/spikethedragon40k/tldr-docker"

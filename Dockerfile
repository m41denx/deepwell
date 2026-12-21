# syntax=docker/dockerfile:1

FROM --platform=$BUILDPLATFORM oven/bun:1-alpine AS web-builder
WORKDIR /src/web
COPY web/package.json web/bun.lock ./
RUN bun install --frozen-lockfile
COPY web/ ./
RUN bun run typecheck && bun run build

FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS go-builder
ARG TARGETOS=linux
ARG TARGETARCH
ARG VERSION=dev
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
RUN rm -rf ./internal/web/dist
COPY --from=web-builder /src/web/dist/ ./internal/web/dist/
RUN CGO_ENABLED=0 GOOS=${TARGETOS} GOARCH=${TARGETARCH} go build -trimpath -ldflags="-s -w -X main.Version=${VERSION}" -o /out/deepwell ./cmd/deepwell

FROM alpine:3.21
LABEL org.opencontainers.image.source="https://github.com/m41denx/deepwell" \
      org.opencontainers.image.description="Self-hosted Hugging Face mirror and registry for GGUF models and datasets" \
      org.opencontainers.image.licenses="MIT"

RUN apk add --no-cache ca-certificates tzdata wget \
    && addgroup -g 1000 -S deepwell \
    && mkdir -p /data \
    && adduser -u 1000 -S -G deepwell -h /data deepwell \
    && chown -R deepwell:deepwell /data

COPY --from=go-builder /out/deepwell /usr/local/bin/deepwell

USER deepwell
WORKDIR /data

ENV DEEPWELL_LISTEN_ADDR=:8080 \
    DEEPWELL_DATA_DIR=/data \
    DEEPWELL_STORAGE_TYPE=local

VOLUME ["/data"]
EXPOSE 8080

HEALTHCHECK --interval=30s --timeout=5s --start-period=5s --retries=3 \
  CMD wget -qO- http://127.0.0.1:8080/healthz >/dev/null || exit 1

ENTRYPOINT ["/usr/local/bin/deepwell"]

# syntax=docker/dockerfile:1

FROM node:24-alpine AS web-builder
WORKDIR /src/web
RUN corepack enable && corepack prepare pnpm@10 --activate
COPY web/package.json web/pnpm-lock.yaml ./
RUN pnpm install --frozen-lockfile
COPY web/ ./
RUN pnpm typecheck && pnpm build

FROM golang:1.24-alpine AS go-builder
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY cmd/ ./cmd/
COPY internal/ ./internal/
COPY --from=web-builder /src/web/dist/ ./internal/web/dist/
RUN CGO_ENABLED=0 GOOS=linux go build -trimpath -ldflags="-s -w" -o /out/deepwell ./cmd/deepwell

FROM alpine:3.21
RUN apk add --no-cache ca-certificates tzdata wget \
    && adduser -D -u 1000 deepwell \
    && mkdir -p /data \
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

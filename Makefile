.PHONY: all build build-web test test-go test-web dev docker clean

BINARY := deepwell

all: build

build-web:
	cd web && bun install --frozen-lockfile && bun run typecheck && bun run build
	rm -rf internal/web/dist
	mkdir -p internal/web/dist
	cp -R web/dist/. internal/web/dist/

build: build-web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/deepwell

test-go:
	go test -race -count=1 ./...

test-web:
	cd web && bun run typecheck && bun run test

test: test-go test-web

dev:
	go run ./cmd/deepwell

docker:
	docker build -t deepwell:latest .

clean:
	rm -f $(BINARY)
	rm -rf web/dist

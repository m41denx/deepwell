.PHONY: all build build-web test test-go test-web dev docker clean

BINARY := deepwell

all: build

build-web:
	pnpm --dir web install --frozen-lockfile
	pnpm --dir web typecheck
	pnpm --dir web build
	rm -rf internal/web/dist
	mkdir -p internal/web/dist
	cp -R web/dist/. internal/web/dist/

build: build-web
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o $(BINARY) ./cmd/deepwell

test-go:
	go test -race -count=1 ./...

test-web:
	pnpm --dir web typecheck
	pnpm --dir web test

test: test-go test-web

dev:
	go run ./cmd/deepwell

docker:
	docker build -t deepwell:latest .

clean:
	rm -f $(BINARY)
	rm -rf web/dist

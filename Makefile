BINARY := statsd
CMD := ./cmd/statsd
CONFIG ?= ./config.toml

.PHONY: run test vet sdk build build-linux-amd64 clean

run:
	go run $(CMD) -config $(CONFIG)

test:
	go test -race -v ./...

vet:
	go vet ./...

sdk:
	@if command -v bun >/dev/null 2>&1; then \
		bun build web/sdk.js --minify --target=browser --outfile=web/sdk.min.js; \
	elif command -v esbuild >/dev/null 2>&1; then \
		esbuild web/sdk.js --minify --target=es2018 --outfile=web/sdk.min.js; \
	else \
		npx --yes esbuild web/sdk.js --minify --target=es2018 --outfile=web/sdk.min.js; \
	fi

build:
	mkdir -p bin
	CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY) $(CMD)

build-linux-amd64:
	mkdir -p bin
	CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags="-s -w" -o bin/$(BINARY)-linux-amd64 $(CMD)

clean:
	rm -rf bin

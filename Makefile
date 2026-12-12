.PHONY: build run test vet fmt clean

ifeq ($(OS),Windows_NT)
BIN_EXT := .exe
else
BIN_EXT :=
endif

build:
	go build -trimpath -ldflags "-s -w" -o bin/freellm$(BIN_EXT) ./cmd/freellm
	go build -trimpath -ldflags "-s -w" -o bin/magpie-freellm-sidecar$(BIN_EXT) ./cmd/magpie-freellm-sidecar

run: build
	./bin/freellm$(BIN_EXT) -config config.toml

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

clean:
	rm -rf bin

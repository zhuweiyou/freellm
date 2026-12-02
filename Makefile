.PHONY: build run test vet fmt clean

ifeq ($(OS),Windows_NT)
BIN_EXT := .exe
else
BIN_EXT :=
endif

build:
	go build -trimpath -ldflags "-s -w" -o bin/ocproxy$(BIN_EXT) ./cmd/ocproxy
	go build -trimpath -ldflags "-s -w" -o bin/magpie-ocproxy-sidecar$(BIN_EXT) ./cmd/magpie-ocproxy-sidecar

run: build
	./bin/ocproxy$(BIN_EXT) -config config.json

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

clean:
	rm -rf bin

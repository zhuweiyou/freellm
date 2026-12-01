.PHONY: build run test vet fmt clean

build:
	go build -trimpath -ldflags "-s -w" -o bin/ocproxy ./cmd/ocproxy

run: build
	./bin/ocproxy -config config.json

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w cmd internal

clean:
	rm -rf bin

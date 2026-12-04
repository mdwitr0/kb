.PHONY: build test test-e2e lint install

build:
	go build -o bin/kb ./cmd/kb

test:
	go test -race -short ./...

test-e2e:
	go test -v -tags=e2e -timeout=12m ./test/...

lint:
	go vet ./...
	golangci-lint run ./...

install:
	./install.sh

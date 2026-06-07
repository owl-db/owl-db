.PHONY: build install test test-race clean fmt lint

BINARY := owldb
CMD    := ./cmd/owldb

## build: compile owldb binary into the repo root
build:
	go build -o $(BINARY) $(CMD)

## install: install owldb to $GOPATH/bin (makes `owldb` available system-wide)
install:
	go install $(CMD)

## test: run all tests
test:
	go test ./...

## test-race: run all tests with the race detector
test-race:
	go test -race ./...

## fmt: format all Go source files
fmt:
	gofmt -w .

## lint: vet all packages
lint:
	go vet ./...

## clean: remove the local binary
clean:
	rm -f $(BINARY)

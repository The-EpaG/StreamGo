# StreamGo development tasks.

GO ?= go
GOLANGCI ?= golangci-lint

.PHONY: all test race stress lint bench fuzz cover tidy

all: lint test

test:
	$(GO) test ./...

race:
	$(GO) test -race -shuffle=on -count=1 ./...

stress:
	$(GO) test -race -shuffle=on -count=100 ./...

lint:
	$(GO) vet ./...
	$(GOLANGCI) run

bench:
	$(GO) test -run='^$$' -bench=. -benchmem ./...

fuzz:
	$(GO) test -run='^$$' -fuzz=Fuzz -fuzztime=60s ./...

cover:
	$(GO) test -coverprofile=cover.out ./...
	$(GO) tool cover -func=cover.out

tidy:
	$(GO) mod tidy

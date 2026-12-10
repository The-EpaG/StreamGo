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
	@for target in FuzzControllerNoPanic FuzzSingleSubscriptionOrdering FuzzTransformPipeline FuzzTransformLifecycle; do \
		echo "fuzzing $$target"; \
		$(GO) test -run='^$$' -fuzz="^$$target$$" -fuzztime=60s . || exit 1; \
	done/...

cover:
	$(GO) test -coverprofile=cover.out ./...
	$(GO) tool cover -func=cover.out

tidy:
	$(GO) mod tidy

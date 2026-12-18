GO ?= go
GO_TAGS ?= -tags fts5

.PHONY: test test-race vet fmt check benchmark

test:
	$(GO) test $(GO_TAGS) ./...

test-race:
	$(GO) test -race $(GO_TAGS) ./...

vet:
	$(GO) vet $(GO_TAGS) ./...

fmt:
	gofmt -w cmd internal benchmarks

check: vet test-race

benchmark:
	$(GO) run $(GO_TAGS) ./benchmarks/cmd -driver sqlite -label "modernc.org/sqlite"
	$(GO) run $(GO_TAGS) ./benchmarks/cmd -driver sqlite3 -label "github.com/mattn/go-sqlite3"

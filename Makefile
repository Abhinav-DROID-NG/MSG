# MSG build targets. Binaries are always built with CGO_ENABLED=0.
VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)
BUILD   := CGO_ENABLED=0 go build -trimpath -ldflags "$(LDFLAGS)"
BIN     := bin
DIST    := dist
PLATFORMS := linux/amd64 linux/arm64 darwin/amd64 darwin/arm64

.PHONY: all build test race vet fmt cover e2e fuzz release clean

all: fmt vet test build

build:
	$(BUILD) -o $(BIN)/msgd ./cmd/msgd
	$(BUILD) -o $(BIN)/msg ./cmd/msg

test:
	CGO_ENABLED=0 go test -count=1 ./...

# The race detector needs cgo (and gcc) on Linux; only tests use it.
race:
	CGO_ENABLED=1 go test -race -count=1 ./...

vet:
	go vet ./...

fmt:
	@out="$$(gofmt -l .)"; if [ -n "$$out" ]; then echo "gofmt needed:"; echo "$$out"; exit 1; fi

# Coverage gate: total >= 75%, mcrypto and platform/sqlite >= 90%.
cover:
	./scripts/cover.sh

# Runs every fuzz target for FUZZTIME each (default 60s).
FUZZTIME ?= 60s
fuzz:
	CGO_ENABLED=0 go test -run='^$$' -fuzz='^FuzzOpen$$' -fuzztime=$(FUZZTIME) ./internal/mcrypto
	CGO_ENABLED=0 go test -run='^$$' -fuzz='^FuzzUnpad$$' -fuzztime=$(FUZZTIME) ./internal/mcrypto
	CGO_ENABLED=0 go test -run='^$$' -fuzz='^FuzzDecodeEnvelope$$' -fuzztime=$(FUZZTIME) ./internal/proto

e2e:
	./scripts/e2e.sh

release:
	@mkdir -p $(DIST)
	@for p in $(PLATFORMS); do \
		os=$${p%/*}; arch=$${p#*/}; \
		for b in msgd msg; do \
			echo "building $$b $$os/$$arch"; \
			GOOS=$$os GOARCH=$$arch $(BUILD) -o $(DIST)/$$b-$(VERSION)-$$os-$$arch ./cmd/$$b || exit 1; \
		done; \
	done

clean:
	rm -rf $(BIN) $(DIST) coverage.out coverage.html

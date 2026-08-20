GO ?= go
GOFLAGS ?=
BIN_DIR ?= bin

.PHONY: build install-development-macos install-development-linux test unit race integration e2e fuzz vuln fmt vet clean

build:
	mkdir -p $(BIN_DIR)
	$(GO) build $(GOFLAGS) -o $(BIN_DIR)/codock ./cmd/codock
	$(GO) build $(GOFLAGS) -o $(BIN_DIR)/codock-host-helper ./cmd/codock-host-helper

install-development-macos:
	./scripts/install-development-macos.sh

install-development-linux:
	./scripts/install-development-linux.sh

test: unit

unit:
	$(GO) test $(GOFLAGS) ./...

race:
	$(GO) test $(GOFLAGS) -race ./...

integration:
	$(GO) test $(GOFLAGS) -tags=integration ./...

e2e:
	$(GO) test $(GOFLAGS) -tags=e2e ./...

fuzz:
	$(GO) test $(GOFLAGS) -run=^$$ -fuzz=. -fuzztime=30s ./...

vuln:
	go run golang.org/x/vuln/cmd/govulncheck@latest ./...

fmt:
	@test -z "$$($(GO) fmt ./...)"

vet:
	$(GO) vet ./...

clean:
	rm -rf $(BIN_DIR) build dist coverage

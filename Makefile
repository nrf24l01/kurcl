GO ?= go
PROTOC ?= protoc
PROTO_INCLUDE ?= /usr/include
MODULE := $(shell $(GO) list -m)
PROTO_DIR := api/proto
PROTO_FILES := $(shell find $(PROTO_DIR) -name '*.proto' | sort)

# Installation layout. PREFIX defaults to ~/.local so the systemd unit's
# documented ExecStart (%h/.local/bin/kurcld) matches the installed binary.
PREFIX ?= $(HOME)/.local
BINDIR ?= $(PREFIX)/bin
UNIT_DIR ?= $(HOME)/.config/systemd/user
DESTDIR ?=

VERSION ?= $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
COMMIT ?= $(shell git rev-parse --short HEAD 2>/dev/null || echo none)
DATE ?= $(shell date -u +%Y-%m-%dT%H:%M:%SZ)
LDFLAGS := -s -w \
	-X main.version=$(VERSION) \
	-X main.commit=$(COMMIT) \
	-X main.date=$(DATE)

.PHONY: all generate tools build build-binaries test vet race check install uninstall clean integration test-integration

all: check

# Generated Go/gRPC bindings are committed under api/gen. Regenerate after
# editing any .proto file. Versions used for the committed bindings:
#   protoc 36.1
#   protoc-gen-go v1.36.9
#   protoc-gen-go-grpc v1.5.1
generate:
	$(PROTOC) -I $(PROTO_DIR) -I $(PROTO_INCLUDE) \
		--go_out=. --go_opt=module=$(MODULE) \
		--go-grpc_out=. --go-grpc_opt=module=$(MODULE) \
		$(PROTO_FILES)

tools:
	$(GO) install google.golang.org/protobuf/cmd/protoc-gen-go@v1.36.9
	$(GO) install google.golang.org/grpc/cmd/protoc-gen-go-grpc@v1.5.1

# build compiles every package; build-binaries produces the two installable
# executables in the repository root (git-ignored).
build:
	$(GO) build ./...

build-binaries:
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o kurcld ./cmd/kurcld
	$(GO) build -trimpath -ldflags '$(LDFLAGS)' -o curclctl ./cmd/curclctl

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

race:
	$(GO) test -race ./...

# Integration tests use the neutral fake backend and the real composition root.
# They need no Mihomo binary, network or credentials.
integration:
	$(GO) test -count=1 -timeout 180s ./tests/integration/...

# Opt-in real-backend integration. Set MIHOMO_BINARY to a verified v1.19.34
# executable; the tests skip cleanly when it is unset.
test-integration:
	$(GO) test -count=1 -timeout 300s -run 'Integration|EndToEnd' ./internal/core/mihomo/...

check: build test vet race

# install is DESTDIR-aware for packaging and defaults to a rootless user install.
# The unit is generated with the absolute installed binary path so ExecStart
# always matches the actual location.
install: build-binaries
	install -d '$(DESTDIR)$(BINDIR)' '$(DESTDIR)$(UNIT_DIR)'
	install -m 0755 kurcld '$(DESTDIR)$(BINDIR)/kurcld'
	install -m 0755 curclctl '$(DESTDIR)$(BINDIR)/curclctl'
	sed 's|^ExecStart=.*|ExecStart=$(BINDIR)/kurcld|' deployments/systemd/kurcld.service \
		> '$(DESTDIR)$(UNIT_DIR)/kurcld.service'
	chmod 0644 '$(DESTDIR)$(UNIT_DIR)/kurcld.service'
	@echo "Installed kurcld and curclctl to $(BINDIR)"
	@echo "Installed user unit to $(UNIT_DIR)/kurcld.service"
	@echo "Next: systemctl --user daemon-reload && systemctl --user enable --now kurcld.service"

uninstall:
	rm -f '$(DESTDIR)$(BINDIR)/kurcld' '$(DESTDIR)$(BINDIR)/curclctl'
	rm -f '$(DESTDIR)$(UNIT_DIR)/kurcld.service'

clean:
	rm -f kurcld curclctl

GO ?= go
PROTOC ?= protoc
PROTO_INCLUDE ?= /usr/include
MODULE := $(shell $(GO) list -m)
PROTO_DIR := api/proto
PROTO_FILES := $(shell find $(PROTO_DIR) -name '*.proto' | sort)

.PHONY: all generate tools build test vet race check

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

build:
	$(GO) build ./...

test:
	$(GO) test ./...

vet:
	$(GO) vet ./...

race:
	$(GO) test -race ./...

check: build test vet race

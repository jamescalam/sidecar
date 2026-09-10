BIN     := bin/herd-sidecar
VERSION := $(shell git describe --tags --always --dirty 2>/dev/null || echo dev)
LDFLAGS := -s -w -X main.version=$(VERSION)

.PHONY: build install test lint run clean

build:
	go build -trimpath -ldflags "$(LDFLAGS)" -o $(BIN) ./cmd/herd-sidecar

install: build
	mkdir -p $(HOME)/.local/bin
	ln -sfn $(CURDIR)/$(BIN) $(HOME)/.local/bin/herd-sidecar
	@echo "herd-sidecar $(VERSION) → $(HOME)/.local/bin/herd-sidecar"

test:
	go test ./...

lint:
	go vet ./...
	gofmt -l . | tee /dev/stderr | test -z "$$(cat)"

run: build
	$(BIN) tui

clean:
	rm -rf bin

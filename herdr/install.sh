#!/bin/sh
# Build herd-sidecar and link it into ~/.local/bin. Used by `herdr plugin
# install` and by `make install`.
set -eu
cd "$(dirname "$0")/.."
export PATH="$HOME/go/bin:/opt/homebrew/bin:/usr/local/go/bin:/usr/local/bin:/usr/bin:/bin:${PATH:-}"
if ! command -v go >/dev/null 2>&1; then
  echo "herd-sidecar: the Go toolchain is required to build (https://go.dev/dl)" >&2
  exit 1
fi
version=$(git describe --tags --always --dirty 2>/dev/null || echo dev)
mkdir -p bin
go build -trimpath -ldflags "-s -w -X main.version=$version" -o bin/herd-sidecar ./cmd/herd-sidecar
mkdir -p "$HOME/.local/bin"
ln -sfn "$(pwd)/bin/herd-sidecar" "$HOME/.local/bin/herd-sidecar"
echo "herd-sidecar $version → $HOME/.local/bin/herd-sidecar"

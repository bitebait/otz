#!/usr/bin/env bash
# SPDX-License-Identifier: GPL-3.0-or-later
set -euo pipefail

echo '[1/2] Checking Go toolchain...'
if ! command -v go >/dev/null 2>&1; then
    echo 'Install Go from https://go.dev/dl/ and run this script again.' >&2
    exit 1
fi

cd -- "$(dirname -- "$0")"
export CGO_ENABLED=0
binary=otz
target_os=$(go env GOOS)
if [[ "$target_os" == windows ]]; then
    binary=otz.exe
fi
echo "[2/2] Building ./$binary (pure Go, CGO_ENABLED=0)..."
go build -ldflags="-X github.com/bitebait/otz/internal/enums.SoftwareVersion=${VERSION:-dev}" -o "$binary" ./cmd/otz
if [[ "$binary" == otz.exe ]]; then
    echo 'Done! Built ./otz.exe. On Windows, run it or double-click it to start OTZ.'
else
    echo 'Done! Built ./otz. Run ./otz to start OTZ.'
fi
